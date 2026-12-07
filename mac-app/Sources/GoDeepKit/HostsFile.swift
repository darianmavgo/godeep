import Foundation

/// The check GoDeep.app makes before it writes /etc/hosts as an
/// administrator: the text godeep proposes (focus.hosts) may differ from
/// the file on disk only inside godeep's own section, and that section may
/// hold only block lines ("127.0.0.1 name" and "::1 name", or the older
/// "0.0.0.0"/"::" form that macOS ignores) and comments. Anything
/// else is refused, so the daemon's socket can never be used to rewrite the
/// rest of the file with root's authority. Mirrors apps/focus RewriteHosts.
public enum HostsFile {
    public static let path = "/etc/hosts"
    public static let markBegin = "# godeep-focus begin"
    public static let markEnd = "# godeep-focus end"
    /// Where a block line may point: loopback (what godeep writes on macOS)
    /// or the unspecified addresses (an older section, being replaced).
    static let sinkholes: Set<String> = ["127.0.0.1", "::1", "0.0.0.0", "::"]

    /// nil when `proposed` is safe to write over `current`, else why not.
    public static func refusal(current: String, proposed: String) -> String? {
        let cur = lines(current), next = lines(proposed)
        guard next.filter({ $0.trimmingCharacters(in: .whitespaces) == markBegin }).count <= 1 else {
            return "more than one godeep section"
        }
        guard let section = section(next) else { return "godeep's section is not closed" }
        for ln in section {
            let t = ln.trimmingCharacters(in: .whitespaces)
            if t.isEmpty || t.hasPrefix("#") { continue }
            let parts = t.split(whereSeparator: { $0 == " " || $0 == "\t" })
            guard parts.count == 2, sinkholes.contains(String(parts[0])), isHostName(String(parts[1])) else {
                return "unexpected line in godeep's section: \(t)"
            }
            if isProtected(String(parts[1])) { return "refusing to block \(parts[1])" }
        }
        guard trimTail(strip(cur)) == trimTail(strip(next)) else {
            return "the change touches lines outside godeep's section"
        }
        return nil
    }

    /// The names a proposed file blocks (for the prompt).
    public static func blockedNames(_ text: String) -> [String] {
        var out: [String] = []
        for ln in section(lines(text)) ?? [] {
            let parts = ln.trimmingCharacters(in: .whitespaces).split(separator: " ")
            if parts.count == 2, parts[0] == "0.0.0.0" || parts[0] == "127.0.0.1" { out.append(String(parts[1])) }
        }
        return out
    }

    static func lines(_ s: String) -> [String] {
        var ls = s.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        if ls.last == "" { ls.removeLast() }
        return ls
    }

    /// The lines between the markers; [] when there is no section, nil
    /// when one is opened and never closed.
    static func section(_ ls: [String]) -> [String]? {
        var inside = false, out: [String] = []
        for ln in ls {
            let t = ln.trimmingCharacters(in: .whitespaces)
            if t == markBegin { inside = true; continue }
            if inside && t == markEnd { inside = false; continue }
            if inside { out.append(ln) }
        }
        return inside ? nil : out
    }

    static func strip(_ ls: [String]) -> [String] {
        var inside = false, out: [String] = []
        for ln in ls {
            let t = ln.trimmingCharacters(in: .whitespaces)
            if t == markBegin { inside = true; continue }
            if inside { if t == markEnd { inside = false }; continue }
            out.append(ln)
        }
        return out
    }

    static func trimTail(_ ls: [String]) -> [String] {
        var ls = ls
        while let l = ls.last, l.trimmingCharacters(in: .whitespaces).isEmpty { ls.removeLast() }
        return ls
    }

    static func isHostName(_ s: String) -> Bool {
        !s.isEmpty && s.count <= 253 && s.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "." || $0 == "-" || $0 == "_") }
    }

    static func isProtected(_ s: String) -> Bool {
        let n = s.lowercased()
        return n == "localhost" || n.hasSuffix(".localhost") || n == "broadcasthost"
    }
}
