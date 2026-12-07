import AppKit
import GoDeepKit
import SwiftUI

/// A grid with its whole kit: the filter field, Rows / Group / Pivot /
/// Stats, numeric styling, the columns menu, export, live refresh, a record
/// inspector and sqlswift's status bar. Every page's table is one of these.
struct TableBrowser<Extra: View>: View {
    @ObservedObject var model: GridModel
    var title: String
    var refresh: (() async -> Void)? = nil
    /// Seconds between automatic refreshes; 0 is off. Pages with live data
    /// (processes, goroutines) start it on.
    @State var autoRefresh: Double = 0
    var onActivate: (([String]) -> Void)? = nil
    var onDelete: (([[String]]) -> Void)? = nil
    var rowMenu: (([String]) -> [NSMenuItem])? = nil
    var extra: () -> Extra

    @State private var showFilterHelp = false
    @State private var refreshing = false

    init(model: GridModel, title: String, refresh: (() async -> Void)? = nil, autoRefresh: Double = 0,
         onActivate: (([String]) -> Void)? = nil, onDelete: (([[String]]) -> Void)? = nil,
         rowMenu: (([String]) -> [NSMenuItem])? = nil, @ViewBuilder extra: @escaping () -> Extra) {
        self.model = model
        self.title = title
        self.refresh = refresh
        _autoRefresh = State(initialValue: autoRefresh)
        self.onActivate = onActivate
        self.onDelete = onDelete
        self.rowMenu = rowMenu
        self.extra = extra
    }

    var body: some View {
        VStack(spacing: 0) {
            toolbar
            Divider()
            if let e = model.error {
                HStack(spacing: 6) {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Color.gdWarn)
                    Text(e).font(.system(size: 11, design: .monospaced)).lineLimit(3).textSelection(.enabled)
                    Spacer()
                    if refresh != nil { Button("Retry") { Task { await doRefresh() } }.controlSize(.small) }
                }
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(Color.gdWarn.opacity(0.12))
            }
            HSplitView {
                DataGridView(model: model, onActivate: onActivate, onDelete: onDelete, rowMenu: rowMenu)
                    .frame(minWidth: 300)
                if model.showInspector { inspector.frame(minWidth: 220, idealWidth: 300, maxWidth: 520) }
            }
            Divider()
            statusBar
        }
        .task(id: autoRefresh) {
            guard autoRefresh > 0, refresh != nil else { return }
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: UInt64(autoRefresh * 1_000_000_000))
                if Task.isCancelled { break }
                await doRefresh()
            }
        }
    }

    private func doRefresh() async {
        guard let refresh, !refreshing else { return }
        refreshing = true
        await refresh()
        refreshing = false
    }

    // MARK: Toolbar

    private var toolbar: some View {
        HStack(spacing: 8) {
            Text(title).font(.system(size: 13, weight: .semibold))
            Pill(text: model.display.rowCount == model.source.rowCount || model.mode != .rows
                 ? "\(model.display.rowCount)" : "\(model.display.rowCount) / \(model.source.rowCount)",
                 tint: .gdAccent)
            extra()
            HStack(spacing: 4) {
                Image(systemName: "line.3.horizontal.decrease").foregroundStyle(Color.gdDim)
                TextField("Filter: word  col:val  col>5  -word  col~re  a | b", text: $model.filterText)
                    .textFieldStyle(.plain)
                    .font(.system(size: 12, design: .monospaced))
                if !model.filterText.isEmpty {
                    Button { model.filterText = "" } label: { Image(systemName: "xmark.circle.fill") }
                        .buttonStyle(.plain).foregroundStyle(Color.gdDim)
                }
                Button { showFilterHelp.toggle() } label: { Image(systemName: "questionmark.circle") }
                    .buttonStyle(.plain).foregroundStyle(Color.gdDim)
                    .popover(isPresented: $showFilterHelp) { FilterHelp() }
            }
            .padding(.horizontal, 7).padding(.vertical, 4)
            .background(RoundedRectangle(cornerRadius: 6).fill(Color.gdPage))
            .overlay(RoundedRectangle(cornerRadius: 6).stroke(Color.gdRule))
            .frame(minWidth: 180, maxWidth: 420)

            modePicker
            shapeMenu
            columnsMenu
            Toggle(isOn: $model.showInspector) { Image(systemName: "sidebar.right") }
                .toggleStyle(.button).help("Inspect the selected row (⏎ on a row)")
            exportMenu
            if refresh != nil {
                Menu {
                    Picker("Auto-refresh", selection: $autoRefresh) {
                        Text("Off").tag(0.0)
                        Text("Every 0.5 s").tag(0.5)
                        Text("Every 1 s").tag(1.0)
                        Text("Every 2 s").tag(2.0)
                        Text("Every 5 s").tag(5.0)
                    }
                    .pickerStyle(.inline)
                } label: {
                    Image(systemName: autoRefresh > 0 ? "arrow.clockwise.circle.fill" : "arrow.clockwise")
                } primaryAction: {
                    Task { await doRefresh() }
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
                .help(autoRefresh > 0 ? "Live: refreshing every \(Cell.format(autoRefresh)) s (click to refresh now)" : "Refresh (⌘R); the arrow sets auto-refresh")
                .keyboardShortcut("r", modifiers: .command)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .background(Color.gdHead)
    }

    private var modePicker: some View {
        Picker("", selection: Binding(
            get: { () -> Int in
                switch model.mode { case .rows: 0; case .grouped: 1; case .pivot: 2; case .stats: 3 }
            },
            set: { (i: Int) in
                let cols = model.sourceColumns
                switch i {
                case 1:
                    let k = cols.first { !$0.kind.isNumeric }?.name ?? cols.first?.name
                    model.mode = k.map { .grouped([$0], .sum) } ?? .rows
                case 2:
                    let text = cols.filter { !$0.kind.isNumeric }.map(\.name)
                    if let r = text.first ?? cols.first?.name {
                        model.mode = .pivot(rows: r, columns: text.dropFirst().first ?? r, measure: nil, .count)
                    }
                case 3: model.mode = .stats
                default: model.mode = .rows
                }
            })) {
            Text("Rows").tag(0)
            Text("Group").tag(1)
            Text("Pivot").tag(2)
            Text("Stats").tag(3)
        }
        .pickerStyle(.segmented)
        .fixedSize()
        .help("Rows · Group (GROUP BY with count and aggregates) · Pivot (cross-tab) · Stats (one row per column)")
    }

    /// The knobs of the current mode: group keys, pivot axes, the aggregate.
    @ViewBuilder private var shapeMenu: some View {
        let cols = model.sourceColumns.map(\.name)
        let numeric = model.sourceColumns.filter(\.kind.isNumeric).map(\.name)
        switch model.mode {
        case .grouped(let keys, let agg):
            Menu("By \(keys.joined(separator: ", "))") {
                ForEach(cols, id: \.self) { c in
                    Toggle(c, isOn: Binding(get: { keys.contains(c) }, set: { _ in model.toggleGroup(c) }))
                }
                Divider()
                Picker("Aggregate", selection: Binding(get: { agg }, set: { model.setAggregate($0) })) {
                    ForEach([Aggregate.sum, .avg, .min, .max, .distinct]) { Text($0.rawValue).tag($0) }
                }
            }
            .fixedSize()
        case .pivot(let r, let c, let m, let agg):
            Menu("\(r) × \(c)\(m.map { " · \(agg.rawValue)(\($0))" } ?? "")") {
                Picker("Rows", selection: Binding(get: { r }, set: { model.mode = .pivot(rows: $0, columns: c, measure: m, agg) })) {
                    ForEach(cols, id: \.self) { Text($0).tag($0) }
                }
                Picker("Columns", selection: Binding(get: { c }, set: { model.mode = .pivot(rows: r, columns: $0, measure: m, agg) })) {
                    ForEach(cols, id: \.self) { Text($0).tag($0) }
                }
                Picker("Values", selection: Binding(get: { m ?? "" }, set: { model.mode = .pivot(rows: r, columns: c, measure: $0.isEmpty ? nil : $0, $0.isEmpty ? .count : (agg == .count ? .sum : agg)) })) {
                    Text("count of rows").tag("")
                    ForEach(numeric, id: \.self) { Text($0).tag($0) }
                }
                if m != nil {
                    Picker("Aggregate", selection: Binding(get: { agg }, set: { model.setAggregate($0) })) {
                        ForEach([Aggregate.sum, .avg, .min, .max, .count, .distinct]) { Text($0.rawValue).tag($0) }
                    }
                }
            }
            .fixedSize()
        default:
            EmptyView()
        }
    }

    private var columnsMenu: some View {
        Menu {
            Section("Show columns") {
                ForEach(model.shaped.columns.map(\.name), id: \.self) { c in
                    Toggle(c, isOn: Binding(get: { !model.hidden.contains(c) }, set: { on in
                        if on { model.hidden.remove(c) } else { model.hidden.insert(c) }
                    }))
                }
            }
            Button("Show All") { model.hidden = [] }
            Divider()
            Picker("Numbers", selection: $model.numericStyle) {
                ForEach(NumericStyle.allCases) { Text($0.label).tag($0) }
            }
            Toggle("Smart formatting (sizes, times, ms)", isOn: $model.smartFormat)
            Toggle("Wrap long text", isOn: $model.wrap)
            if !model.sortKeys.isEmpty {
                Divider()
                Button("Clear Sort") { model.sortKeys = [] }
            }
        } label: {
            Image(systemName: "tablecells")
        }
        .menuStyle(.borderlessButton)
        .fixedSize()
        .help("Columns, data bars / heat map, formatting")
    }

    private var exportMenu: some View {
        Menu {
            Section("Copy table") {
                ForEach(TableFormat.allCases) { f in
                    Button("Copy as \(f.rawValue.uppercased())") { model.copyText(model.display.export(f)) }
                }
            }
            Section("Save table") {
                ForEach(TableFormat.allCases) { f in
                    Button("Save as \(f.rawValue.uppercased())…") { model.export(f, suggestedName: title.lowercased().replacingOccurrences(of: " ", with: "-")) }
                }
            }
        } label: {
            Image(systemName: "square.and.arrow.up")
        }
        .menuStyle(.borderlessButton)
        .fixedSize()
        .help("Copy or save what the grid shows (after filter, group, pivot)")
    }

    // MARK: Inspector

    private var inspector: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                SectionHeader(title: model.selection.count > 1 ? "\(model.selection.count) rows" : "Record")
                Spacer()
                Button { model.showInspector = false } label: { Image(systemName: "xmark") }.buttonStyle(.plain)
            }
            .padding(8)
            Divider()
            if let first = model.selection.first, first < model.display.rowCount {
                RecordView(table: model.selection.count > 1
                           ? DataTable(columns: model.display.columns, rows: model.selectedRows).columnStats()
                           : model.display.record(first))
            } else {
                Text("Select a row").foregroundStyle(Color.gdDim).padding()
                Spacer()
            }
        }
        .background(Color.gdPage)
    }

    // MARK: Status bar

    private var statusBar: some View {
        HStack(spacing: 10) {
            TimingBadge(ms: model.loadMs)
            Text("\(model.display.rowCount) rows × \(model.display.columns.count) cols")
            if model.mode != .rows { Text(model.modeLabel).foregroundStyle(Color.gdAccent) }
            if !model.filterText.isEmpty {
                Label("\(model.display.rowCount) of \(model.source.rowCount) match", systemImage: "line.3.horizontal.decrease.circle.fill")
                    .foregroundStyle(Color.gdAccent)
            }
            if !model.sortKeys.isEmpty {
                Text("sorted by " + model.sortKeys.map { "\($0.column) \($0.ascending ? "↑" : "↓")" }.joined(separator: ", "))
            }
            if !model.hidden.isEmpty { Text("\(model.hidden.count) hidden") }
            if let n = model.note { Text(n) }
            Spacer()
            if let s = model.selectionSummary { Text(s).textSelection(.enabled) }
            if let at = model.loadedAt {
                TimelineView(.periodic(from: .now, by: 1)) { ctx in
                    Text(ago(at, ctx.date))
                }
            }
        }
        .font(.system(size: 11).monospacedDigit())
        .foregroundStyle(Color.gdDim)
        .lineLimit(1)
        .padding(.horizontal, 10)
        .frame(height: Token.statusHeight)
        .background(Color.gdHead)
    }

    private func ago(_ d: Date, _ now: Date) -> String {
        let s = Int(now.timeIntervalSince(d))
        return s < 2 ? "just now" : (s < 120 ? "\(s) s ago" : "\(s / 60) min ago")
    }
}

extension TableBrowser where Extra == EmptyView {
    init(model: GridModel, title: String, refresh: (() async -> Void)? = nil, autoRefresh: Double = 0,
         onActivate: (([String]) -> Void)? = nil, onDelete: (([[String]]) -> Void)? = nil,
         rowMenu: (([String]) -> [NSMenuItem])? = nil) {
        self.init(model: model, title: title, refresh: refresh, autoRefresh: autoRefresh,
                  onActivate: onActivate, onDelete: onDelete, rowMenu: rowMenu, extra: { EmptyView() })
    }
}

/// A small read-only key/value table (the inspector, the overview).
struct RecordView: View {
    var table: DataTable
    var body: some View {
        ScrollView {
            Grid(alignment: .leading, horizontalSpacing: 10, verticalSpacing: 4) {
                ForEach(Array(table.rows.enumerated()), id: \.offset) { _, r in
                    GridRow {
                        Text(r[0]).font(.system(size: 11, weight: .semibold)).foregroundStyle(Color.gdDim)
                            .gridColumnAlignment(.trailing)
                        Text(r.dropFirst().joined(separator: " · "))
                            .font(.system(size: 12, design: .monospaced))
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    Divider().gridCellColumns(2)
                }
            }
            .padding(10)
        }
    }
}

struct FilterHelp: View {
    let rows: [(String, String)] = [
        ("word", "any cell contains word"),
        ("-word", "no cell contains word"),
        ("col:word", "col contains word (col may be a prefix)"),
        ("col=x  col!=x", "col is / isn't exactly x"),
        ("col>5  col<=5", "numeric (or text) comparison"),
        ("col~^re.*$", "regular expression"),
        ("col:", "col is empty or NULL (-col: is not)"),
        ("a b", "both a and b"),
        ("a | b", "either a or b"),
        ("'two words'", "quote to keep spaces"),
    ]
    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Filter syntax")
            Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 4) {
                ForEach(rows, id: \.0) { r in
                    GridRow {
                        Text(r.0).font(.system(size: 12, design: .monospaced))
                        Text(r.1).font(.system(size: 12)).foregroundStyle(Color.gdDim)
                    }
                }
            }
            Text("Right-click a cell to filter, exclude, group or pivot by it.")
                .font(.system(size: 11)).foregroundStyle(Color.gdDim)
        }
        .padding(12)
    }
}
