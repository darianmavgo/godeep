import AppKit
import GoDeepKit
import SwiftUI

/// The grid: an NSTableView (cell reuse, so a 100k-row table scrolls as
/// smoothly as a 10-row one, as in sqlswift) over a GridModel's `display`.
/// Click a header to sort (shift-click adds a key), drag headers to reorder
/// and edges to resize, ⌘C copies rows as TSV, and the right-click menu
/// filters, excludes, groups, pivots and hides from the cell under it.
struct DataGridView: NSViewRepresentable {
    @ObservedObject var model: GridModel
    var onActivate: (([String]) -> Void)? = nil
    var onDelete: (([[String]]) -> Void)? = nil
    var rowMenu: (([String]) -> [NSMenuItem])? = nil

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeNSView(context: Context) -> NSScrollView {
        let tv = GridTableView()
        tv.coordinator = context.coordinator
        tv.usesAlternatingRowBackgroundColors = true
        tv.gridStyleMask = [.solidVerticalGridLineMask, .solidHorizontalGridLineMask]
        tv.gridColor = Token.rule
        tv.rowHeight = Token.rowHeight
        tv.intercellSpacing = NSSize(width: 0, height: 0)
        tv.allowsMultipleSelection = true
        tv.allowsColumnReordering = true
        tv.allowsColumnResizing = true
        tv.columnAutoresizingStyle = .noColumnAutoresizing
        tv.style = .plain
        tv.headerView = NSTableHeaderView()
        tv.delegate = context.coordinator
        tv.dataSource = context.coordinator
        tv.target = context.coordinator
        tv.doubleAction = #selector(Coordinator.doubleClicked(_:))
        let menu = NSMenu()
        menu.delegate = context.coordinator
        tv.menu = menu

        let sv = NSScrollView()
        sv.documentView = tv
        sv.hasVerticalScroller = true
        sv.hasHorizontalScroller = true
        sv.autohidesScrollers = true
        sv.drawsBackground = true
        sv.backgroundColor = Token.page
        context.coordinator.table = tv
        context.coordinator.sync(force: true)
        return sv
    }

    func updateNSView(_ nsView: NSScrollView, context: Context) {
        context.coordinator.parent = self
        context.coordinator.sync(force: false)
    }

    @MainActor
    final class Coordinator: NSObject, NSTableViewDataSource, NSTableViewDelegate, NSMenuDelegate {
        var parent: DataGridView
        weak var table: GridTableView?
        private var revision = -1
        private var columnNames: [String] = []
        private var widths: [String: CGFloat] = [:]
        private var formats: [CellFormat.Kind] = []
        private var lastStyle: NumericStyle = .plain
        private var lastSmart = true
        private var settingSelection = false

        init(_ p: DataGridView) { parent = p }
        var model: GridModel { parent.model }
        var t: DataTable { model.display }

        func sync(force: Bool) {
            guard let tv = table else { return }
            let restyled = model.numericStyle != lastStyle || model.smartFormat != lastSmart
            if !force && model.revision == revision && !restyled {
                syncSelection()
                return
            }
            revision = model.revision
            lastStyle = model.numericStyle
            lastSmart = model.smartFormat
            let names = t.columns.map(\.name)
            if names != columnNames || force {
                rebuildColumns(tv, names)
            }
            formats = t.columns.map { model.smartFormat ? CellFormat.kind(forColumn: $0.name, columnKind: $0.kind) : .none }
            updateHeaders(tv)
            tv.reloadData()
            syncSelection()
        }

        private func syncSelection() {
            guard let tv = table, tv.selectedRowIndexes != model.selection else { return }
            settingSelection = true
            tv.selectRowIndexes(model.selection, byExtendingSelection: false)
            settingSelection = false
        }

        private func rebuildColumns(_ tv: NSTableView, _ names: [String]) {
            for c in tv.tableColumns { widths[c.identifier.rawValue] = c.width; tv.removeTableColumn(c) }
            columnNames = names
            let gutter = NSTableColumn(identifier: .init("#"))
            gutter.title = ""
            gutter.width = max(36, CGFloat(String(t.rowCount).count) * 7 + 14)
            gutter.minWidth = 28
            gutter.resizingMask = .userResizingMask
            tv.addTableColumn(gutter)
            for (i, n) in names.enumerated() {
                let c = NSTableColumn(identifier: .init(n))
                c.title = n
                c.minWidth = Token.colMinWidth
                c.maxWidth = 4000
                c.width = widths[n] ?? measure(i)
                c.headerToolTip = "\(n) · \(t.columns[i].kind.rawValue)\nClick to sort, ⇧-click to add a sort key"
                c.headerCell.alignment = t.columns[i].kind.isNumeric ? .right : .left
                tv.addTableColumn(c)
            }
        }

        /// A width from the header and the first rows' lengths.
        private func measure(_ col: Int) -> CGFloat {
            var chars = t.columns[col].name.count + 3
            for r in t.rows.prefix(300) { chars = max(chars, r[col].count) }
            return min(Token.colMaxWidth, max(Token.colMinWidth, CGFloat(chars) * 7.2 + Token.cellPadX * 2))
        }

        private func updateHeaders(_ tv: NSTableView) {
            let keys = model.sortKeys
            for c in tv.tableColumns where c.identifier.rawValue != "#" {
                let n = c.identifier.rawValue
                tv.setIndicatorImage(nil, in: c)
                if let i = keys.firstIndex(where: { $0.column == n }) {
                    let arrow = keys[i].ascending ? "▲" : "▼"
                    c.title = keys.count > 1 ? "\(n) \(arrow)\(i + 1)" : "\(n) \(arrow)"
                } else {
                    c.title = n
                }
            }
            tv.headerView?.needsDisplay = true
        }

        /// pid, gid, id, seq: numbers that name things, not amounts.
        static func isIdentifier(_ n: String) -> Bool {
            let l = n.lowercased()
            return ["pid", "ppid", "gid", "id", "seq", "numeric_pid", "rowid"].contains(l) || l.hasSuffix("_id") || l.hasSuffix("_pid")
        }

        // MARK: Data source / delegate

        func numberOfRows(in tableView: NSTableView) -> Int { t.rowCount }

        func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
            guard let tc = tableColumn, row < t.rowCount else { return nil }
            let id = tc.identifier
            let cell = (tableView.makeView(withIdentifier: id, owner: nil) as? GridCellView) ?? {
                let v = GridCellView()
                v.identifier = id
                return v
            }()
            if id.rawValue == "#" {
                cell.configure(text: String(row + 1), align: .right, dim: true, gutter: true)
                return cell
            }
            guard let ci = columnNames.firstIndex(of: id.rawValue) else { return cell }
            let raw = t.rows[row][ci]
            let col = t.columns[ci]
            let fmt = ci < formats.count ? formats[ci] : .none
            let pretty = CellFormat.pretty(raw, kind: fmt)
            var frac: CGFloat? = nil
            if model.numericStyle != .plain, col.kind.isNumeric, !Self.isIdentifier(col.name), let (lo, hi) = model.ranges[ci], let v = Cell.number(raw) {
                let base = min(0, lo)
                frac = hi > base ? CGFloat((v - base) / (hi - base)) : 0
            }
            let tone = CellFormat.tone(raw, kind: fmt)
            cell.configure(text: pretty ?? raw, align: col.kind.isNumeric ? .right : .left,
                           dim: raw == "NULL", gutter: false,
                           tone: tone == .positive ? Token.ok : (tone == .negative ? Token.error : nil),
                           fraction: frac, style: model.numericStyle, wrap: model.wrap,
                           tooltip: pretty != nil || raw.count > 24 ? raw : nil)
            return cell
        }

        func tableView(_ tableView: NSTableView, rowViewForRow row: Int) -> NSTableRowView? { GridRowView() }

        func tableViewSelectionDidChange(_ notification: Notification) {
            guard !settingSelection, let tv = table else { return }
            if model.selection != tv.selectedRowIndexes { model.selection = tv.selectedRowIndexes }
        }

        func tableView(_ tableView: NSTableView, didClick tableColumn: NSTableColumn) {
            let n = tableColumn.identifier.rawValue
            guard n != "#" else { return }
            model.sort(by: n, adding: NSEvent.modifierFlags.contains(.shift))
        }

        func tableViewColumnDidResize(_ notification: Notification) {
            if let c = notification.userInfo?["NSTableColumn"] as? NSTableColumn { widths[c.identifier.rawValue] = c.width }
        }

        @objc func doubleClicked(_ sender: NSTableView) {
            let r = sender.clickedRow
            guard r >= 0, r < t.rowCount else { return }
            activate(row: r)
        }

        func activate(row: Int) {
            if let f = parent.onActivate {
                f(t.rows[row])
            } else {
                model.selection = IndexSet(integer: row)
                model.showInspector = true
            }
        }

        func deleteSelected() {
            let rows = model.selectedRows
            if !rows.isEmpty { parent.onDelete?(rows) }
        }

        func copySelection() {
            let rows = model.selectedRows
            if !rows.isEmpty { model.copy(rows) }
        }

        func noteClick(column: Int) {
            guard let tv = table, column >= 0, column < tv.tableColumns.count else { return }
            let n = tv.tableColumns[column].identifier.rawValue
            model.clickedColumn = n == "#" ? nil : n
        }

        // MARK: Context menu

        func menuNeedsUpdate(_ menu: NSMenu) {
            menu.removeAllItems()
            guard let tv = table else { return }
            let r = tv.clickedRow, c = tv.clickedColumn
            let colName: String? = c >= 0 && c < tv.tableColumns.count ? tv.tableColumns[c].identifier.rawValue : nil
            let col = colName.flatMap { $0 == "#" ? nil : $0 }
            if r >= 0, r < t.rowCount, !tv.selectedRowIndexes.contains(r) {
                tv.selectRowIndexes(IndexSet(integer: r), byExtendingSelection: false)
            }
            let value: String? = (r >= 0 && r < t.rowCount) ? col.flatMap { t.index(of: $0) }.map { t.rows[r][$0] } : nil

            func add(_ title: String, _ key: String = "", _ fn: @escaping () -> Void) {
                let it = NSMenuItem(title: title, action: #selector(MenuAction.fire), keyEquivalent: key)
                let a = MenuAction(fn)
                it.target = a
                it.representedObject = a
                menu.addItem(it)
            }
            if let col, let value {
                let short = value.count > 30 ? String(value.prefix(30)) + "…" : value
                add("Filter to \(col) = \(short)") { [model] in model.filterTo(column: col, value: value) }
                add("Exclude \(col) = \(short)") { [model] in model.exclude(column: col, value: value) }
                add("Copy Cell") { [model] in model.copyText(value) }
                menu.addItem(.separator())
            }
            if !model.selection.isEmpty {
                add("Copy \(model.selection.count) Row\(model.selection.count == 1 ? "" : "s") (TSV)") { [model] in model.copy(model.selectedRows) }
                add("Copy as Markdown") { [model] in
                    model.copyText(DataTable(columns: model.display.columns, rows: model.selectedRows).export(.markdown))
                }
                add("Copy as JSON") { [model] in
                    model.copyText(DataTable(columns: model.display.columns, rows: model.selectedRows).export(.json))
                }
                add("Inspect Row") { [model] in model.showInspector = true }
            }
            if let col {
                menu.addItem(.separator())
                add("Copy Column “\(col)”") { [model] in model.copyText(model.display.column(col).joined(separator: "\n")) }
                if model.source.index(of: col) != nil {
                    let grouped = model.isGroupedBy.contains(col)
                    add(grouped ? "Ungroup “\(col)”" : "Group by “\(col)”") { [model] in model.toggleGroup(col) }
                    let others = model.source.columns.map(\.name).filter { $0 != col }
                    let sub = NSMenu()
                    for o in others {
                        let it = NSMenuItem(title: o, action: #selector(MenuAction.fire), keyEquivalent: "")
                        let a = MenuAction { [model] in model.mode = .pivot(rows: col, columns: o, measure: nil, .count) }
                        it.target = a
                        it.representedObject = a
                        sub.addItem(it)
                    }
                    let pv = NSMenuItem(title: "Pivot “\(col)” by", action: nil, keyEquivalent: "")
                    pv.submenu = sub
                    menu.addItem(pv)
                }
                add("Hide Column “\(col)”") { [model] in model.hidden.insert(col) }
            }
            if let r = (r >= 0 && r < t.rowCount) ? r : nil, let extra = parent.rowMenu?(t.rows[r]), !extra.isEmpty {
                menu.addItem(.separator())
                extra.forEach(menu.addItem)
            }
        }
    }
}

/// An NSMenuItem action that runs a closure (retained by representedObject).
final class MenuAction: NSObject {
    let fn: () -> Void
    init(_ fn: @escaping () -> Void) { self.fn = fn }
    @objc func fire() { fn() }
}

final class GridTableView: NSTableView {
    weak var coordinator: DataGridView.Coordinator?

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        coordinator?.noteClick(column: column(at: p))
        super.mouseDown(with: event)
    }

    override func keyDown(with event: NSEvent) {
        switch event.keyCode {
        case 51, 117:  // delete, forward delete
            coordinator?.deleteSelected()
        case 36, 76:   // return, enter
            if selectedRow >= 0 { coordinator?.activate(row: selectedRow) }
        default:
            super.keyDown(with: event)
        }
    }

    @objc func copy(_ sender: Any?) { coordinator?.copySelection() }

    override func validateUserInterfaceItem(_ item: NSValidatedUserInterfaceItem) -> Bool {
        if item.action == #selector(copy(_:)) { return selectedRow >= 0 }
        return super.validateUserInterfaceItem(item)
    }
}

final class GridRowView: NSTableRowView {
    override func drawSelection(in dirtyRect: NSRect) {
        guard selectionHighlightStyle != .none else { return }
        (isEmphasized ? Token.accent.withAlphaComponent(0.28) : Token.accent.withAlphaComponent(0.14)).setFill()
        bounds.fill()
    }
    override var interiorBackgroundStyle: NSView.BackgroundStyle { .normal }
}

/// One cell, drawn directly: text, and for numeric columns a data bar or a
/// heat tint behind it.
final class GridCellView: NSView {
    private var text = ""
    private var align: NSTextAlignment = .left
    private var dim = false
    private var gutter = false
    private var tone: NSColor?
    private var fraction: CGFloat?
    private var style: NumericStyle = .plain
    private var wrap = false

    override var isFlipped: Bool { true }

    func configure(text: String, align: NSTextAlignment, dim: Bool, gutter: Bool, tone: NSColor? = nil,
                   fraction: CGFloat? = nil, style: NumericStyle = .plain, wrap: Bool = false, tooltip: String? = nil) {
        self.text = text
        self.align = align
        self.dim = dim
        self.gutter = gutter
        self.tone = tone
        self.fraction = fraction
        self.style = style
        self.wrap = wrap
        self.toolTip = tooltip
        needsDisplay = true
    }

    private static let font = NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .regular)
    private static let gutterFont = NSFont.monospacedDigitSystemFont(ofSize: 10, weight: .regular)

    override func draw(_ dirtyRect: NSRect) {
        if gutter {
            Token.head.setFill()
            bounds.fill()
        }
        if let f = fraction {
            let f = max(0, min(1, f))
            switch style {
            case .bars:
                let w = (bounds.width - 4) * f
                let r = NSRect(x: 2, y: 3, width: w, height: bounds.height - 6)
                Token.accent.withAlphaComponent(0.22).setFill()
                NSBezierPath(roundedRect: r, xRadius: 2, yRadius: 2).fill()
            case .heat:
                Token.warn.withAlphaComponent(0.06 + 0.5 * f).setFill()
                bounds.fill()
            case .plain:
                break
            }
        }
        let p = NSMutableParagraphStyle()
        p.alignment = align
        p.lineBreakMode = wrap ? .byWordWrapping : .byTruncatingTail
        let color: NSColor = tone ?? (dim || gutter ? Token.dim : Token.ink)
        let attrs: [NSAttributedString.Key: Any] = [.font: gutter ? Self.gutterFont : Self.font, .foregroundColor: color, .paragraphStyle: p]
        let s = text.count > 2000 ? String(text.prefix(2000)) : text
        let inset = bounds.insetBy(dx: gutter ? 5 : Token.cellPadX, dy: 0)
        let h = (s as NSString).size(withAttributes: attrs).height
        let r = NSRect(x: inset.minX, y: (bounds.height - h) / 2, width: inset.width, height: h)
        (wrap ? s : s.replacingOccurrences(of: "\n", with: " ⏎ ")).draw(with: r, options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine], attributes: attrs)
    }
}
