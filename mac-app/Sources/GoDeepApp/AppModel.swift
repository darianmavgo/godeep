import AppKit
import GoDeepKit
import SwiftUI

/// The pages of the window. Raw values are the page names hostipc's
/// UIEvent uses ("hub", "shell", "procs", "files", "sql", "focus", "logs"),
/// plus the Mac's extra tables.
enum Page: String, CaseIterable, Identifiable {
    case hub, procs, goroutines, run, shell, sql, settings, files, logs, telemetry, commands, devices, ports, volumes, features, focus

    var id: String { rawValue }

    var title: String {
        switch self {
        case .hub: return "Overview"
        case .procs: return "Processes"
        case .goroutines: return "Goroutines"
        case .run: return "Command → Table"
        case .shell: return "Shell"
        case .sql: return "SQL"
        case .settings: return "Settings"
        case .files: return "Files"
        case .logs: return "Kernel Log"
        case .telemetry: return "Telemetry"
        case .commands: return "Commands"
        case .devices: return "Devices"
        case .ports: return "IPC Ports"
        case .volumes: return "Volumes"
        case .features: return "Features"
        case .focus: return "Focus"
        }
    }

    var icon: String {
        switch self {
        case .hub: return "gauge.with.dots.needle.33percent"
        case .procs: return "cpu"
        case .goroutines: return "point.3.connected.trianglepath.dotted"
        case .run: return "tablecells.badge.ellipsis"
        case .shell: return "terminal"
        case .sql: return "cylinder.split.1x2"
        case .settings: return "slider.horizontal.3"
        case .files: return "folder"
        case .logs: return "text.alignleft"
        case .telemetry: return "chart.xyaxis.line"
        case .commands: return "list.bullet.rectangle"
        case .devices: return "memorychip"
        case .ports: return "arrow.left.arrow.right"
        case .volumes: return "externaldrive"
        case .features: return "switch.2"
        case .focus: return "moon"
        }
    }

    static let sections: [(String, [Page])] = [
        ("godeep", [.hub, .telemetry, .logs]),
        ("Processes", [.procs, .goroutines]),
        ("Run", [.run, .shell, .commands]),
        ("Data", [.sql, .settings, .files]),
        ("System", [.devices, .ports, .volumes, .features, .focus]),
    ]

    /// Names from the tray and `--page` ("hub", "shell", …) and aliases.
    init?(name: String) {
        if let p = Page(rawValue: name) { self = p; return }
        switch name {
        case "processes", "ps": self = .procs
        case "log", "dmesg": self = .logs
        case "db", "database": self = .sql
        default: return nil
        }
    }
}

enum Connection: Equatable {
    case connecting(String)
    case connected
    case failed(String)
}

/// Owns the connection to the daemon and everything shared between the
/// window and the menu bar: the latest ping and telemetry, the page shown.
@MainActor
final class AppModel: ObservableObject {
    @Published var connection: Connection = .connecting("Connecting to godeep…")
    @Published var client: HostIPCClient?
    @Published var ping: PingResult?
    @Published var telemetry: TelemetrySnapshot?
    @Published var telemetryHistory: [(Date, TelemetrySnapshot)] = []
    @Published var catalog: CatalogResult?
    @Published var page: Page = .hub
    /// A command the Command → Table page should run when it appears.
    @Published var pendingCommand: String?
    /// Goroutines page filter, set from a process row.
    @Published var goroutineFilter: String?

    var onShowWindow: ((Page?) -> Void)?
    /// Each grid's state lives as long as the app, so switching pages keeps
    /// filters, sorts, groupings and selections.
    private var grids: [String: GridModel] = [:]
    func grid(_ id: String) -> GridModel {
        if let g = grids[id] { return g }
        let g = GridModel(id: id)
        grids[id] = g
        return g
    }
    private var tasks: [Task<Void, Never>] = []
    let launcher = DaemonLauncher()

    func connect() {
        tasks.forEach { $0.cancel() }
        tasks = []
        client?.close()
        client = nil
        connection = .connecting("Connecting to godeep…")
        Task {
            do {
                let c = try await launcher.connect { p in
                    Task { @MainActor in
                        if case .starting(let exe) = p { self.connection = .connecting("Starting \((exe as NSString).lastPathComponent) --tray…") }
                    }
                }
                c.onDisconnect { [weak self] in
                    Task { @MainActor in
                        guard let self, self.client === c else { return }
                        self.client = nil
                        self.connection = .failed("godeep stopped (the daemon exited or was quit).")
                    }
                }
                self.client = c
                self.connection = .connected
                self.ping = try? await c.call("daemon.ping", as: PingResult.self)
                self.catalog = try? await c.call("catalog.get", as: CatalogResult.self)
                self.startStreams(c)
            } catch {
                self.connection = .failed(error.localizedDescription)
            }
        }
    }

    private func startStreams(_ c: HostIPCClient) {
        // The tray menu's "open page" arrives here (godeep's UIHub).
        tasks.append(Task { [weak self] in
            guard let st = try? c.open("ui.listen") else { return }
            for await line in st.events.lines() {
                guard let ev = try? JSONDecoder().decode(UIEvent.self, from: Data(line.utf8)) else { continue }
                await MainActor.run { self?.onShowWindow?(ev.page.flatMap(Page.init(name:))) }
            }
        })
        tasks.append(Task { [weak self] in
            guard let st = try? c.open("telemetry.subscribe", TelemetryParams(intervalMs: 1000)) else { return }
            for await line in st.events.lines() {
                guard let snap = try? JSONDecoder().decode(TelemetrySnapshot.self, from: Data(line.utf8)) else { continue }
                await MainActor.run {
                    guard let self else { return }
                    self.telemetry = snap
                    self.telemetryHistory.append((Date(), snap))
                    if self.telemetryHistory.count > 3600 { self.telemetryHistory.removeFirst(self.telemetryHistory.count - 3600) }
                }
            }
        })
    }

    func refreshCatalog() async {
        guard let c = client else { return }
        if let cat = try? await c.call("catalog.get", as: CatalogResult.self) { catalog = cat }
        if let p = try? await c.call("daemon.ping", as: PingResult.self) { ping = p }
    }

    /// Quit GoDeep: stop the daemon, then the app (as the tray's Quit does
    /// on Windows and Linux).
    func quitAll() {
        Task {
            if let c = client { try? await c.call("daemon.shutdown", NoParams()) }
            NSApp.terminate(nil)
        }
    }

    func run(_ command: String) {
        pendingCommand = command
        page = .run
    }
}

/// Convenience for pages: the call, timed, as a table.
extension HostIPCClient {
    func table<R: Decodable & Encodable>(_ method: String, _ params: some Encodable = NoParams(), as: [R].Type,
                                         columns: [String]? = nil) async throws -> (DataTable, Int64) {
        let t0 = Date()
        let items = try await call(method, params, as: [R]?.self) ?? []
        return (DataTable.from(items, columns: columns), Int64(Date().timeIntervalSince(t0) * 1000))
    }
}
