import SwiftUI

struct TerminalsView: View {
    struct Open: Hashable { let machine: Machine; let tab: Tab }

    @Environment(Account.self) private var account
    @State private var machines: [Machine]?
    @State private var tabs: [Machine.ID: [Tab]] = [:]
    @State private var problem: String?
    @State private var path: [Open] = []

    var body: some View {
        NavigationStack(path: $path) {
            List {
                if let problem { Text(problem).foregroundStyle(.red) }
                ForEach(machines ?? []) { m in
                    Section {
                        ForEach(tabs[m.id] ?? []) { t in
                            NavigationLink(value: Open(machine: m, tab: t)) { Label(t.name, systemImage: "terminal") }
                        }
                        if m.online { Button { create(m) } label: { Label("New terminal", systemImage: "plus") } }
                    } header: {
                        HStack {
                            Circle().fill(m.online ? .green : .gray).frame(width: 8, height: 8)
                            Text(m.label).font(.headline).foregroundStyle(.primary)
                            if !m.online { Text("offline") }
                        }
                        .textCase(nil)
                    }
                }
            }
            .overlay {
                if machines == nil && problem == nil { ProgressView() }
                if machines?.isEmpty == true { ContentUnavailableView("No machine yet", systemImage: "desktopcomputer", description: Text("Add one on the website, under Terminals.")) }
            }
            .navigationTitle("Terminals")
            .toolbar { Menu("More", systemImage: "ellipsis") { Button("Un-pair this phone", role: .destructive) { Task { await account.unpair() } } } }
            .navigationDestination(for: Open.self) { TerminalView(url: account.page($0.machine, $0.tab), title: $0.tab.name) }
            .refreshable { await load() }
            .task(id: path.isEmpty) { if path.isEmpty { await load() } }
        }
    }

    private func load() async {
        do {
            let list = try await account.machines().sorted { $0.online && !$1.online }
            for m in list where m.online { tabs[m.id] = try? await account.tabs(m) }
            machines = list
            problem = nil
        } catch is CancellationError {
        } catch { problem = error.localizedDescription }
    }

    private func create(_ m: Machine) {
        Task {
            do { path.append(Open(machine: m, tab: try await account.newTab(m, name: "Terminal \((tabs[m.id]?.count ?? 0) + 1)"))) } catch { problem = error.localizedDescription }
        }
    }
}
