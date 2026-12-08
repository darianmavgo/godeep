import Foundation
import GoDeepKit
import SwiftUI

enum Page: String, CaseIterable, Identifiable, Hashable {
    case hub, shell, procs, sql, files, logs, settings

    var id: String { rawValue }

    var title: String {
        switch self {
        case .hub: return "Overview"
        case .shell: return "Shell"
        case .procs: return "Processes"
        case .sql: return "SQL"
        case .files: return "Files"
        case .logs: return "Kernel Log"
        case .settings: return "Settings"
        }
    }

    var icon: String {
        switch self {
        case .hub: return "gauge.with.dots.needle.33percent"
        case .shell: return "terminal"
        case .procs: return "cpu"
        case .sql: return "cylinder.split.1x2"
        case .files: return "folder"
        case .logs: return "text.alignleft"
        case .settings: return "slider.horizontal.3"
        }
    }

    static let primaryTabs: [Page] = [.hub, .shell, .procs, .sql, .files]
    static let secondaryPages: [Page] = [.logs, .settings]
}

enum ConnectionMode: Equatable {
    case embedded
    case remote(host: String, port: UInt16)

    var label: String {
        switch self {
        case .embedded: return "Embedded Kernel"
        case .remote(let host, let port): return "\(host):\(port)"
        }
    }

    var isRemote: Bool {
        if case .remote = self { return true }
        return false
    }
}

enum ConnectionState: Equatable {
    case idle
    case connecting(String)
    case connected
    case failed(String)
}

@MainActor
final class AppModel: ObservableObject {
    @Published var page: Page = .hub
    @Published var connection: ConnectionState = .idle
    @Published var mode: ConnectionMode
    @Published var client: HostIPCClient?
    @Published var ping: PingResult?
    @Published var telemetry: TelemetrySnapshot?
    @Published var telemetryHistory: [(Date, TelemetrySnapshot)] = []
    @Published var catalog: CatalogResult?
    @Published var target: UITargetResult?
    @Published var showingConnectionSheet = false

    private var streamTasks: [Task<Void, Never>] = []

    private enum PrefKey {
        static let mode = "ios.connection.mode"
        static let host = "ios.connection.host"
        static let port = "ios.connection.port"
    }

    init() {
        let ud = UserDefaults.standard
        if ud.string(forKey: PrefKey.mode) == "remote",
           let host = ud.string(forKey: PrefKey.host), !host.isEmpty {
            let savedPort = ud.integer(forKey: PrefKey.port)
            let port = UInt16(clamping: savedPort > 0 ? savedPort : 5643)
            self.mode = .remote(host: host, port: port)
        } else {
            self.mode = .embedded
        }
    }

    func connectIfNeeded() async {
        if case .idle = connection {
            await connect()
        }
    }

    func refreshOnForeground() async {
        if client == nil {
            await connect()
        } else {
            await refreshCatalog()
        }
    }

    func switchMode(_ next: ConnectionMode) async {
        mode = next
        let ud = UserDefaults.standard
        switch next {
        case .embedded:
            ud.set("embedded", forKey: PrefKey.mode)
        case .remote(let host, let port):
            ud.set("remote", forKey: PrefKey.mode)
            ud.set(host, forKey: PrefKey.host)
            ud.set(Int(port), forKey: PrefKey.port)
        }
        await connect()
    }

    func connect() async {
        streamTasks.forEach { $0.cancel() }
        streamTasks = []
        client?.close()
        client = nil
        ping = nil
        catalog = nil
        telemetry = nil

        let currentMode = mode
        connection = .connecting(currentMode.isRemote ? "Connecting to \(currentMode.label)…" : "Booting embedded godeep kernel…")

        do {
            let newClient: HostIPCClient
            switch currentMode {
            case .embedded:
                newClient = try EmbeddedEngine.shared.connect()
            case .remote(let host, let port):
                newClient = try await Task.detached(priority: .userInitiated) {
                    try HostIPCClient.connect(host: host, port: port)
                }.value
            }

            newClient.onDisconnect { [weak self] in
                Task { @MainActor in
                    guard let self, self.client === newClient else { return }
                    self.client = nil
                    self.connection = .failed("Disconnected from \(currentMode.label)")
                }
            }

            client = newClient
            connection = .connected
            ping = try? await newClient.call("daemon.ping", as: PingResult.self)
            catalog = try? await newClient.call("catalog.get", as: CatalogResult.self)
            target = try? await newClient.call("ui.target", UITargetParams(target: UITargetResult.current), as: UITargetResult.self)
            startTelemetry(newClient)
        } catch {
            connection = .failed(error.localizedDescription)
        }
    }

    func refreshCatalog() async {
        guard let client else { return }
        if let p = try? await client.call("daemon.ping", as: PingResult.self) {
            ping = p
        }
        if let cat = try? await client.call("catalog.get", as: CatalogResult.self) {
            catalog = cat
        }
    }

    private func startTelemetry(_ c: HostIPCClient) {
        let t = Task { [weak self] in
            guard let st = try? c.open("telemetry.subscribe", TelemetryParams(intervalMs: 1000)) else { return }
            for await line in st.events.lines() {
                if Task.isCancelled { break }
                guard let snap = try? JSONDecoder().decode(TelemetrySnapshot.self, from: Data(line.utf8)) else { continue }
                await MainActor.run {
                    guard let self, self.client === c else { return }
                    self.telemetry = snap
                    self.telemetryHistory.append((Date(), snap))
                    if self.telemetryHistory.count > 180 {
                        self.telemetryHistory.removeFirst(self.telemetryHistory.count - 180)
                    }
                }
            }
            st.cancel()
        }
        streamTasks.append(t)
    }
}
