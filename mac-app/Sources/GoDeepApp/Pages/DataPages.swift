import AppKit
import GoDeepKit
import SwiftUI

// MARK: SQL

/// godeep.db (or any SQLite file on a godeep volume) through the kernel's
/// own SQLite: browse a table page by page, run SQL, read the schema.
struct SQLPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @AppStorage("sql.db") private var dbPath = ""
    @AppStorage("sql.query") private var query = "SELECT ns, count(*) AS keys, max(updated) AS last_updated FROM settings GROUP BY ns ORDER BY keys DESC"
    @AppStorage("sql.tab") private var tab = 0
    @State private var tables: [SQLTableInfo] = []
    @State private var tableSearch = ""
    @State private var total: Int?
    @State private var loadedRows = 0
    @State private var error: String?
    @State private var history: [String] = UserDefaults.standard.stringArray(forKey: "sql.history") ?? []

    static let page = 5000

    var body: some View {
        let browse = app.grid("sql.browse")
        let result = app.grid("sql.result")
        let schema = app.grid("sql.schema")
        HSplitView {
            VStack(spacing: 0) {
                HStack {
                    TextField("db: GODEEPDATA:godeep/godeep.db", text: $dbPath)
                        .textFieldStyle(.roundedBorder).font(.system(size: 11, design: .monospaced))
                        .onSubmit { Task { await loadTables() } }
                    Button { Task { await loadTables() } } label: { Image(systemName: "arrow.clockwise") }.buttonStyle(.plain)
                }
                .padding(8)
                TextField("Find table", text: $tableSearch).textFieldStyle(.roundedBorder).padding(.horizontal, 8)
                List(selection: $app.sqlTable) {
                    ForEach(["table", "view"], id: \.self) { kind in
                        let ts = tables.filter { $0.kind == kind && (tableSearch.isEmpty || $0.name.localizedCaseInsensitiveContains(tableSearch)) }
                        if !ts.isEmpty {
                            Section(kind == "table" ? "Tables" : "Views") {
                                ForEach(ts, id: \.name) { t in
                                    HStack {
                                        Image(systemName: kind == "table" ? "tablecells" : "eye").foregroundStyle(Color.gdDim)
                                        Text(t.name).lineLimit(1)
                                        Spacer()
                                        Pill(text: "\(t.columns?.count ?? 0)")
                                    }
                                    .tag(t.name)
                                }
                            }
                        }
                    }
                }
                if let error { Text(error).font(.system(size: 11)).foregroundStyle(Color.gdError).padding(6) }
            }
            .frame(minWidth: 200, idealWidth: 240, maxWidth: 360)

            VStack(spacing: 0) {
                Picker("", selection: $tab) {
                    Text("Browse").tag(0)
                    Text("Query").tag(1)
                    Text("Schema").tag(2)
                }
                .pickerStyle(.segmented).fixedSize().padding(6)
                Divider()
                switch tab {
                case 1: queryView(result)
                case 2: TableBrowser(model: schema, title: "Schema · \(app.sqlTable ?? "")")
                default:
                    TableBrowser(model: browse, title: app.sqlTable ?? "Pick a table", refresh: { await browseTable(browse, reset: true) }) {
                        if let total, loadedRows < total {
                            Button("Load \(min(Self.page, total - loadedRows)) more") { Task { await browseTable(browse, reset: false) } }
                            Button("Load all \(total)") { Task { await browseAll(browse) } }
                        }
                    }
                }
            }
        }
        .task { await reloadTables(browse, schema) }
        .onChange(of: dbPath) { _, _ in Task { await reloadTables(browse, schema) } }
        .onChange(of: app.pendingSQL) { _, _ in runPending(result) }
        .onAppear { runPending(result) }
        .onChange(of: app.sqlTable) { _, _ in
            Task {
                await browseTable(browse, reset: true)
                fillSchema(schema)
            }
        }
    }

    /// Lists the tables; when the table was already chosen (by the Banquet
    /// Bar, or before the page last closed) it is browsed here, since its
    /// onChange won't fire.
    private func reloadTables(_ browse: GridModel, _ schema: GridModel) async {
        let before = app.sqlTable
        await loadTables()
        if before != nil, app.sqlTable == before {
            await browseTable(browse, reset: true)
            fillSchema(schema)
        }
    }

    /// SQL from the Banquet Bar (an address the grid can't show as is).
    private func runPending(_ result: GridModel) {
        guard let sql = app.pendingSQL else { return }
        app.pendingSQL = nil
        tab = 1
        query = sql
        Task { await run(result) }
    }

    private func queryView(_ result: GridModel) -> some View {
        VSplitView {
            VStack(spacing: 0) {
                TextEditor(text: $query)
                    .font(.system(size: 13, design: .monospaced))
                    .scrollContentBackground(.hidden)
                    .background(Color.gdPage)
                HStack {
                    Button("Run") { Task { await run(result) } }.keyboardShortcut(.return, modifiers: .command)
                    Text("⌘↩").foregroundStyle(Color.gdDim).font(.system(size: 11))
                    Menu("History") {
                        ForEach(history, id: \.self) { h in Button(String(h.prefix(90))) { query = h } }
                    }
                    .fixedSize()
                    Menu("Snippets") {
                        Button("Settings by namespace") { query = "SELECT ns, count(*) AS keys, max(updated) AS last_updated FROM settings GROUP BY ns ORDER BY keys DESC" }
                        Button("Schema objects") { query = "SELECT name, type FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name" }
                        if let s = app.sqlTable { Button("SELECT * FROM \(s)") { query = "SELECT * FROM \"\(s)\" LIMIT 1000" } }
                    }
                    .fixedSize()
                    Spacer()
                    Text("up to 5000 rows per statement · the last statement's rows are shown").font(.system(size: 11)).foregroundStyle(Color.gdDim)
                }
                .padding(6)
                .background(Color.gdHead)
            }
            .frame(minHeight: 110, idealHeight: 150)
            TableBrowser(model: result, title: "Result").frame(minHeight: 200)
        }
    }

    private func loadTables() async {
        do {
            tables = try await client.call("sql.tables", SQLTablesParams(dbPath: dbPath), as: [SQLTableInfo]?.self) ?? []
            error = nil
            if app.sqlTable == nil || !tables.contains(where: { $0.name == app.sqlTable }) {
                app.sqlTable = tables.first { $0.name == "settings" }?.name ?? tables.first?.name
            }
        } catch { self.error = error.localizedDescription }
    }

    private func q(_ sql: String, limit: Int = page) async throws -> SQLQueryResult {
        try await client.call("sql.query", SQLQueryParams(dbPath: dbPath, sql: sql, limit: limit), as: SQLQueryResult.self)
    }

    private static func ident(_ s: String) -> String { "\"" + s.replacingOccurrences(of: "\"", with: "\"\"") + "\"" }

    private func browseTable(_ g: GridModel, reset: Bool) async {
        guard let t = app.sqlTable else { return }
        do {
            if reset {
                total = Int(try await q("SELECT count(*) FROM \(Self.ident(t))").rows?.first?.first ?? "")
                loadedRows = 0
            }
            let t0 = Date()
            let r = try await q("SELECT * FROM \(Self.ident(t)) LIMIT \(Self.page) OFFSET \(loadedRows)")
            let rows = (reset ? [] : g.source.rows) + (r.rows ?? [])
            loadedRows = rows.count
            g.setSource(DataTable(names: r.columns ?? g.source.columns.map(\.name), rows: rows), ms: Int64(Date().timeIntervalSince(t0) * 1000))
            g.note = total.map { "\(loadedRows) of \($0) loaded" }
        } catch { g.setError(error) }
    }

    private func browseAll(_ g: GridModel) async {
        while let total, loadedRows < total {
            let before = loadedRows
            await browseTable(g, reset: false)
            if loadedRows == before { break }
        }
    }

    private func fillSchema(_ g: GridModel) {
        guard let t = tables.first(where: { $0.name == app.sqlTable }) else { return }
        g.setSource(DataTable.from(t.columns ?? [], columns: ["name", "type", "not_null", "primary_key"]))
    }

    private func run(_ g: GridModel) async {
        let sql = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !sql.isEmpty else { return }
        history.removeAll { $0 == sql }
        history.insert(sql, at: 0)
        history = Array(history.prefix(30))
        UserDefaults.standard.set(history, forKey: "sql.history")
        do {
            let r = try await q(sql)
            g.mode = .rows
            g.setSource(DataTable(names: r.columns ?? [], rows: r.rows ?? []), ms: r.elapsed_ms)
            g.note = r.truncated ? "truncated at \(r.row_count) rows" : nil
        } catch { g.setError(error) }
    }
}

// MARK: Settings (godeep.db namespaces)

struct SettingsPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @State private var namespaces: [String] = []
    @State private var ns: String?
    @State private var editing: SettingsItem?
    @State private var deleting: [[String]] = []

    var body: some View {
        let g = app.grid("settings")
        HSplitView {
            List(selection: $ns) {
                Section("Namespaces") {
                    ForEach(namespaces, id: \.self) { (n: String) in Text(n).font(.system(size: 12, design: .monospaced)).tag(Optional(n)) }
                }
            }
            .frame(minWidth: 170, idealWidth: 210, maxWidth: 320)
            TableBrowser(model: g, title: ns ?? "Settings", refresh: { await load(g) },
                         onActivate: { row in edit(row, g) },
                         onDelete: { deleting = $0 }) {
                Button { editing = SettingsItem(namespace: ns ?? "", key: "", value: "", updated: "") } label: {
                    Label("New", systemImage: "plus")
                }
                .disabled(ns == nil)
            }
        }
        .task { await loadNamespaces(); await load(g) }
        .onChange(of: ns) { _, _ in Task { await load(g) } }
        .sheet(item: Binding(get: { editing.map { EditBox(item: $0) } }, set: { editing = $0?.item })) { box in
            SettingEditor(item: box.item) { item in
                Task {
                    do {
                        try await client.call("settings.set", SettingsMutateParams(namespace: item.namespace, key: item.key, value: item.value))
                        await loadNamespaces()
                        await load(g)
                    } catch { g.setError(error) }
                }
            }
        }
        .confirmationDialog("Delete \(deleting.count) setting\(deleting.count == 1 ? "" : "s") from \(ns ?? "")?",
                            isPresented: Binding(get: { !deleting.isEmpty }, set: { if !$0 { deleting = [] } })) {
            Button("Delete", role: .destructive) {
                let rows = deleting
                Task {
                    for r in rows {
                        if let k = g.display.index(of: "key") {
                            do { try await client.call("settings.delete", SettingsMutateParams(namespace: ns ?? "", key: r[k])) } catch { g.setError(error) }
                        }
                    }
                    await load(g)
                }
            }
        }
    }

    struct EditBox: Identifiable { var item: SettingsItem; var id: String { item.namespace + "\u{0}" + item.key } }

    private func edit(_ row: [String], _ g: GridModel) {
        func v(_ c: String) -> String { g.display.index(of: c).map { row[$0] } ?? "" }
        editing = SettingsItem(namespace: ns ?? "", key: v("key"), value: v("value"), updated: v("updated"))
    }

    private func loadNamespaces() async {
        namespaces = (try? await client.call("settings.namespaces", as: [String]?.self)) ?? []
        if ns == nil { ns = namespaces.first }
    }

    private func load(_ g: GridModel) async {
        guard let ns else { return }
        do {
            let (t, ms) = try await client.table("settings.list", NamespaceParams(namespace: ns), as: [SettingsItem].self,
                                                 columns: ["key", "value", "updated"])
            g.setSource(t, ms: ms)
            g.note = "⏎ edits · ⌫ deletes"
        } catch { g.setError(error) }
    }
}

struct SettingEditor: View {
    @State var item: SettingsItem
    var save: (SettingsItem) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SectionHeader(title: item.namespace)
            TextField("key", text: $item.key).textFieldStyle(.roundedBorder).font(.system(.body, design: .monospaced))
            TextEditor(text: $item.value).font(.system(size: 12, design: .monospaced))
                .frame(minHeight: 160).border(Color.gdRule)
            HStack {
                if !item.updated.isEmpty { Text("updated \(item.updated)").font(.system(size: 11)).foregroundStyle(Color.gdDim) }
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Save") { save(item); dismiss() }.keyboardShortcut(.defaultAction).disabled(item.key.isEmpty)
            }
        }
        .padding(16)
        .frame(width: 520)
    }
}

// MARK: Files

struct FilesPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @AppStorage("files.path") private var path = "host:"
    @State private var preview: VFSReadResult?
    @State private var previewAsTable = false

    var body: some View {
        let g = app.grid("files")
        let pg = app.grid("files.preview")
        VSplitView {
            TableBrowser(model: g, title: "Files", refresh: { await load(g) },
                         onActivate: { row in open(row, g, pg) }) {
                Button { up(g) } label: { Image(systemName: "arrow.up") }.help("Parent folder")
                Menu {
                    ForEach(app.catalog?.volumes ?? [], id: \.name) { v in
                        Button("\(v.name):  \(v.type)\(v.writable ? "" : " (read-only)")") { path = "\(v.name):"; Task { await load(g) } }
                    }
                } label: { Image(systemName: "externaldrive") }
                .fixedSize()
                TextField("VOLUME:path", text: $path)
                    .textFieldStyle(.roundedBorder).font(.system(size: 11, design: .monospaced))
                    .frame(minWidth: 160, maxWidth: 300)
                    .onSubmit { Task { await load(g) } }
            }
            .frame(minHeight: 200)
            if let p = preview {
                VStack(spacing: 0) {
                    HStack {
                        SectionHeader(title: p.path)
                        Pill(text: CellFormat.byteSize(p.size))
                        if p.truncated { Pill(text: "truncated", tint: .gdWarn) }
                        Spacer()
                        Toggle("As table", isOn: $previewAsTable).toggleStyle(.switch).controlSize(.small)
                            .onChange(of: previewAsTable) { _, on in if on { pg.setSource(TextTable.parse(p.text).0) } }
                        Button { preview = nil } label: { Image(systemName: "xmark") }.buttonStyle(.plain)
                    }
                    .padding(6).background(Color.gdHead)
                    if previewAsTable {
                        TableBrowser(model: pg, title: (p.path as NSString).lastPathComponent)
                    } else if p.is_binary {
                        Text("Binary file").foregroundStyle(Color.gdDim).frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        ScrollView([.vertical, .horizontal]) {
                            Text(p.text).font(.system(size: 12, design: .monospaced)).textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .topLeading).padding(8)
                        }
                    }
                }
                .frame(minHeight: 140)
            }
        }
        .task {
            if g.sortKeys.isEmpty { g.sortKeys = [SortKey("is_dir", ascending: false), SortKey("name")] }
            await load(g)
        }
        .onChange(of: path) { _, _ in Task { await load(g) } }
    }

    private func load(_ g: GridModel) async {
        do {
            let (t, ms) = try await client.table("vfs.readdir", VFSPathParams(path: path), as: [VFSEntry].self,
                                                 columns: ["name", "is_dir", "size", "mode", "mod_time", "path"])
            g.setSource(t, ms: ms)
            g.note = path
        } catch { g.setError(error) }
    }

    private func open(_ row: [String], _ g: GridModel, _ pg: GridModel) {
        guard let pi = g.display.index(of: "path"), let di = g.display.index(of: "is_dir") else { return }
        if row[di] == "true" {
            path = row[pi]
            Task { await load(g) }
        } else {
            Task {
                do {
                    let r = try await client.call("vfs.read", VFSPathParams(path: row[pi]), as: VFSReadResult.self)
                    preview = r
                    let ext = (r.path as NSString).pathExtension.lowercased()
                    previewAsTable = ["csv", "tsv", "json", "jsonl"].contains(ext)
                    if previewAsTable { pg.setSource(TextTable.parse(r.text).0) }
                } catch { g.setError(error) }
            }
        }
    }

    /// vol:a/b → vol:a → vol: → "" (the list of volumes).
    private func up(_ g: GridModel) {
        path = Self.parent(path)
        Task { await load(g) }
    }

    static func parent(_ path: String) -> String {
        var p = path.trimmingCharacters(in: .whitespaces)
        while p.hasSuffix("/") { p.removeLast() }
        if p.hasSuffix(":") || p.isEmpty { return "" }
        if let i = p.lastIndex(of: "/") { return String(p[..<i]) }
        if let c = p.firstIndex(of: ":") { return String(p[...c]) }
        return ""
    }
}

// MARK: Native UI targets (godeep.db ui_targets)

/// The ui_targets view: one row per field a native UI app is handed, one
/// column per GOOS_GOARCH it runs on (pkg/uitarget). This Mac's column is
/// what the app itself reads (ui.target). Double-click a row to edit it.
struct TargetsPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @State private var editing: SettingsItem?

    var body: some View {
        let g = app.grid("targets")
        TableBrowser(model: g, title: "ui_targets · this app reads \(UITargetResult.current)",
                     refresh: { await load(g) },
                     onActivate: { row in edit(row, g) })
            .task { await load(g) }
            .sheet(item: Binding(get: { editing.map { SettingsPage.EditBox(item: $0) } }, set: { editing = $0?.item })) { box in
                SettingEditor(item: box.item) { item in
                    Task {
                        do {
                            try await client.call("settings.set", SettingsMutateParams(namespace: item.namespace, key: item.key, value: item.value))
                            await load(g)
                            await app.refreshTarget()
                        } catch { g.setError(error) }
                    }
                }
            }
    }

    private func load(_ g: GridModel) async {
        // ui.target seeds the defaults, so the view is never empty.
        await app.refreshTarget()
        do {
            let t0 = Date()
            let r = try await client.call("sql.query",
                SQLQueryParams(dbPath: "", sql: "SELECT * FROM ui_targets ORDER BY field", limit: 1000),
                as: SQLQueryResult.self)
            g.setSource(DataTable(names: r.columns ?? [], rows: r.rows ?? []), ms: Int64(Date().timeIntervalSince(t0) * 1000))
            g.note = "\(r.row_count) fields · ns ui.target"
        } catch { g.setError(error) }
    }

    /// The row as the settings value it is stored as: {"<target>": "…"}.
    private func edit(_ row: [String], _ g: GridModel) {
        let names = g.display.columns.map(\.name)
        guard let fi = names.firstIndex(of: "field") else { return }
        var obj: [String: String] = [:]
        for (i, n) in names.enumerated() where n != "field" && n != "updated" && i < row.count {
            obj[n] = row[i]
        }
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys, .prettyPrinted]
        let json = (try? enc.encode(obj)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
        editing = SettingsItem(namespace: "ui.target", key: row[fi], value: json, updated: "")
    }
}
