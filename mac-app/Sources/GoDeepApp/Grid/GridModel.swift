import AppKit
import GoDeepKit
import SwiftUI

/// How a grid shows its table. Every mode is itself a table, so it can be
/// filtered, sorted, exported and drilled into like the rows are.
enum GridMode: Hashable {
    case rows
    case grouped([String], Aggregate)
    case pivot(rows: String, columns: String, measure: String?, Aggregate)
    case stats
}

enum NumericStyle: String, CaseIterable, Identifiable {
    case plain, bars, heat
    var id: String { rawValue }
    var label: String { ["plain": "Plain", "bars": "Data bars", "heat": "Heat map"][rawValue]! }
}

/// The state of one grid: its source table and everything the user did to
/// it. `display` is recomputed when any of it changes:
/// source → filter → group/pivot/stats → sort → hidden columns.
@MainActor
final class GridModel: ObservableObject {
    @Published private(set) var source: DataTable = .empty
    @Published var filterText = "" { didSet { if filterText != oldValue { recompute() } } }
    @Published var sortKeys: [SortKey] = [] { didSet { if sortKeys != oldValue { recompute() } } }
    @Published var mode: GridMode = .rows { didSet { if mode != oldValue { sortKeys = []; recompute() } } }
    @Published var hidden: Set<String> = [] { didSet { if hidden != oldValue { recompute() } } }
    @Published var numericStyle: NumericStyle = .plain
    @Published var smartFormat = true
    @Published var showInspector = false
    @Published var wrap = false

    @Published private(set) var display: DataTable = .empty
    /// The table before hidden columns are dropped (for the Columns menu).
    @Published private(set) var shaped: DataTable = .empty
    @Published var selection = IndexSet()
    @Published var clickedColumn: String?
    @Published var loadMs: Int64?
    @Published var loadedAt: Date?
    @Published var error: String?
    @Published var note: String?

    /// Per-column min/max of numeric columns in `display` (for bars and heat).
    private(set) var ranges: [Int: (Double, Double)] = [:]
    /// Bumped whenever `display` changes, so the NSTableView reloads once.
    @Published private(set) var revision = 0

    let id: String
    init(id: String) { self.id = id }

    /// New data from the page. Keeps the filter, sort, mode and the
    /// selection (by the first column's value), so a live table can refresh
    /// under the user without losing their place.
    func setSource(_ t: DataTable, ms: Int64? = nil) {
        let keyCol = display.columns.first?.name
        let selectedKeys: Set<String> = keyCol.map { k in
            Set(selection.compactMap { display.rows.indices.contains($0) ? display.rows[$0][display.index(of: k)!] : nil })
        } ?? []
        source = t
        if let p = pendingSelect, !t.columns.isEmpty { pendingSelect = nil; select(p) }
        loadMs = ms
        loadedAt = Date()
        error = nil
        recompute()
        if !selectedKeys.isEmpty, let k = keyCol, let ki = display.index(of: k) {
            selection = IndexSet(display.rows.indices.filter { selectedKeys.contains(display.rows[$0][ki]) })
        }
    }

    func setError(_ e: Error) { error = e.localizedDescription }

    /// Columns the Banquet Bar asked for before the data arrived.
    private var pendingSelect: [String]??

    /// A Banquet Bar address's columns, sort and filter.
    func apply(_ i: GoDeepAddress.GridIntent) {
        if mode != .rows { mode = .rows }
        sortKeys = i.sort.map { [$0] } ?? []
        filterText = i.filter
        if source.columns.isEmpty { pendingSelect = .some(i.select) } else { select(i.select) }
    }

    /// Shows only these columns (nil: all of them).
    private func select(_ cols: [String]?) {
        guard let cols else { hidden = []; return }
        let want = Set(cols.map { $0.lowercased() })
        hidden = Set(source.columns.map(\.name).filter { !want.contains($0.lowercased()) })
    }

    func recompute() {
        var t = source.filtered(TableFilter(filterText))
        switch mode {
        case .rows: break
        case .grouped(let keys, let agg): t = t.grouped(by: keys, aggregate: agg)
        case .pivot(let r, let c, let m, let agg): t = t.pivot(rows: r, columns: c, measure: m, aggregate: agg)
        case .stats: t = t.columnStats()
        }
        if !sortKeys.isEmpty { t = t.sorted(by: sortKeys) }
        shaped = t
        let keep = t.columns.map(\.name).filter { !hidden.contains($0) }
        if keep.count != t.columns.count { t = t.selecting(keep) }
        display = t
        ranges = [:]
        for (i, c) in t.columns.enumerated() where c.kind.isNumeric {
            let nums = t.rows.compactMap { Cell.number($0[i]) }
            if let lo = nums.min(), let hi = nums.max() { ranges[i] = (lo, hi) }
        }
        selection = IndexSet(selection.filter { $0 < t.rowCount })
        revision &+= 1
    }

    // MARK: Actions the grid and toolbar share

    /// Click: sort by column, toggling direction. Shift-click adds a key.
    func sort(by column: String, adding: Bool) {
        var keys = adding ? sortKeys : sortKeys.filter { $0.column == column }
        if let i = keys.firstIndex(where: { $0.column == column }) {
            if keys[i].ascending { keys[i].ascending = false } else { keys.remove(at: i) }
        } else {
            keys.append(SortKey(column, ascending: !(display.columns.first { $0.name == column }?.kind.isNumeric ?? false)))
        }
        sortKeys = keys
    }

    func addFilter(_ term: String) {
        filterText = filterText.isEmpty ? term : filterText + " " + term
    }

    static func quote(_ v: String) -> String {
        v.contains(" ") || v.isEmpty ? "'\(v)'" : v
    }

    func filterTo(column: String, value: String) { addFilter("\(column)=\(Self.quote(value))") }
    func exclude(column: String, value: String) { addFilter("-\(column)=\(Self.quote(value))") }

    var selectedRows: [[String]] { selection.compactMap { display.rows.indices.contains($0) ? display.rows[$0] : nil } }

    var selectionSummary: String? {
        guard !selection.isEmpty else { return nil }
        let col = clickedColumn.flatMap { display.index(of: $0) }
        if let col, selection.count > 1 || display.columns[col].kind.isNumeric {
            return "\(display.columns[col].name): " + DataTable.summarize(selectedRows.map { $0[col] })
        }
        return "\(selection.count) selected"
    }

    func copy(_ rows: [[String]], header: Bool = true) {
        let t = DataTable(columns: display.columns, rows: rows)
        var s = t.export(.tsv)
        if !header { s = s.split(separator: "\n", maxSplits: 1).dropFirst().joined() }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(s, forType: .string)
    }

    func copyText(_ s: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(s, forType: .string)
    }

    var modeLabel: String {
        switch mode {
        case .rows: return "rows"
        case .grouped(let k, _): return "grouped by \(k.joined(separator: ", "))"
        case .pivot(let r, let c, _, _): return "pivot \(r) × \(c)"
        case .stats: return "column stats"
        }
    }

    var isGroupedBy: [String] {
        if case .grouped(let k, _) = mode { return k }
        return []
    }

    func toggleGroup(_ column: String) {
        var keys = isGroupedBy
        if let i = keys.firstIndex(of: column) { keys.remove(at: i) } else { keys.append(column) }
        mode = keys.isEmpty ? .rows : .grouped(keys, currentAggregate)
    }

    var currentAggregate: Aggregate {
        switch mode {
        case .grouped(_, let a), .pivot(_, _, _, let a): return a
        default: return .sum
        }
    }

    func setAggregate(_ a: Aggregate) {
        switch mode {
        case .grouped(let k, _): mode = .grouped(k, a)
        case .pivot(let r, let c, let m, _): mode = .pivot(rows: r, columns: c, measure: m, a)
        default: break
        }
    }

    /// Columns of the source (the pickers offer these, whatever the mode).
    var sourceColumns: [DataColumn] { source.columns }

    func export(_ f: TableFormat, suggestedName: String) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "\(suggestedName).\(f.fileExtension)"
        panel.canCreateDirectories = true
        let text = display.export(f)
        if panel.runModal() == .OK, let url = panel.url {
            do { try text.write(to: url, atomically: true, encoding: .utf8) } catch { self.error = error.localizedDescription }
        }
    }
}
