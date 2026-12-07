import Foundation

public enum Aggregate: String, Sendable, CaseIterable, Identifiable {
    case count, sum, avg, min, max, distinct

    public var id: String { rawValue }

    /// Folds the values of one group.
    public func apply(_ values: [String]) -> String {
        switch self {
        case .count: return String(values.count)
        case .distinct: return String(Set(values).count)
        default:
            let nums = values.compactMap(Cell.number)
            guard !nums.isEmpty else { return "" }
            switch self {
            case .sum: return Cell.format(nums.reduce(0, +))
            case .avg: return Cell.format(nums.reduce(0, +) / Double(nums.count))
            case .min: return Cell.format(nums.min()!)
            case .max: return Cell.format(nums.max()!)
            default: return ""
            }
        }
    }
}

extension DataTable {
    /// GROUP BY keys: one row per distinct key tuple, with `count` and agg of
    /// every numeric column that isn't a key. Biggest groups first.
    public func grouped(by keys: [String], aggregate agg: Aggregate = .sum) -> DataTable {
        let ki = keys.compactMap { index(of: $0) }
        guard !ki.isEmpty else { return self }
        let measures = columns.indices.filter { !ki.contains($0) && columns[$0].kind.isNumeric }
        var order: [[String]] = []
        var groups: [[String]: [[String]]] = [:]
        for r in rows {
            let k = ki.map { r[$0] }
            if groups[k] == nil { order.append(k) }
            groups[k, default: []].append(r)
        }
        let useAgg = agg == .count ? Aggregate.sum : agg
        var out: [[String]] = order.map { k in
            let g = groups[k]!
            return k + [String(g.count)] + measures.map { m in useAgg.apply(g.map { $0[m] }) }
        }
        out.sort { Int($0[ki.count])! > Int($1[ki.count])! }
        let names = ki.map { columns[$0].name } + ["count"] + measures.map { "\(useAgg.rawValue)(\(columns[$0].name))" }
        return DataTable(names: names, rows: out)
    }

    /// A pivot (cross-tab): one row per distinct `rowKey`, one column per
    /// distinct `columnKey` (the most frequent `maxColumns` of them, the rest
    /// folded into "(other)"), cells agg(measure), or the count without a
    /// measure. A `total` column and a `(total)` row close it.
    public func pivot(rows rowKey: String, columns colKey: String, measure: String? = nil,
                      aggregate agg: Aggregate = .count, maxColumns: Int = 40) -> DataTable {
        guard let ri = index(of: rowKey), let ci = index(of: colKey) else { return .empty }
        let mi = measure.flatMap { index(of: $0) }
        let fold = mi == nil ? Aggregate.count : agg

        var colFreq: [String: Int] = [:]
        for r in rows { colFreq[r[ci], default: 0] += 1 }
        var colVals = colFreq.sorted { $0.value != $1.value ? $0.value > $1.value : Cell.compareText($0.key, $1.key) < 0 }.map(\.key)
        let overflow = colVals.count > maxColumns
        if overflow { colVals = Array(colVals.prefix(maxColumns)) }
        colVals.sort { Cell.compareText($0, $1) < 0 }
        let colSet = Set(colVals)
        let other = "(other)"

        var rowOrder: [String] = []
        var cells: [String: [String: [String]]] = [:]
        var rowAll: [String: [String]] = [:]
        var colAll: [String: [String]] = [:]
        var all: [String] = []
        for r in rows {
            let rk = r[ri]
            let ck = colSet.contains(r[ci]) ? r[ci] : other
            let v = mi.map { r[$0] } ?? "1"
            if cells[rk] == nil { rowOrder.append(rk) }
            cells[rk, default: [:]][ck, default: []].append(v)
            rowAll[rk, default: []].append(v)
            colAll[ck, default: []].append(v)
            all.append(v)
        }
        let header = colVals + (overflow ? [other] : [])
        rowOrder.sort { Cell.compareText($0, $1) < 0 }
        var out: [[String]] = rowOrder.map { rk in
            [rk] + header.map { ck in cells[rk]?[ck].map(fold.apply) ?? "" } + [fold.apply(rowAll[rk]!)]
        }
        out.append(["(total)"] + header.map { colAll[$0].map(fold.apply) ?? "" } + [fold.apply(all)])
        let label = mi == nil ? "count" : "\(fold.rawValue)(\(columns[mi!].name))"
        return DataTable(names: ["\(rowKey) \\ \(colKey)"] + header + ["total \(label)"], rows: out)
    }

    /// One row per column: its kind and what its values look like.
    public func columnStats(top: Int = 3) -> DataTable {
        let rowsOut: [[String]] = columns.indices.map { i in
            let vals = rows.map { $0[i] }
            let nonNull = vals.filter { !Cell.isNull($0) }
            var freq: [String: Int] = [:]
            for v in nonNull { freq[v, default: 0] += 1 }
            let topVals = freq.sorted { $0.value != $1.value ? $0.value > $1.value : $0.key < $1.key }
                .prefix(top).map { "\($0.key) (\($0.value))" }.joined(separator: ", ")
            let nums = nonNull.compactMap(Cell.number)
            let numeric = columns[i].kind.isNumeric && !nums.isEmpty
            let minV: String, maxV: String
            if numeric {
                minV = Cell.format(nums.min()!); maxV = Cell.format(nums.max()!)
            } else {
                let s = nonNull.sorted { Cell.compareText($0, $1) < 0 }
                minV = s.first ?? ""; maxV = s.last ?? ""
            }
            let lens = nonNull.map(\.count)
            return [
                columns[i].name, columns[i].kind.rawValue, String(vals.count), String(vals.count - nonNull.count),
                String(freq.count), minV, maxV,
                numeric ? Cell.format(nums.reduce(0, +)) : "",
                numeric ? Cell.format(nums.reduce(0, +) / Double(nums.count)) : "",
                lens.isEmpty ? "" : String(lens.max()!),
                topVals,
            ]
        }
        return DataTable(names: ["column", "kind", "rows", "nulls", "distinct", "min", "max", "sum", "avg", "max_len", "top values"],
                         rows: rowsOut)
    }

    /// A small summary of some cells, as a spreadsheet's status bar shows it.
    public static func summarize(_ cells: [String]) -> String {
        let nums = cells.compactMap(Cell.number)
        var parts = ["\(cells.count) cells"]
        if nums.count > 0 {
            let sum = nums.reduce(0, +)
            parts += ["sum \(Cell.format(sum))", "avg \(Cell.format(sum / Double(nums.count)))",
                      "min \(Cell.format(nums.min()!))", "max \(Cell.format(nums.max()!))"]
        } else {
            parts.append("\(Set(cells).count) distinct")
        }
        return parts.joined(separator: " · ")
    }
}

// MARK: Export

public enum TableFormat: String, CaseIterable, Sendable, Identifiable {
    case csv, tsv, markdown, json

    public var id: String { rawValue }
    public var fileExtension: String { self == .markdown ? "md" : rawValue }
}

extension DataTable {
    public func export(_ f: TableFormat) -> String {
        switch f {
        case .csv: return delimited(",")
        case .tsv: return delimited("\t")
        case .markdown:
            let esc: (String) -> String = { $0.replacingOccurrences(of: "|", with: "\\|").replacingOccurrences(of: "\n", with: " ") }
            var s = "| " + columns.map { esc($0.name) }.joined(separator: " | ") + " |\n"
            s += "|" + columns.map { $0.kind.isNumeric ? "---:|" : "---|" }.joined() + "\n"
            for r in rows { s += "| " + r.map(esc).joined(separator: " | ") + " |\n" }
            return s
        case .json:
            let objs: [[String: Any]] = rows.map { r in
                var o: [String: Any] = [:]
                for (c, v) in zip(columns, r) {
                    if v == "NULL" { o[c.name] = NSNull() }
                    else if c.kind == .integer, let n = Int64(v) { o[c.name] = n }
                    else if c.kind.isNumeric, let n = Cell.number(v) { o[c.name] = n }
                    else if c.kind == .bool { o[c.name] = v == "true" }
                    else { o[c.name] = v }
                }
                return o
            }
            let d = (try? JSONSerialization.data(withJSONObject: objs, options: [.prettyPrinted, .sortedKeys])) ?? Data()
            return String(decoding: d, as: UTF8.self) + "\n"
        }
    }

    private func delimited(_ sep: String) -> String {
        func field(_ v: String) -> String {
            if sep == "\t" { return v.replacingOccurrences(of: "\t", with: " ").replacingOccurrences(of: "\n", with: " ") }
            if v.contains(sep) || v.contains("\"") || v.contains("\n") || v.contains("\r") {
                return "\"" + v.replacingOccurrences(of: "\"", with: "\"\"") + "\""
            }
            return v
        }
        var s = columns.map { field($0.name) }.joined(separator: sep) + "\n"
        for r in rows { s += r.map(field).joined(separator: sep) + "\n" }
        return s
    }
}
