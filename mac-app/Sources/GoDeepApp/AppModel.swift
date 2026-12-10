import AppKit
import GoDeepKit
import SwiftUI

/// The pages of the window. Raw values are the page names hostipc's
/// UIEvent uses ("hub", "shell", "procs", "files", "sql", "focus", "logs"),
/// plus the Mac's extra tables.
enum Page: String, CaseIterable, Identifiable {
    case hub, procs, goroutines, run, shell, sql, settings, targets, files, logs, telemetry, commands, devices, ports, volumes, features, focus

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
        case .targets: return "Native UI Targets"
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
        case .targets: return "square.grid.3x3.topleft.filled"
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
        ("Data", [.sql, .settings, .targets, .files]),
        ("System", [.devices, .ports, .volumes, .features, .focus]),
    ]

    /// Names from the tray and `--page` ("hub", "shell", …) and aliases.
    init?(name: String) {
        if let p = Page(rawValue: name) { self = p; return }
        switch name {
        case "processes", "ps": self = .procs
        case "log", "dmesg": self = .logs
        case "db", "database": self = .sql
        case "target", "ui_targets": self = .targets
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
    /// This app's column of ui_targets (ui.target), read after connecting.
    @Published var target: UITargetResult?
    /// False when /etc/hosts doesn't match the focus policy yet (a block
    /// started or ended and nobody approved the change): the menu bar and
    /// the Focus page then offer to apply it with Touch ID.
    @Published var hostsInSync = true
    private var lastFocusActive: Bool?
    @Published var page: Page = .hub
    // Window state, in memory only: a native UI keeps nothing between
    // launches (skill one-app: state lives in godeep.db, not UserDefaults).
    @Published var showSidebar = true
    @Published var sqlDB = ""
    @Published var sqlTab = 0
    @Published var filesPath = "host:"
    /// The SQL page's table (the Banquet Bar sets and shows it).
    @Published var sqlTable: String?
    /// SQL the SQL page should run when it appears (from the Banquet Bar).
    @Published var pendingSQL: String?
    /// A command the Command → Table page should run when it appears.
    @Published var pendingCommand: String?
    /// Goroutines page filter, set from a process row.
    @Published var goroutineFilter: String?

    var onShowWindow: ((Page?) -> Void)?

    /// The grid a page's address describes (columns, sort, filter).
    static func primaryGrid(_ p: Page) -> String? {
        switch p {
        case .hub, .shell: return nil
        case .sql: return "sql.browse"
        case .focus: return "focus.hosts"
        case .commands, .devices, .ports, .volumes, .features: return "catalog.\(p.rawValue)"
        default: return p.rawValue
        }
    }

    /// Goes where a Banquet Bar address says. Returns why not, or nil.
    func go(to text: String) -> String? {
        let target: GoDeepAddress.Target
        do { target = try GoDeepAddress.resolve(text, pages: Page.allCases.map(\.rawValue)) } catch {
            return error.localizedDescription
        }
        switch target {
        case .page(let id, let intent):
            guard let p = Page(rawValue: id) else { return "no page \(id)" }
            page = p
            if let gid = Self.primaryGrid(p) { grid(gid).apply(intent) }
        case .database(let db, let table, let intent):
            sqlDB = db
            sqlTable = table
            page = .sql
            if let sql = intent.sql { pendingSQL = sql } else {
                sqlTab = 0
                grid("sql.browse").apply(intent)
            }
        case .folder(let path):
            filesPath = path
            page = .files
        }
        return nil
    }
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
                await self.refreshTarget()
                await self.refreshHostsState()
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
            for await ev in st.events.protobuf(UIEvent.self, message: "UIEvent") {
                await MainActor.run { self?.onShowWindow?(ev.page.flatMap(Page.init(name:))) }
            }
        })
        tasks.append(Task { [weak self] in
            guard let st = try? c.open("telemetry.subscribe", TelemetryParams(intervalMs: 1000)) else { return }
            for await snap in st.events.protobuf(TelemetrySnapshot.self, message: "TelemetrySnapshot") {
                await MainActor.run {
                    guard let self else { return }
                    self.telemetry = snap
                    if self.lastFocusActive != snap.focus_active {
                        self.lastFocusActive = snap.focus_active
                        Task { await self.refreshHostsState() }
                    }
                    self.telemetryHistory.append((Date(), snap))
                    if self.telemetryHistory.count > 3600 { self.telemetryHistory.removeFirst(self.telemetryHistory.count - 3600) }
                }
            }
        })
    }

    func refreshHostsState() async {
        guard let c = client, let st = try? await c.call("focus.status", as: FocusStatusResult.self) else { return }
        hostsInSync = systemInSync(st)
    }

    /// Whether the rest of the Mac matches the block: /etc/hosts (the
    /// daemon can tell) and the firewall half, which only root can read,
    /// so the app remembers which block it applied, on which boot (pf
    /// forgets its rules at a restart; the end timer undoes them on time).
    func systemInSync(_ st: FocusStatusResult) -> Bool {
        guard st.hosts_in_sync ?? true else { return false }
        let applied = UserDefaults.standard.string(forKey: Self.appliedKey) ?? ""
        if st.active { return applied == Self.appliedStamp(st.ends_at ?? "") }
        // Ended: in sync unless a block we applied would still be in force.
        let parts = applied.split(separator: "|").map(String.init)
        guard parts.count == 2, parts[1] == Self.bootStamp(),
              let end = ISO8601DateFormatter.lenient(parts[0]) else { return true }
        return end <= Date()
    }

    static let appliedKey = "focus.applied"
    static func appliedStamp(_ endsAt: String) -> String { endsAt + "|" + bootStamp() }
    static func bootStamp() -> String {
        var tv = timeval(), size = MemoryLayout<timeval>.size
        sysctlbyname("kern.boottime", &tv, &size, nil, 0)
        return String(tv.tv_sec)
    }

    /// Makes /etc/hosts match the focus policy, asking macOS for an
    /// administrator (Touch ID or password). Returns a line for the person,
    /// or nil when there was nothing to do.
    func applySystemHosts() async -> (message: String, ok: Bool)? {
        guard let c = client else { return nil }
        let hf: FocusHostsResult
        do { hf = try await c.call("focus.hosts", as: FocusHostsResult.self) } catch {
            return (error.localizedDescription, false)
        }
        guard let st = try? await c.call("focus.status", as: FocusStatusResult.self) else { return nil }
        if systemInSync(st) { hostsInSync = true; return nil }
        guard hf.path == HostsFile.path else { return ("godeep asked to write \(hf.path), not \(HostsFile.path)", false) }
        do {
            let end = hf.ends_at.flatMap(ISO8601DateFormatter.lenient)
            let a = try HostsAdmin.apply(hf, endsAt: st.active ? end : nil)
            UserDefaults.standard.set(st.active ? Self.appliedStamp(st.ends_at ?? "") : "", forKey: Self.appliedKey)
            await refreshHostsState()
            if !st.active || (a.names == 0 && a.addrs == 0) {
                return ("Block ended for the whole Mac: every site opens again", true)
            }
            var line = "Blocked in every app: \(a.addrs) addresses in the firewall, \(a.names) names in /etc/hosts"
            if !a.exempt.isEmpty {
                line += " · \(a.exempt.filter { !$0.hasPrefix("www.") }.joined(separator: ", ")) only in /etc/hosts (shares Google's servers)"
            }
            return (line, true)
        } catch {
            await refreshHostsState()
            return (error.localizedDescription, false)
        }
    }

    func refreshTarget() async {
        guard let c = client else { return }
        if let t = try? await c.call("ui.target", UITargetParams(target: UITargetResult.current), as: UITargetResult.self) {
            target = t
        }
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
            // A remote godeep keeps running: its daemon.shutdown would power
            // that machine off (the service refuses it anyway).
            if let c = client, !launcher.remote { try? await c.call("daemon.shutdown", NoParams()) }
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
