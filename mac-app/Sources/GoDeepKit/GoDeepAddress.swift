import Foundation

/// The Banquet Bar's addresses for godeep (Banquet URL standard,
/// https://github.com/darianmavgo/banquet; parser and serializer ported
/// from sqlswift, Sources/GoDeepKit/Banquet).
///
/// | Address | Shows |
/// |---|---|
/// | `kernel.db` | the Overview |
/// | `kernel.db/procs/name,-goroutines?where=goroutines>3` | a live kernel table (a page), its columns, sort and filter |
/// | `GODEEPDATA/godeep/godeep.db/settings/-updated` | a table of a SQLite file on a godeep volume (SQL page) |
/// | `godeep.db/settings` | the same, for godeep's own database |
/// | `GODEEPDATA/godeep/` | a folder (Files page) |
///
/// godeep's live tables have no file, so they are the tables of a virtual
/// dataset, `kernel.db`: the parser knows a dataset by its extension.
public enum GoDeepAddress {
    public static let kernelDataset = "kernel.db"
    /// godeep.db's vfs path, which the SQL page leaves empty.
    public static let defaultDB = "GODEEPDATA:godeep/godeep.db"

    public enum Target: Equatable, Sendable {
        /// A page (kernel.db/<page>); its grid gets columns, sort and filter.
        case page(String, GridIntent)
        /// A table of a SQLite file (dbPath is "VOLUME:path"; "" is godeep.db).
        case database(dbPath: String, table: String?, GridIntent)
        /// A folder on a volume ("VOLUME:path").
        case folder(String)
    }

    /// What a grid should show: nil members leave the grid as it is.
    public struct GridIntent: Equatable, Sendable {
        public var select: [String]? // nil: every column
        public var sort: SortKey?
        public var filter: String // the grid's filter language; "" clears it
        public var limit: Int?
        public var offset: Int?
        /// A database address the grid can't show as is (a where clause
        /// with no filter form, a slice): the SQL to run instead
        /// (BanquetComposer).
        public var sql: String?
        public init(select: [String]? = nil, sort: SortKey? = nil, filter: String = "", limit: Int? = nil, offset: Int? = nil, sql: String? = nil) {
            self.select = select; self.sort = sort; self.filter = filter; self.limit = limit; self.offset = offset; self.sql = sql
        }
    }

    public enum AddressError: LocalizedError, Equatable {
        case unknownPage(String)
        case parse(String)
        public var errorDescription: String? {
            switch self {
            case .unknownPage(let p): return "kernel.db has no table \"\(p)\""
            case .parse(let m): return m
            }
        }
    }

    // MARK: Text → place

    /// Reads what was typed. `pages` are the page ids kernel.db has; a bare
    /// page name ("procs", "goroutines/-gid") is accepted as a shorthand.
    public static func resolve(_ raw: String, pages: [String]) throws -> Target {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return .page("hub", GridIntent()) }
        // "procs/-goroutines" → kernel.db/procs/-goroutines
        let head = String(text.prefix { $0 != "/" && $0 != "?" && $0 != "[" })
        if pages.contains(head.lowercased()) { text = kernelDataset + "/" + text }
        // A volume path typed the vfs way: GODEEPDATA:godeep/godeep.db/settings
        if let colon = text.firstIndex(of: ":"), !text.contains("://"),
           text[..<colon].allSatisfy({ $0.isLetter || $0.isNumber || $0 == "_" || $0 == "-" }) {
            text = String(text[..<colon]) + "/" + text[text.index(after: colon)...]
        }
        let bq: Banquet
        do { bq = try BanquetParser.parse(text) } catch { throw AddressError.parse("\(error)") }

        if bq.isCollection {
            var folder = bq.dataSetPath
            if folder.hasPrefix("./") { folder.removeFirst(2) }
            if folder.hasPrefix("/") { folder.removeFirst() }
            return .folder(vfsPath(folder))
        }
        let translated = bq.whereClause.flatMap { filter(fromWhere: $0) }
        var intent = GridIntent(
            select: bq.select == ["*"] || bq.select.isEmpty ? nil : bq.select,
            sort: bq.sortColumn.map { SortKey($0, ascending: !bq.isSortDesc) },
            // A where with no SQL form is the grid's own filter language.
            filter: translated ?? bq.whereClause ?? "",
            limit: bq.limit, offset: bq.offset)
        let ds = bq.dataSetPath.hasPrefix("./") ? String(bq.dataSetPath.dropFirst(2)) : bq.dataSetPath
        if ds.lowercased() == kernelDataset {
            let t = bq.table.lowercased()
            if t.isEmpty { return .page("hub", intent) }
            guard pages.contains(t) else { throw AddressError.unknownPage(bq.table) }
            return .page(t, intent)
        }
        let db = ds.lowercased() == "godeep.db" || vfsPath(ds) == defaultDB ? "" : vfsPath(ds)
        let untranslated = bq.whereClause.map { !$0.isEmpty && translated == nil } ?? false
        if !bq.table.isEmpty, untranslated || bq.limit != nil || bq.offset != nil || bq.groupBy != nil {
            intent.sql = BanquetComposer.compose(bq)
            intent.filter = ""
        }
        return .database(dbPath: db, table: bq.table.isEmpty ? nil : bq.table, intent)
    }

    /// "GODEEPDATA/godeep/godeep.db" → "GODEEPDATA:godeep/godeep.db".
    static func vfsPath(_ p: String) -> String {
        let s = p.hasPrefix("/") ? String(p.dropFirst()) : p
        guard let slash = s.firstIndex(of: "/") else { return s.isEmpty ? "" : s + ":" }
        return String(s[..<slash]) + ":" + s[s.index(after: slash)...]
    }

    /// "GODEEPDATA:godeep/godeep.db" → "GODEEPDATA/godeep/godeep.db".
    static func urlPath(_ vfs: String) -> String {
        guard let colon = vfs.firstIndex(of: ":") else { return vfs }
        let rest = vfs[vfs.index(after: colon)...]
        return String(vfs[..<colon]) + (rest.isEmpty ? "/" : "/" + rest)
    }

    // MARK: Place → text

    /// The address of a kernel table page and its grid state.
    public static func pageURL(_ page: String, columns: [String], visible: [String], sort: [SortKey], filter: String) -> String {
        if page == "hub" { return kernelDataset }
        return canonical(dataset: kernelDataset, table: page, columns: columns, visible: visible, sort: sort, filter: filter)
    }

    /// The address of a table of a SQLite file.
    public static func databaseURL(dbPath: String, table: String?, columns: [String], visible: [String], sort: [SortKey], filter: String) -> String {
        let ds = dbPath.isEmpty || dbPath == defaultDB ? "godeep.db" : urlPath(dbPath)
        guard let table, !table.isEmpty else { return ds }
        return canonical(dataset: ds, table: table, columns: columns, visible: visible, sort: sort, filter: filter)
    }

    /// The address of a folder.
    public static func folderURL(_ vfs: String) -> String {
        let p = urlPath(vfs)
        return p.hasSuffix("/") ? p : p + "/"
    }

    static func canonical(dataset: String, table: String, columns: [String], visible: [String], sort: [SortKey], filter: String) -> String {
        var select = visible.count < columns.count && !visible.isEmpty ? visible : ["*"]
        // A sort marker names a shown column (sqlswift's rule): keep the
        // sorted column in an explicit list.
        if select != ["*"], let s = sort.first, !select.contains(s.column) { select.append(s.column) }
        let trimmed = filter.trimmingCharacters(in: .whitespaces)
        let bq = Banquet(dataSetPath: dataset, table: table, select: select,
                         sortColumn: sort.first?.column, isSortDesc: sort.first.map { !$0.ascending } ?? false,
                         whereClause: trimmed.isEmpty ? nil : (whereClause(fromFilter: trimmed) ?? trimmed))
        return BanquetSerializer.canonicalString(for: bq)
    }

    // MARK: Grid filter ⇄ SQL where

    /// The grid filter as SQL, or nil when a term has no SQL form (a
    /// word matched against every column, a regex).
    public static func whereClause(fromFilter text: String) -> String? {
        let f = TableFilter(text)
        guard !f.isEmpty else { return nil }
        var ors: [String] = []
        for group in f.groups {
            var ands: [String] = []
            for t in group {
                guard let col = t.column, isIdentifier(col) else { return nil }
                let v = t.value
                var c: String
                switch t.op {
                case .eq: c = v.isEmpty ? "\(col) IS NULL" : "\(col)=\(literal(v))"
                case .ne: c = "\(col)!=\(literal(v))"
                case .gt, .ge, .lt, .le: c = "\(col)\(t.op.rawValue)\(literal(v))"
                case .contains: c = v.isEmpty ? "\(col) IS NULL" : "\(col) LIKE \(quoted("%" + v + "%"))"
                case .regex: return nil
                }
                if t.negated { c = "NOT \(c)" }
                ands.append(c)
            }
            ors.append(ands.joined(separator: " AND "))
        }
        return ors.joined(separator: " OR ")
    }

    /// SQL where as the grid's filter, for the forms whereClause writes
    /// (col=v, col!=v, comparisons, col LIKE '%v%', IS NULL, NOT, AND, OR).
    /// nil when it is anything else.
    public static func filter(fromWhere sql: String) -> String? {
        let toks = sqlTokens(sql)
        guard !toks.isEmpty else { return nil }
        var groups: [[String]] = [[]]
        var i = 0
        func peek(_ k: Int = 0) -> String? { i + k < toks.count ? toks[i + k] : nil }
        while i < toks.count {
            let w = toks[i].uppercased()
            if w == "OR" { groups.append([]); i += 1; continue }
            if w == "AND" { i += 1; continue }
            var neg = false
            if w == "NOT" { neg = true; i += 1 }
            guard let col = peek(), isIdentifier(col), let op = peek(1) else { return nil }
            var term: String
            switch op.uppercased() {
            case "=", "==", "!=", "<>", ">", ">=", "<", "<=":
                guard let raw = peek(2) else { return nil }
                let v = unquote(raw)
                let gop = op == "==" ? "=" : op == "<>" ? "!=" : op
                term = "\(col)\(gop)\(filterValue(v))"
                i += 3
            case "LIKE":
                guard let raw = peek(2), raw.hasPrefix("'") else { return nil }
                var v = unquote(raw)
                guard v.hasPrefix("%"), v.hasSuffix("%"), v.count >= 2 else { return nil }
                v = String(v.dropFirst().dropLast())
                term = "\(col):\(filterValue(v))"
                i += 3
            case "IS":
                if peek(2)?.uppercased() == "NULL" { term = "\(col):"; i += 3 }
                else if peek(2)?.uppercased() == "NOT", peek(3)?.uppercased() == "NULL" { term = "\(col):"; neg.toggle(); i += 4 }
                else { return nil }
            default: return nil
            }
            groups[groups.count - 1].append((neg ? "-" : "") + term)
        }
        guard groups.allSatisfy({ !$0.isEmpty }) else { return nil }
        return groups.map { $0.joined(separator: " ") }.joined(separator: " | ")
    }

    static func isIdentifier(_ s: String) -> Bool {
        !s.isEmpty && s.first.map { $0.isLetter || $0 == "_" } == true && s.allSatisfy { $0.isLetter || $0.isNumber || $0 == "_" }
    }

    static func literal(_ v: String) -> String { Double(v) != nil ? v : quoted(v) }
    static func quoted(_ v: String) -> String { "'" + v.replacingOccurrences(of: "'", with: "''") + "'" }
    static func unquote(_ s: String) -> String {
        guard s.count >= 2, s.hasPrefix("'"), s.hasSuffix("'") else { return s }
        return String(s.dropFirst().dropLast()).replacingOccurrences(of: "''", with: "'")
    }
    /// A value as the filter language writes it: quoted when it has a space.
    static func filterValue(_ v: String) -> String { v.contains(" ") ? "\"\(v)\"" : v }

    /// Words, 'strings' and operators of a small SQL expression.
    static func sqlTokens(_ s: String) -> [String] {
        var out: [String] = []
        var cur = ""
        var chars = Array(s)[...]
        func flush() { if !cur.isEmpty { out.append(cur); cur = "" } }
        while let c = chars.first {
            chars = chars.dropFirst()
            if c == "'" {
                flush()
                var lit = "'"
                while let d = chars.first {
                    chars = chars.dropFirst()
                    if d == "'" {
                        if chars.first == "'" { lit += "''"; chars = chars.dropFirst(); continue }
                        break
                    }
                    lit.append(d)
                }
                out.append(lit + "'")
            } else if c == " " || c == "\t" || c == "\n" {
                flush()
            } else if "=<>!".contains(c) {
                flush()
                var op = String(c)
                if let d = chars.first, "=<>".contains(d) { op.append(d); chars = chars.dropFirst() }
                out.append(op)
            } else if c == "(" || c == ")" {
                flush(); out.append(String(c))
            } else {
                cur.append(c)
            }
        }
        flush()
        return out
    }
}
