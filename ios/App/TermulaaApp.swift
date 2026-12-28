import SwiftUI

@main
struct TermulaaApp: App {
    @State private var account = Account()

    var body: some Scene {
        WindowGroup {
            Group {
                if account.server == nil { ConnectView() } else { TerminalsView() }
            }
            .environment(account)
            .tint(Color(red: 0.22, green: 0.74, blue: 0.97))
            .preferredColorScheme(.dark)
        }
    }
}

struct ConnectView: View {
    @Environment(Account.self) private var account
    @State private var server = "https://termulaa.debkosh.com"
    @State private var code = ""
    @State private var problem: String?
    @State private var busy = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Server", text: $server)
                        .keyboardType(.URL)
                        .textContentType(.URL)
                        .accessibilityIdentifier("server")
                    TextField("Code", text: $code)
                        .font(.title2.monospaced())
                        .textInputAutocapitalization(.characters)
                        .accessibilityIdentifier("code")
                } footer: {
                    Text("On the website, open Settings and press Pair a phone.")
                }
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                if let problem { Text(problem).foregroundStyle(.red) }
                Button(busy ? "Pairing…" : "Pair", action: pair).disabled(busy || code.isEmpty)
            }
            .navigationTitle("termulaa")
        }
        .onOpenURL { url in
            guard url.scheme == "termulaa", url.host() == "pair",
                  let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else { return }
            server = items.first { $0.name == "server" }?.value ?? server
            code = items.first { $0.name == "code" }?.value ?? ""
        }
    }

    private func pair() {
        busy = true
        problem = nil
        Task {
            do { try await account.pair(server: server, code: code) } catch { problem = error.localizedDescription }
            busy = false
        }
    }
}
