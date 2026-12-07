import Foundation

/// Turns what a godeep command prints into a table, so any command's output
/// can be sorted, filtered, grouped and pivoted. Tried in order: JSON (an
/// array of objects, or one object per line), TSV, CSV, `key: value` lines,
/// aligned columns under a header (ps, lsdev, df, ports), whitespace fields;
/// else one `line` column.
public enum TextTable {
    public enum Shape: String, Sendable { case json, tsv, csv, keyValue = "key/value", columns, fields, lines }

    public static func parse(_ raw: String) -> (DataTable, Shape) {
        let text = stripANSI(raw).replacingOccurrences(of: "\r\n", with: "\n")
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
            .map { String($0).replacingOccurrences(of: "\r", with: "") }
            .filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
        guard !lines.isEmpty else { return (.empty, .lines) }

        if let t = json(text, lines) { return (t, .json) }
        if lines.count >= 1, let t = delimited(lines, "\t") { return (t, .tsv) }
        if lines.count >= 2, let t = csv(lines) { return (t, .csv) }
        if let t = keyValue(lines) { return (t, .keyValue) }
        if lines.count >= 2, let t = aligned(lines) { return (t, .columns) }
        if lines.count >= 2, let t = fields(lines) { return (t, .fields) }
        return (DataTable(names: ["line"], rows: lines.map { [$0] }), .lines)
    }

    public static func stripANSI(_ s: String) -> String {
        guard s.contains("\u{1b}") else { return s }
        return s.replacingOccurrences(of: "\u{1b}\\[[0-9;?]*[ -/]*[@-~]|\u{1b}\\][^\u{7}]*\u{7}|\u{1b}[()][0-9A-Za-z]",
                                      with: "", options: .regularExpression)
    }

    static func json(_ text: String, _ lines: [String]) -> DataTable? {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.hasPrefix("[") || t.hasPrefix("{") else { return nil }
        if let arr = (try? JSONSerialization.jsonObject(with: Data(t.utf8))) as? [[String: Any]], !arr.isEmpty {
            return DataTable.fromObjects(arr)
        }
        if let obj = (try? JSONSerialization.jsonObject(with: Data(t.utf8))) as? [String: Any] {
            return DataTable(names: ["key", "value"], rows: obj.keys.sorted().map { [$0, Cell.string(obj[$0])] })
        }
        var objs: [[String: Any]] = []
        for l in lines {
            guard let o = (try? JSONSerialization.jsonObject(with: Data(l.utf8))) as? [String: Any] else { return nil }
            objs.append(o)
        }
        return objs.isEmpty ? nil : DataTable.fromObjects(objs)
    }

    static func delimited(_ lines: [String], _ sep: Character) -> DataTable? {
        let split = lines.map { $0.split(separator: sep, omittingEmptySubsequences: false).map(String.init) }
        guard let n = split.first?.count, n >= 2, split.allSatisfy({ $0.count == n }) else { return nil }
        return withHeader(split)
    }

    static func csv(_ lines: [String]) -> DataTable? {
        guard lines[0].contains(",") else { return nil }
        let rows = lines.map(csvFields)
        guard let n = rows.first?.count, n >= 2, rows.allSatisfy({ $0.count == n }) else { return nil }
        // Prose has commas too: insist the header looks like names.
        guard rows[0].allSatisfy({ !$0.isEmpty && $0.count <= 64 && !$0.contains(". ") }) else { return nil }
        return withHeader(rows)
    }

    static func csvFields(_ line: String) -> [String] {
        var out: [String] = []
        var cur = ""
        var inQ = false
        var it = Array(line)[...]
        while let ch = it.popFirst() {
            if inQ {
                if ch == "\"" {
                    if it.first == "\"" { cur.append("\""); it = it.dropFirst() } else { inQ = false }
                } else { cur.append(ch) }
            } else if ch == "\"" && cur.isEmpty {
                inQ = true
            } else if ch == "," {
                out.append(cur); cur = ""
            } else {
                cur.append(ch)
            }
        }
        out.append(cur)
        return out.map { $0.trimmingCharacters(in: .whitespaces) }
    }

    static func keyValue(_ lines: [String]) -> DataTable? {
        guard lines.count >= 2 else { return nil }
        var rows: [[String]] = []
        for l in lines {
            guard let r = l.range(of: ":") ?? l.range(of: "=") else { return nil }
            let k = l[l.startIndex..<r.lowerBound].trimmingCharacters(in: .whitespaces)
            let v = l[r.upperBound...].trimmingCharacters(in: .whitespaces)
            guard !k.isEmpty, k.count <= 40, !k.contains("  "), k.split(separator: " ").count <= 4 else { return nil }
            rows.append([k, v])
        }
        return DataTable(names: ["key", "value"], rows: rows)
    }

    /// Columns under a header, cut where the header's words start. A cell
    /// that runs past its column (a long name) pushes the cut to the next
    /// space, so ragged rows still land in the right columns.
    static func aligned(_ lines: [String]) -> DataTable? {
        let header = Array(lines[0])
        var starts: [Int] = []
        for (i, ch) in header.enumerated() where ch != " " && (i == 0 || header[i - 1] == " ") { starts.append(i) }
        // Two-word headers ("GOROUTINE STATES", "WAITING ON"): a word one
        // space after the last starts a column only if the body agrees, with
        // a gap of two spaces before it in most rows.
        let body = lines.dropFirst().map { Array($0) }
        starts = starts.enumerated().filter { j, st in
            guard j > 0, st >= 2, header[st - 2] != " " else { return true }
            // Rows too short to reach it say nothing either way.
            let reach = body.filter { $0.count > st }
            let gaps = reach.filter { $0[st - 1] == " " && $0[st - 2] == " " }.count
            return !reach.isEmpty && gaps * 2 > reach.count
        }.map(\.element)
        guard starts.count >= 2 else { return nil }
        let names = starts.indices.map { j -> String in
            let end = j + 1 < starts.count ? starts[j + 1] : header.count
            return String(header[starts[j]..<end]).trimmingCharacters(in: .whitespaces)
        }
        // A header is words, not data.
        guard names.allSatisfy({ !$0.isEmpty && Cell.number($0) == nil }) else { return nil }
        // Split headers like "STATE" "WAITING ON" must be one column each:
        // if a body line has a non-space right before most cuts, it isn't aligned.
        var rows: [[String]] = []
        var misaligned = 0
        for l in lines.dropFirst() {
            let c = Array(l)
            var cells: [String] = []
            var from = 0
            for j in starts.indices {
                if j + 1 == starts.count {
                    cells.append(from < c.count ? String(c[from...]).trimmingCharacters(in: .whitespaces) : "")
                    break
                }
                var cut = min(starts[j + 1], c.count)
                if cut < c.count && cut > from && c[cut - 1] != " " && c[cut] != " " {
                    misaligned += 1
                    while cut < c.count && c[cut] != " " { cut += 1 }
                }
                cells.append(from < cut ? String(c[from..<cut]).trimmingCharacters(in: .whitespaces) : "")
                from = cut
            }
            rows.append(cells)
        }
        if misaligned > rows.count { return nil }
        return DataTable(names: dedupe(names), rows: rows)
    }

    static func fields(_ lines: [String]) -> DataTable? {
        let split = lines.map { $0.split(whereSeparator: { $0 == " " || $0 == "\t" }).map(String.init) }
        let counts = split.map(\.count)
        guard let n = counts.max(), n >= 2 else { return nil }
        // Most lines must have the same number of fields.
        let modal = Dictionary(grouping: counts, by: { $0 }).max { $0.value.count < $1.value.count }!.key
        guard modal >= 2, counts.filter({ $0 == modal }).count * 10 >= counts.count * 7 else { return nil }
        let fold: ([String]) -> [String] = { f in
            f.count <= modal ? f + Array(repeating: "", count: modal - f.count)
                : Array(f.prefix(modal - 1)) + [f.dropFirst(modal - 1).joined(separator: " ")]
        }
        let rows = split.map(fold)
        let headerish = rows[0].allSatisfy { Cell.number($0) == nil } && rows.dropFirst().contains { $0.contains { Cell.number($0) != nil } }
        if headerish { return DataTable(names: dedupe(rows[0]), rows: Array(rows.dropFirst())) }
        return DataTable(names: (1...modal).map { "c\($0)" }, rows: rows)
    }

    static func withHeader(_ rows: [[String]]) -> DataTable {
        let headerish = rows.count > 1 && rows[0].allSatisfy { !$0.isEmpty && Cell.number($0) == nil }
        if headerish { return DataTable(names: dedupe(rows[0]), rows: Array(rows.dropFirst())) }
        return DataTable(names: (1...rows[0].count).map { "c\($0)" }, rows: rows)
    }

    static func dedupe(_ names: [String]) -> [String] {
        var seen: [String: Int] = [:]
        return names.map { n in
            let base = n.isEmpty ? "col" : n
            seen[base, default: 0] += 1
            return seen[base]! == 1 ? base : "\(base)_\(seen[base]!)"
        }
    }
}
