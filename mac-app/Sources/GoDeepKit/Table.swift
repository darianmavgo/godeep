import Foundation

/// What a column holds, inferred from its values (and, for bytes and times,
/// its name, as sqlswift's CellFormat does).
public enum ColumnKind: String, Sendable, CaseIterable {
    case text, integer, number, bool

    public var isNumeric: Bool { self == .integer || self == .number }
}

public struct DataColumn: Sendable, Equatable, Hashable {
    public var name: String
    public var kind: ColumnKind
    public init(_ name: String, _ kind: ColumnKind = .text) { self.name = name; self.kind = kind }
}

/// Every table in the app is one of these: the IPC DTOs, SQL results, a
/// command's output and every derived view (filtered, grouped, pivoted,
/// stats, a transposed record). Cells are strings, as godeep sends them;
/// numeric columns are compared and aggregated as numbers.
public struct DataTable: Sendable, Equatable {
    public var columns: [DataColumn]
    public var rows: [[String]]

    public init(columns: [DataColumn], rows: [[String]]) {
        self.columns = columns
        self.rows = rows.map { r in
            r.count == columns.count ? r : Array((r + Array(repeating: "", count: max(0, columns.count - r.count))).prefix(columns.count))
        }
    }

    /// Columns named, kinds inferred from the values.
    public init(names: [String], rows: [[String]]) {
        let t = DataTable(columns: names.map { DataColumn($0) }, rows: rows)
        self = t.inferringKinds()
    }

    public static let empty = DataTable(columns: [], rows: [])

    public var rowCount: Int { rows.count }
    public var isEmpty: Bool { rows.isEmpty }

    public func index(of column: String) -> Int? { columns.firstIndex { $0.name == column } }

    public func column(_ name: String) -> [String] {
        guard let i = index(of: name) else { return [] }
        return rows.map { $0[i] }
    }

    /// Re-infers every column's kind from up to `sample` non-empty values.
    public func inferringKinds(sample: Int = 400) -> DataTable {
        var out = self
        for (i, c) in columns.enumerated() {
            var seen = 0, ints = 0, nums = 0, bools = 0
            for r in rows {
                let v = r[i]
                if Cell.isNull(v) { continue }
                seen += 1
                if Int64(v) != nil { ints += 1 } else if Cell.number(v) != nil { nums += 1 }
                if v == "true" || v == "false" { bools += 1 }
                if seen >= sample { break }
            }
            var k = ColumnKind.text
            if seen > 0 {
                if bools == seen { k = .bool }
                else if ints == seen { k = .integer }
                else if ints + nums == seen { k = .number }
            }
            out.columns[i] = DataColumn(c.name, k)
        }
        return out
    }

    // MARK: Building from values

    /// A table from Encodable rows (the IPC DTOs): one column per JSON key,
    /// in the order `columns` gives (or the first object's key order).
    public static func from<T: Encodable>(_ items: [T], columns order: [String]? = nil) -> DataTable {
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys]
        let objs: [[String: Any]] = items.compactMap {
            guard let d = try? enc.encode($0) else { return nil }
            return (try? JSONSerialization.jsonObject(with: d)) as? [String: Any]
        }
        return fromObjects(objs, columns: order)
    }

    public static func fromObjects(_ objs: [[String: Any]], columns order: [String]? = nil) -> DataTable {
        var names = order ?? []
        var seen = Set(names)
        if order == nil {
            for o in objs {
                for k in o.keys.sorted() where !seen.contains(k) {
                    names.append(k)
                    seen.insert(k)
                }
            }
        }
        let rows = objs.map { o in names.map { Cell.string(o[$0]) } }
        return DataTable(names: names, rows: rows)
    }

    // MARK: Query

    public func filtered(_ f: TableFilter) -> DataTable {
        if f.isEmpty { return self }
        let m = f.matcher(for: self)
        return DataTable(columns: columns, rows: rows.filter(m))
    }

    public func sorted(by keys: [SortKey]) -> DataTable {
        let idx: [(Int, Bool, Bool)] = keys.compactMap { k in
            guard let i = index(of: k.column) else { return nil }
            return (i, k.ascending, columns[i].kind.isNumeric)
        }
        if idx.isEmpty { return self }
        // Decorate once: parsing a number per comparison is the slow part.
        let dec: [([Double?], [String])] = rows.map { r in
            (idx.map { $0.2 ? Cell.number(r[$0.0]) : nil }, r)
        }
        let out = dec.enumerated().sorted { a, b in
            for (j, (i, asc, numeric)) in idx.enumerated() {
                let c: Int
                if numeric {
                    c = Cell.compare(a.element.0[j], b.element.0[j])
                } else {
                    c = Cell.compareText(a.element.1[i], b.element.1[i])
                }
                if c != 0 { return asc ? c < 0 : c > 0 }
            }
            return a.offset < b.offset  // stable
        }
        return DataTable(columns: columns, rows: out.map { $0.element.1 })
    }

    public func selecting(_ names: [String]) -> DataTable {
        let idx = names.compactMap { index(of: $0) }
        return DataTable(columns: idx.map { columns[$0] }, rows: rows.map { r in idx.map { r[$0] } })
    }

    /// One row as a two-column (field, value) table.
    public func record(_ row: Int) -> DataTable {
        guard rows.indices.contains(row) else { return .empty }
        return DataTable(columns: [DataColumn("field"), DataColumn("value")],
                         rows: zip(columns, rows[row]).map { [$0.name, $1] })
    }

    /// Swaps rows and columns: the first column's values become the header.
    public func transposed() -> DataTable {
        guard let first = columns.first else { return self }
        let header = [first.name] + rows.map { $0[0] }
        let body = columns.indices.dropFirst().map { c in [columns[c].name] + rows.map { $0[c] } }
        return DataTable(names: header, rows: body)
    }
}

public struct SortKey: Sendable, Equatable, Hashable {
    public var column: String
    public var ascending: Bool
    public init(_ column: String, ascending: Bool = true) { self.column = column; self.ascending = ascending }
}

/// Cell helpers shared by the engine and the grid.
public enum Cell {
    public static func isNull(_ s: String) -> Bool { s.isEmpty || s == "NULL" }

    /// A number, if s is one (accepts 1,234.5 and a trailing %).
    public static func number(_ s: String) -> Double? {
        if let d = Double(s) { return d.isFinite ? d : nil }
        var t = s.trimmingCharacters(in: .whitespaces)
        if t.hasSuffix("%") { t.removeLast() }
        if t.contains(",") { t = t.replacingOccurrences(of: ",", with: "") }
        guard !t.isEmpty, let d = Double(t), d.isFinite else { return nil }
        return d
    }

    /// nil sorts first.
    public static func compare(_ a: Double?, _ b: Double?) -> Int {
        switch (a, b) {
        case (nil, nil): return 0
        case (nil, _): return -1
        case (_, nil): return 1
        case let (x?, y?): return x < y ? -1 : (x > y ? 1 : 0)
        }
    }

    /// Natural order: "proc2" before "proc10", case-insensitive.
    public static func compareText(_ a: String, _ b: String) -> Int {
        switch a.localizedStandardCompare(b) {
        case .orderedAscending: return -1
        case .orderedDescending: return 1
        case .orderedSame: return 0
        }
    }

    public static func string(_ v: Any?) -> String {
        switch v {
        case nil, is NSNull: return "NULL"
        case let s as String: return s
        case let n as NSNumber:
            if CFGetTypeID(n) == CFBooleanGetTypeID() { return n.boolValue ? "true" : "false" }
            return n.stringValue
        case let v?:
            if JSONSerialization.isValidJSONObject(v),
               let d = try? JSONSerialization.data(withJSONObject: v, options: [.sortedKeys]) {
                return String(decoding: d, as: UTF8.self)
            }
            return "\(v)"
        }
    }

    /// A number as the grid and aggregates print it: integers without ".0".
    public static func format(_ d: Double) -> String {
        if d == d.rounded(), abs(d) < 1e15 { return String(Int64(d)) }
        let s = String(format: "%.4f", d)
        var t = s
        while t.hasSuffix("0") { t.removeLast() }
        if t.hasSuffix(".") { t.removeLast() }
        return t
    }
}
