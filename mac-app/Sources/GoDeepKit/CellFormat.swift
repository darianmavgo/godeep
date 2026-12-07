import Foundation

/// sqlswift's "make this value readable" formatting (SQLDocApp's
/// CellFormat), on godeep's string cells: chosen once per column from its
/// name, applied only when the guess is unambiguous, so raw data is never
/// hidden. The grid shows the raw value in its tooltip.
public enum CellFormat {
    public enum Kind: Sendable, Equatable {
        case none, time, size, millis, mode, json, signed, percent
    }

    public enum Tone: Sendable, Equatable { case neutral, positive, negative }

    public static func kind(forColumn name: String, columnKind: ColumnKind) -> Kind {
        let n = name.lowercased().trimmingCharacters(in: .whitespaces)
        if n == "mode" || n.contains("permission") || n.contains("perms") { return .mode }
        if n.hasSuffix("_ms") || n == "ms" || n.hasPrefix("elapsed") { return columnKind.isNumeric ? .millis : .none }
        if n == "ts" || n == "time" || n == "date" || n == "timestamp" || n == "updated" || n == "created"
            || n.hasSuffix("_at") || n.hasSuffix("_ts") || n.hasSuffix("_time") || n.hasSuffix("_date")
            || n.contains("epoch") || n == "mod_time" { return .time }
        if (n.contains("size") && !n.contains("pct")) || n.contains("bytes") || n == "heap" || n == "rss" {
            return columnKind.isNumeric ? .size : .none
        }
        if n.hasSuffix("_pct") || n.hasSuffix("%") || n == "pct" || n == "percent" { return .percent }
        if n == "delta" || n == "change" || n == "chg" || n.hasPrefix("Δ") || n.hasSuffix("_delta") { return .signed }
        if n.hasSuffix("_json") || n == "json" || n == "metadata" || n == "value" { return .json }
        return .none
    }

    public static func tone(_ v: String, kind: Kind) -> Tone {
        guard kind == .signed, let d = Cell.number(v) else { return .neutral }
        return d > 1e-9 ? .positive : (d < -1e-9 ? .negative : .neutral)
    }

    private static let epochFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd HH:mm:ss"
        f.timeZone = .current
        return f
    }()

    /// The display string, or nil to show the raw text.
    public static func pretty(_ v: String, kind: Kind) -> String? {
        switch kind {
        case .none: return nil
        case .mode:
            guard let i = Int64(v), i >= 0, i <= 0o7777 else { return nil }
            return permissions(i)
        case .time:
            guard let d = Double(v) else { return nil }
            if d > 100_000_000 && d < 4_102_444_800 { return epochFormatter.string(from: Date(timeIntervalSince1970: d)) }
            if d > 100_000_000_000 && d < 4_102_444_800_000 { return epochFormatter.string(from: Date(timeIntervalSince1970: d / 1000)) }
            return nil
        case .size:
            guard let i = Int64(v), i >= 1024 else { return nil }
            return byteSize(i)
        case .millis:
            guard let d = Double(v) else { return nil }
            return duration(ms: d)
        case .signed:
            guard let d = Cell.number(v), d > 0 else { return nil }
            return "+" + v
        case .percent:
            return nil
        case .json:
            return compactJSONSummary(v)
        }
    }

    public static func permissions(_ mode: Int64) -> String {
        let bits = ["---", "--x", "-w-", "-wx", "r--", "r-x", "rw-", "rwx"]
        let u = Int((mode >> 6) & 7), g = Int((mode >> 3) & 7), o = Int(mode & 7)
        return "\(bits[u])\(bits[g])\(bits[o]) (\(String(mode, radix: 8)))"
    }

    public static func byteSize(_ n: Int64) -> String {
        let units = ["B", "KB", "MB", "GB", "TB"]
        var v = Double(n), i = 0
        while v >= 1024 && i < units.count - 1 { v /= 1024; i += 1 }
        return i == 0 ? "\(n) B" : String(format: "%.1f %@", v, units[i])
    }

    public static func duration(ms: Double) -> String {
        if ms < 1000 { return Cell.format(ms) + " ms" }
        let s = ms / 1000
        if s < 120 { return String(format: "%.2f s", s) }
        let m = Int(s) / 60, h = m / 60
        if h > 0 { return "\(h)h \(m % 60)m" }
        return "\(m)m \(Int(s) % 60)s"
    }

    /// `{"a":1,"b":"x"}` as `a: 1 · b: x` (flat objects up to 2 KB).
    public static func compactJSONSummary(_ raw: String) -> String? {
        let t = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.hasPrefix("{"), t.hasSuffix("}"), t.utf8.count <= 2048,
              let obj = (try? JSONSerialization.jsonObject(with: Data(t.utf8))) as? [String: Any], !obj.isEmpty
        else { return nil }
        let keys = obj.keys.sorted()
        let parts = keys.prefix(6).map { "\($0): \(Cell.string(obj[$0]))" }
        return parts.joined(separator: " · ") + (keys.count > 6 ? " · …" : "")
    }
}
