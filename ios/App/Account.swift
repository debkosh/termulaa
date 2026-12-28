import Foundation
import Observation
import Security
import WebKit

struct Machine: Decodable, Identifiable, Hashable {
    let id: String
    let label: String
    let url: String
    let online: Bool
}

struct Tab: Decodable, Identifiable, Hashable {
    let id: String
    let name: String
}

struct Problem: LocalizedError {
    let errorDescription: String?
    init(_ text: String) { errorDescription = text }
}

/// The phone's pairing with a termulaa server: an app token of its own, kept in
/// the Keychain, that it trades for a day's session cookie (relay/api.go).
@MainActor @Observable
final class Account {
    private(set) var server: URL?
    private var token: String?

    init() {
        server = UserDefaults.standard.url(forKey: "server")
        token = Keychain.read()
        if token == nil { server = nil }
    }

    func pair(server address: String, code: String) async throws {
        let typed = address.trimmingCharacters(in: .whitespaces)
        guard let base = URL(string: typed.contains("://") ? typed : "https://" + typed), base.host() != nil else {
            throw Problem("That is not a server address.")
        }
        struct Answer: Decodable { let token: String }
        let body = ["code": code, "label": UIDevice.current.name]
        let (data, status) = try await send(base, "api/app/redeem", "POST", body)
        switch status {
        case 200: break
        case 401: throw Problem("That code is wrong or has expired. Get a new one.")
        case 429: throw Problem("Too many tries. Wait a minute.")
        default: throw Problem("The server answered \(status).")
        }
        let secret = try JSONDecoder().decode(Answer.self, from: data).token
        try Keychain.write(secret)
        UserDefaults.standard.set(base, forKey: "server")
        token = secret
        server = base
    }

    func unpair() async {
        if let server { _ = try? await send(server, "api/app/tokens/self", "DELETE", bearer: true) }
        Keychain.delete()
        await WKWebsiteDataStore.default().removeData(ofTypes: WKWebsiteDataStore.allWebsiteDataTypes(), modifiedSince: .distantPast)
        token = nil
        server = nil
    }

    func machines() async throws -> [Machine] {
        struct Answer: Decodable { let machines: [Machine] }
        return try await get(Answer.self, "api/machines").machines
    }

    func tabs(_ m: Machine) async throws -> [Tab] {
        try await get([Tab].self, m.url + "api/tabs").sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    func newTab(_ m: Machine, name: String) async throws -> Tab {
        try await get(Tab.self, m.url + "api/tabs", "POST", ["name": name])
    }

    func page(_ m: Machine, _ tab: Tab) -> URL {
        URL(string: m.url + "tab/" + tab.id, relativeTo: server)!.absoluteURL
    }

    /// Gives the web view the session. It has a cookie store of its own.
    func signInWebView() async throws {
        guard let server else { return }
        try await newSession()
        for cookie in HTTPCookieStorage.shared.cookies(for: server) ?? [] {
            await WKWebsiteDataStore.default().httpCookieStore.setCookie(cookie)
        }
    }

    private func newSession() async throws {
        guard let server else { return }
        let (_, status) = try await send(server, "api/app/session", "POST", bearer: true)
        guard status == 200 else { throw Problem(status == 401 ? "This phone was un-paired." : "The server answered \(status).") }
    }

    private func get<T: Decodable>(_ type: T.Type, _ path: String, _ method: String = "GET", _ body: [String: String]? = nil) async throws -> T {
        guard let server else { throw Problem("Not paired.") }
        var (data, status) = try await send(server, path, method, body)
        if status == 401 {
            try await newSession()
            (data, status) = try await send(server, path, method, body)
        }
        guard status == 200 || status == 201 else { throw Problem("The server answered \(status).") }
        return try JSONDecoder().decode(type, from: data)
    }

    private func send(_ base: URL, _ path: String, _ method: String, _ body: [String: String]? = nil, bearer: Bool = false) async throws -> (Data, Int) {
        var request = URLRequest(url: URL(string: path, relativeTo: base)!, timeoutInterval: 15)
        request.httpMethod = method
        if let body {
            request.httpBody = try JSONEncoder().encode(body)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        if bearer, let token { request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization") }
        let (data, response) = try await URLSession.shared.data(for: request)
        return (data, (response as? HTTPURLResponse)?.statusCode ?? 0)
    }
}

private enum Keychain {
    static let item: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: "com.debkosh.termulaa", kSecAttrAccount: "app-token"]

    static func read() -> String? {
        var found: CFTypeRef?
        let query = item.merging([kSecReturnData: true]) { $1 }
        guard SecItemCopyMatching(query as CFDictionary, &found) == errSecSuccess, let data = found as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    static func write(_ token: String) throws {
        delete()
        let add = item.merging([kSecValueData: Data(token.utf8), kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]) { $1 }
        let status = SecItemAdd(add as CFDictionary, nil)
        guard status == errSecSuccess else { throw Problem("The Keychain refused the pairing (\(status)).") }
    }

    static func delete() { SecItemDelete(item as CFDictionary) }
}
