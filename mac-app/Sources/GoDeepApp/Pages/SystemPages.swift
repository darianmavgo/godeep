import AppKit
import GoDeepKit
import SwiftUI

// MARK: Overview

struct OverviewPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient

    var body: some View {
        let vitals = app.grid("hub.vitals")
        let top = app.grid("hub.top")
        VSplitView {
            HStack(alignment: .top, spacing: 0) {
                tiles
            }
            .frame(minHeight: 110, idealHeight: 120, maxHeight: 140)
            TableBrowser(model: vitals, title: "Vitals", refresh: { await loadVitals(vitals) }, autoRefresh: 1)
                .frame(minHeight: 160)
            TableBrowser(model: top, title: "Busiest processes", refresh: { await loadTop(top) }, autoRefresh: 2,
                         onActivate: { row in app.goroutineFilter = row.first.map { "pid=\($0)" }; app.page = .goroutines })
                .frame(minHeight: 160)
        }
        .task {
            await loadVitals(vitals)
            await loadTop(top)
        }
    }

    private var tiles: some View {
        let t = app.telemetry
        let items: [(String, String, String)] = [
            ("Uptime", t.map { CellFormat.duration(ms: Double($0.uptime_ms)) } ?? "–", "clock"),
            ("Processes", t.map { String($0.proc_count) } ?? "–", "cpu"),
            ("Goroutines", t.map { String($0.goroutines) } ?? "–", "point.3.connected.trianglepath.dotted"),
            ("Heap", t.map { CellFormat.byteSize(Int64($0.heap_bytes)) } ?? "–", "memorychip"),
            ("GC cycles", t.map { String($0.gc_cycles) } ?? "–", "arrow.3.trianglepath"),
            ("Cores", t.map { String($0.gomaxprocs) } ?? "–", "square.grid.3x3"),
        ]
        return HStack(spacing: 10) {
            ForEach(items, id: \.0) { it in
                VStack(alignment: .leading, spacing: 4) {
                    Label(it.0, systemImage: it.2).font(.system(size: 11)).foregroundStyle(Color.gdDim)
                    Text(it.1).font(.system(size: 22, weight: .semibold).monospacedDigit())
                    Sparkline(values: app.telemetryHistory.suffix(60).map { v in
                        switch it.0 {
                        case "Processes": return Double(v.1.proc_count)
                        case "Goroutines": return Double(v.1.goroutines)
                        case "Heap": return Double(v.1.heap_bytes)
                        case "GC cycles": return Double(v.1.gc_cycles)
                        default: return Double(v.1.uptime_ms)
                        }
                    })
                    .frame(height: 18)
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: 8).fill(Color.gdPage))
                .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.gdRule))
            }
        }
        .padding(10)
    }

    private func loadVitals(_ g: GridModel) async {
        let t0 = Date()
        guard let p = try? await client.call("daemon.ping", as: PingResult.self) else { return }
        var rows: [[String]] = [
            ["version", p.version], ["host", "\(p.goos)/\(p.goarch)"], ["go", p.go_version],
            ["GOMAXPROCS", String(p.gomaxprocs)], ["daemon pid", String(p.host_pid)],
            ["booted", Date(timeIntervalSince1970: Double(p.boot_unix_ms) / 1000).formatted(date: .abbreviated, time: .standard)],
            ["uptime", CellFormat.duration(ms: Double(p.uptime_ms))], ["UI connected", p.ui_connected ? "yes" : "no"],
            ["control socket", client.socketPath],
        ]
        if let t = app.telemetry {
            rows += [["goroutines", String(t.goroutines)], ["processes", String(t.proc_count)],
                     ["heap", CellFormat.byteSize(Int64(t.heap_bytes))], ["total memory", CellFormat.byteSize(Int64(t.total_bytes))],
                     ["GC cycles", String(t.gc_cycles)], ["user CPU", String(format: "%.2f s", t.user_cpu_seconds)],
                     ["focus", t.focus_active ? "active" : "off"]]
        }
        if let c = app.catalog { rows += [["board", c.board]] }
        g.setSource(DataTable(names: ["field", "value"], rows: rows), ms: Int64(Date().timeIntervalSince(t0) * 1000))
    }

    private func loadTop(_ g: GridModel) async {
        do {
            let (t, ms) = try await client.table("proc.list", as: [ProcInfo].self,
                                                 columns: ["numeric_pid", "name", "state", "goroutines", "uptime", "goroutine_states"])
            if g.sortKeys.isEmpty { g.sortKeys = [SortKey("goroutines", ascending: false)] }
            if g.numericStyle == .plain && g.loadedAt == nil { g.numericStyle = .bars }
            g.setSource(t, ms: ms)
        } catch { g.setError(error) }
    }
}

struct Sparkline: View {
    var values: [Double]
    var body: some View {
        GeometryReader { geo in
            if let lo = values.min(), let hi = values.max(), values.count > 1 {
                Path { p in
                    for (i, v) in values.enumerated() {
                        let x = geo.size.width * CGFloat(i) / CGFloat(values.count - 1)
                        let y = geo.size.height * (hi > lo ? 1 - CGFloat((v - lo) / (hi - lo)) : 0.5)
                        if i == 0 { p.move(to: CGPoint(x: x, y: y)) } else { p.addLine(to: CGPoint(x: x, y: y)) }
                    }
                }
                .stroke(Color.gdAccent, lineWidth: 1.2)
            }
        }
    }
}

// MARK: Processes

struct ProcessesPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @State private var confirmKill: [[String]] = []

    var body: some View {
        let g = app.grid("procs")
        TableBrowser(model: g, title: "Processes", refresh: { await load(g) }, autoRefresh: 1,
                     onActivate: { row in showGoroutines(row, g) },
                     onDelete: { rows in confirmKill = rows.filter { killable($0, g) } },
                     rowMenu: { row in
                         [MenuAction.item("Show Goroutines") { showGoroutines(row, g) },
                          MenuAction.item("Kill \(name(row, g))", enabled: killable(row, g)) { confirmKill = [row] }]
                     })
        .task { await load(g) }
        .confirmationDialog("Kill \(confirmKill.count) process\(confirmKill.count == 1 ? "" : "es")?",
                            isPresented: Binding(get: { !confirmKill.isEmpty }, set: { if !$0 { confirmKill = [] } })) {
            Button("Kill", role: .destructive) {
                let rows = confirmKill
                Task {
                    for r in rows {
                        if let pid = pid(r, g) {
                            do { try await client.call("proc.kill", PIDParams(pid: pid)) } catch { g.setError(error) }
                        }
                    }
                    await load(g)
                }
            }
        } message: {
            Text(confirmKill.map { "\(name($0, g)) (pid \(pid($0, g).map(String.init) ?? "?"))" }.joined(separator: "\n"))
        }
    }

    private func col(_ row: [String], _ g: GridModel, _ name: String) -> String? {
        g.display.index(of: name).map { row[$0] }
    }
    private func pid(_ row: [String], _ g: GridModel) -> Int? { col(row, g, "numeric_pid").flatMap { Int($0) } }
    private func name(_ row: [String], _ g: GridModel) -> String { col(row, g, "name") ?? "process" }
    private func killable(_ row: [String], _ g: GridModel) -> Bool { col(row, g, "killable") == "true" && (pid(row, g) ?? 0) > 1 }

    private func showGoroutines(_ row: [String], _ g: GridModel) {
        if let p = pid(row, g) { app.goroutineFilter = "pid=\(p)" }
        app.page = .goroutines
    }

    private func load(_ g: GridModel) async {
        do {
            let (t, ms) = try await client.table("proc.list", as: [ProcInfo].self,
                                                 columns: ["numeric_pid", "ppid", "name", "state", "uptime", "goroutines", "goroutine_states", "killable", "pid"])
            g.setSource(t, ms: ms)
        } catch { g.setError(error) }
    }
}

extension MenuAction {
    static func item(_ title: String, enabled: Bool = true, _ fn: @escaping () -> Void) -> NSMenuItem {
        let a = MenuAction(fn)
        let it = NSMenuItem(title: title, action: enabled ? #selector(MenuAction.fire) : nil, keyEquivalent: "")
        it.target = a
        it.representedObject = a
        it.isEnabled = enabled
        return it
    }
}

// MARK: Goroutines

struct GoroutinesPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient

    var body: some View {
        let g = app.grid("goroutines")
        TableBrowser(model: g, title: "Goroutines", refresh: { await load(g) }, autoRefresh: 0) {
            Menu("Quick views") {
                Button("By process") { g.mode = .grouped(["proc"], .count) }
                Button("By state") { g.mode = .grouped(["state"], .count) }
                Button("By function") { g.mode = .grouped(["function"], .count) }
                Button("Process × state (pivot)") { g.mode = .pivot(rows: "proc", columns: "state", measure: nil, .count) }
                Button("Waiting on (pivot)") { g.mode = .pivot(rows: "waiting", columns: "state", measure: nil, .count) }
                Divider()
                Button("All rows") { g.mode = .rows }
            }
            .fixedSize()
        }
        .task {
            if let f = app.goroutineFilter {
                g.filterText = f
                app.goroutineFilter = nil
            }
            await load(g)
        }
    }

    private func load(_ g: GridModel) async {
        do {
            let (t, ms) = try await client.table("proc.goroutines", as: [GoroutineInfo].self,
                                                 columns: ["gid", "pid", "proc", "state", "waiting", "function", "locked"])
            g.setSource(t, ms: ms)
        } catch { g.setError(error) }
    }
}

// MARK: Telemetry

struct TelemetryPage: View {
    @EnvironmentObject var app: AppModel

    var body: some View {
        let g = app.grid("telemetry")
        TableBrowser(model: g, title: "Telemetry (1 s samples)", refresh: { load(g) }, autoRefresh: 1)
            .task {
                if g.loadedAt == nil {
                    g.sortKeys = [SortKey("time", ascending: false)]
                    g.numericStyle = .heat
                }
                load(g)
            }
    }

    private func load(_ g: GridModel) {
        let f = DateFormatter()
        f.dateFormat = "HH:mm:ss"
        var prev: TelemetrySnapshot?
        var rows: [[String]] = []
        for (d, s) in app.telemetryHistory {
            let dHeap = prev.map { Int64(s.heap_bytes) - Int64($0.heap_bytes) } ?? 0
            let dG = prev.map { Int64(s.goroutines) - Int64($0.goroutines) } ?? 0
            let dGC = prev.map { Int64(s.gc_cycles) - Int64($0.gc_cycles) } ?? 0
            let cpu = prev.map { s.user_cpu_seconds - $0.user_cpu_seconds } ?? 0
            rows.append([f.string(from: d), String(s.uptime_ms), String(s.proc_count), String(s.goroutines), String(dG),
                         String(s.heap_bytes), String(dHeap), String(s.total_bytes), String(s.gc_cycles), String(dGC),
                         String(format: "%.3f", cpu), s.focus_active ? "true" : "false"])
            prev = s
        }
        g.setSource(DataTable(names: ["time", "uptime_ms", "procs", "goroutines", "goroutines_delta", "heap_bytes", "heap_delta",
                                      "total_bytes", "gc_cycles", "gc_delta", "cpu_s", "focus"], rows: rows))
    }
}

// MARK: Catalog tables

struct CatalogPage: View {
    @EnvironmentObject var app: AppModel
    var page: Page

    var body: some View {
        let g = app.grid("catalog.\(page.rawValue)")
        TableBrowser(model: g, title: page.title, refresh: { await app.refreshCatalog(); load(g) },
                     onActivate: activate(g))
            .task { load(g) }
            .onChange(of: app.catalog?.version) { _, _ in load(g) }
    }

    private func activate(_ g: GridModel) -> (([String]) -> Void)? {
        switch page {
        case .commands:
            return { row in if let i = g.display.index(of: "name") { app.run(row[i]) } }
        case .volumes:
            return { row in
                if let i = g.display.index(of: "name") {
                    app.pendingCommand = nil
                    UserDefaults.standard.set("\(row[i]):", forKey: "files.path")
                    app.page = .files
                }
            }
        default:
            return nil
        }
    }

    private func load(_ g: GridModel) {
        guard let c = app.catalog else { return }
        let t: DataTable
        switch page {
        case .commands: t = DataTable.from(c.commands ?? [], columns: ["name", "category", "kind", "usage"])
        case .devices: t = DataTable.from(c.devices ?? [], columns: ["name", "compatible", "state", "pid", "restarts"])
        case .ports: t = DataTable.from(c.ports ?? [], columns: ["name", "type", "calls", "servers"])
        case .volumes: t = DataTable.from(c.volumes ?? [], columns: ["name", "type", "label", "writable"])
        default: t = DataTable.from(c.features ?? [], columns: ["name", "state", "help"])
        }
        g.setSource(t)
    }
}

// MARK: Focus

struct FocusPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @State private var status: FocusStatusResult?
    @State private var host = ""
    @State private var spec = "25m"
    @State private var error: String?
    @State private var message: String?
    @FocusState private var siteFocused: Bool

    var body: some View {
        let g = app.grid("focus.hosts")
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Circle().fill(status?.active == true ? Color.gdOK : Color.gdDim).frame(width: 9, height: 9)
                Text(status?.active == true ? "Focus on · \(CellFormat.duration(ms: Double((status?.remaining_sec ?? 0) * 1000))) left" : "Focus off")
                    .font(.system(size: 13, weight: .semibold))
                Spacer()
                TextField("duration or until HH:MM", text: $spec).frame(width: 150)
                Button(status?.active == true ? "Stop" : "Start") {
                    act(FocusActionParams(action: status?.active == true ? "stop" : "start", spec: spec), g)
                }
            }
            .padding(10)
            .background(Color.gdHead)
            // Add sites: type or paste one or many (cnn.com, a URL, a list),
            // Return blocks them.
            HStack(spacing: 8) {
                Image(systemName: "hand.raised").foregroundStyle(Color.gdDim)
                TextField("Sites to block or allow: cnn.com, https://x.com/home, … (Return blocks)", text: $host)
                    .textFieldStyle(.roundedBorder)
                    .focused($siteFocused)
                    .onSubmit { add("block", g) }
                Button("Block") { add("block", g) }.disabled(host.isEmpty)
                Button("Allow") { add("allow", g) }.disabled(host.isEmpty)
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            presets(g)
            if !app.hostsInSync {
                // The block (or its end) hasn't reached the rest of the Mac
                // (/etc/hosts and the firewall): godeep's own network has
                // it, Safari and Chrome don't yet.
                HStack(spacing: 8) {
                    Image(systemName: "touchid").foregroundStyle(Color.gdWarn)
                    Text(status?.active == true ? "Safari, Chrome and other apps aren't blocked yet: the firewall and /etc/hosts need an administrator."
                                               : "The block has ended, but Safari, Chrome and other apps may still be blocked.")
                        .font(.system(size: 11.5))
                    Spacer()
                    Button(status?.active == true ? "Block in All Apps…" : "Remove from /etc/hosts…") { applyHosts(g) }
                        .buttonStyle(.borderedProminent).controlSize(.small)
                        .help("macOS asks for Touch ID or your password")
                }
                .padding(.horizontal, 10).padding(.vertical, 6)
                .background(Color.gdWarn.opacity(0.10))
            }
            if let message { Text(message).foregroundStyle(Color.gdOK).font(.system(size: 11)).padding(.horizontal, 10).padding(.bottom, 4).frame(maxWidth: .infinity, alignment: .leading) }
            if let error { Text(error).foregroundStyle(Color.gdError).font(.system(size: 11)).padding(.horizontal, 10).padding(.bottom, 4).frame(maxWidth: .infinity, alignment: .leading) }
            Divider()
            TableBrowser(model: g, title: "Hosts", refresh: { await load(g) },
                         onDelete: { rows in
                             for r in rows { act(FocusActionParams(action: r[1] == "blocked" ? "unblock" : "unallow", hosts: [r[0]]), g) }
                         })
        }
        .task { await load(g); siteFocused = true }
    }

    /// One-click sites from ui_targets' focus_presets; ones already
    /// blocked are hidden.
    @ViewBuilder private func presets(_ g: GridModel) -> some View {
        let blocked = Set(status?.blocked_hosts ?? [])
        let sites = (app.target?.list("focus_presets") ?? []).filter { !blocked.contains($0) }
        if !sites.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    Text("Quick block:").font(.system(size: 11)).foregroundStyle(Color.gdDim)
                    ForEach(sites, id: \.self) { site in
                        Button("+ \(site)") { act(FocusActionParams(action: "block", hosts: [site]), g) }
                            .buttonStyle(.bordered).controlSize(.small)
                    }
                }
                .padding(.horizontal, 10)
            }
            .padding(.bottom, 6)
        }
    }

    private func add(_ action: String, _ g: GridModel) {
        let text = host.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        act(FocusActionParams(action: action, hosts: [text]), g) { ok in if ok { host = "" } }
    }

    private func act(_ p: FocusActionParams, _ g: GridModel, done: ((Bool) -> Void)? = nil) {
        Task {
            do {
                var st = try await client.call("focus.action", p, as: FocusStatusResult.self)
                let verbs = ["block": "Blocked", "unblock": "Unblocked", "allow": "Allowed", "unallow": "Removed from allow list", "start": "Started", "stop": "Stopped"]
                var parts: [String] = []
                if !app.systemInSync(st) {
                    // The daemon couldn't write /etc/hosts (no prompt from
                    // a daemon): ask macOS for Touch ID or the password.
                    st.sync_note = nil
                    if let r = await app.applySystemHosts() {
                        if r.ok { parts.append(r.message) } else { error = r.message }
                    }
                    if let fresh = try? await client.call("focus.status", as: FocusStatusResult.self) { st.blocked_hosts = fresh.blocked_hosts; st.allowed_hosts = fresh.allowed_hosts }
                } else { error = nil }
                status = st
                let line = st.summary(verb: verbs[p.action] ?? p.action)
                if !line.isEmpty { parts.insert(line, at: 0) }
                message = parts.isEmpty ? nil : parts.joined(separator: " · ")
                fill(g)
                done?(true)
            } catch {
                self.error = error.localizedDescription
                message = nil
                done?(false)
            }
        }
    }

    private func applyHosts(_ g: GridModel) {
        Task {
            if let r = await app.applySystemHosts() {
                if r.ok { message = r.message; error = nil } else { error = r.message }
            }
            await load(g)
        }
    }

    private func load(_ g: GridModel) async {
        do {
            status = try await client.call("focus.status", as: FocusStatusResult.self)
            app.hostsInSync = status.map(app.systemInSync) ?? true
            fill(g)
        } catch { g.setError(error) }
    }

    private func fill(_ g: GridModel) {
        let rows = (status?.blocked_hosts ?? []).map { [$0, "blocked"] } + (status?.allowed_hosts ?? []).map { [$0, "allowed"] }
        g.setSource(DataTable(names: ["host", "list"], rows: rows))
        g.note = "⌫ removes a host"
    }
}
