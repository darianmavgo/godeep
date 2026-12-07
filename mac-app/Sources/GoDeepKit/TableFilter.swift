import Foundation

/// The grid's filter language. Terms are space-separated and all must match
/// (quote a term to keep its spaces; `|` between terms means either):
///
/// | Term | Matches rows where |
/// |---|---|
/// | `word` | any cell contains word (case-insensitive) |
/// | `-word` | no cell contains word |
/// | `col:word` | col contains word |
/// | `col=word`, `col!=word` | col is (isn't) exactly word |
/// | `col>n` `col>=n` `col<n` `col<=n` | col compares so with n (numbers, else text) |
/// | `col~regex` | col matches the regular expression |
/// | `col:` | col is empty or NULL (`-col:` is not) |
///
/// A column is named by a case-insensitive prefix when that is unambiguous.
public struct TableFilter: Sendable, Equatable {
    public enum Op: String, Sendable { case contains = ":", eq = "=", ne = "!=", gt = ">", ge = ">=", lt = "<", le = "<=", regex = "~" }

    public struct Term: Sendable, Equatable {
        public var column: String?
        public var op: Op
        public var value: String
        public var negated: Bool
    }

    /// Disjunctions of conjunctions: [[a, b], [c]] is (a AND b) OR c.
    public var groups: [[Term]]
    public var text: String

    public var isEmpty: Bool { groups.allSatisfy(\.isEmpty) }

    public init(_ text: String) {
        self.text = text
        var groups: [[Term]] = [[]]
        for tok in Self.tokenize(text) {
            if tok == "|" || tok.uppercased() == "OR" {
                groups.append([])
                continue
            }
            if let t = Self.parse(tok) { groups[groups.count - 1].append(t) }
        }
        self.groups = groups.filter { !$0.isEmpty }
    }

    static func tokenize(_ s: String) -> [String] {
        var out: [String] = []
        var cur = ""
        var quote: Character? = nil
        for ch in s {
            if let q = quote {
                if ch == q { quote = nil } else { cur.append(ch) }
            } else if ch == "\"" || ch == "'" {
                quote = ch
            } else if ch == " " || ch == "\t" {
                if !cur.isEmpty { out.append(cur); cur = "" }
            } else {
                cur.append(ch)
            }
        }
        if !cur.isEmpty { out.append(cur) }
        return out
    }

    static func parse(_ tok: String) -> Term? {
        var s = Substring(tok)
        var neg = false
        if s.hasPrefix("-") && s.count > 1 { neg = true; s = s.dropFirst() }
        // The first operator character after an identifier-like column name.
        let ops: [Op] = [.ne, .ge, .le, .eq, .gt, .lt, .regex, .contains]
        var best: (Substring.Index, Op)? = nil
        for op in ops {
            if let r = s.range(of: op.rawValue) {
                let col = s[s.startIndex..<r.lowerBound]
                guard !col.isEmpty, col.allSatisfy({ $0.isLetter || $0.isNumber || $0 == "_" || $0 == "." }) else { continue }
                if best == nil || r.lowerBound < best!.0 || (r.lowerBound == best!.0 && op.rawValue.count > best!.1.rawValue.count) {
                    best = (r.lowerBound, op)
                }
            }
        }
        if let (at, op) = best {
            let col = String(s[s.startIndex..<at])
            let val = String(s[s.index(at, offsetBy: op.rawValue.count)...])
            return Term(column: col, op: op, value: val, negated: neg)
        }
        guard !s.isEmpty else { return nil }
        return Term(column: nil, op: .contains, value: String(s), negated: neg)
    }

    /// Resolves column names against t once and returns a row predicate.
    public func matcher(for t: DataTable) -> @Sendable ([String]) -> Bool {
        struct Compiled: Sendable {
            var col: Int?       // nil: any column
            var missing: Bool   // named a column the table doesn't have
            var op: Op
            var value: String
            var lower: String
            var number: Double?
            var regex: NSRegularExpression?
            var negated: Bool
        }
        let names = t.columns.map { $0.name.lowercased() }
        func resolve(_ name: String) -> Int? {
            let n = name.lowercased()
            if let i = names.firstIndex(of: n) { return i }
            let pre = names.indices.filter { names[$0].hasPrefix(n) }
            return pre.count == 1 ? pre[0] : nil
        }
        let compiled: [[Compiled]] = groups.map { g in
            g.map { term in
                let col = term.column.flatMap(resolve)
                return Compiled(col: col, missing: term.column != nil && col == nil, op: term.op,
                                value: term.value, lower: term.value.lowercased(),
                                number: Cell.number(term.value),
                                regex: term.op == .regex ? try? NSRegularExpression(pattern: term.value, options: [.caseInsensitive]) : nil,
                                negated: term.negated)
            }
        }
        @Sendable func test(_ c: Compiled, _ v: String) -> Bool {
            switch c.op {
            case .contains:
                if c.value.isEmpty { return Cell.isNull(v) }
                return v.range(of: c.lower, options: [.caseInsensitive, .diacriticInsensitive]) != nil
            case .eq: return v.caseInsensitiveCompare(c.value) == .orderedSame
            case .ne: return v.caseInsensitiveCompare(c.value) != .orderedSame
            case .regex:
                guard let re = c.regex else { return false }
                return re.firstMatch(in: v, range: NSRange(v.startIndex..., in: v)) != nil
            case .gt, .ge, .lt, .le:
                let cmp: Int
                if let n = c.number, let x = Cell.number(v) {
                    cmp = Cell.compare(x, n)
                } else if c.number != nil {
                    return false  // a numeric bound never matches a non-number
                } else {
                    cmp = Cell.compareText(v, c.value)
                }
                switch c.op {
                case .gt: return cmp > 0
                case .ge: return cmp >= 0
                case .lt: return cmp < 0
                default: return cmp <= 0
                }
            }
        }
        return { row in
            compiled.contains { g in
                g.allSatisfy { c in
                    if c.missing { return c.negated }
                    let hit: Bool
                    if let i = c.col { hit = test(c, row[i]) } else { hit = row.contains { test(c, $0) } }
                    return hit != c.negated
                }
            }
        }
    }
}
