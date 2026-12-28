import SwiftUI
import WebKit

/// termulaa's own web terminal, signed in as this phone.
struct TerminalView: View {
    let url: URL
    let title: String
    @Environment(Account.self) private var account
    @State private var ready = false
    @State private var problem: String?

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            if let problem { Text(problem).foregroundStyle(.red).padding() }
            if ready { WebPage(url: url, signIn: account.signInWebView) }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .task {
            do { try await account.signInWebView(); ready = true } catch { problem = error.localizedDescription }
        }
    }
}

private struct WebPage: UIViewRepresentable {
    let url: URL
    let signIn: () async throws -> Void

    func makeCoordinator() -> Coordinator { Coordinator(url: url, signIn: signIn) }

    func makeUIView(context: Context) -> WKWebView {
        let view = WKWebView()
        view.navigationDelegate = context.coordinator
        view.isOpaque = false
        view.backgroundColor = .black
        view.scrollView.isScrollEnabled = false
        #if DEBUG
        view.isInspectable = true
        #endif
        view.load(URLRequest(url: url))
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {}

    @MainActor final class Coordinator: NSObject, WKNavigationDelegate {
        let url: URL
        let signIn: () async throws -> Void
        private var signedInAgain = false

        init(url: URL, signIn: @escaping () async throws -> Void) {
            self.url = url
            self.signIn = signIn
        }

        func webView(_ view: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
            guard let to = action.request.url, action.targetFrame?.isMainFrame != false else { return .allow }
            if to.scheme == url.scheme, to.host() == url.host(), to.port == url.port { return .allow }
            await UIApplication.shared.open(to)
            return .cancel
        }

        func webView(_ view: WKWebView, decidePolicyFor response: WKNavigationResponse) async -> WKNavigationResponsePolicy {
            guard response.isForMainFrame, (response.response as? HTTPURLResponse)?.statusCode == 401, !signedInAgain else { return .allow }
            signedInAgain = true
            Task {
                try? await signIn()
                view.load(URLRequest(url: url))
            }
            return .cancel
        }

        func webViewWebContentProcessDidTerminate(_ view: WKWebView) { view.load(URLRequest(url: url)) }
    }
}
