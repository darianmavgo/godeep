import Foundation

/// The firewall half of a focus block on macOS, copied from SelfControl:
/// /etc/hosts doesn't hold here (the resolver answers blocked names from
/// DNS anyway), so pf refuses outgoing TCP and UDP to the blocked sites'
/// addresses until the block ends. The daemon resolves the names
/// (focus.hosts `firewall`); this checks every address and builds the
/// rules and the root commands itself, so nothing the daemon's socket says
/// reaches root except checked addresses and hosts text that
/// HostsFile.refusal allowed. Mirrors apps/focus firewall.go.
public enum FocusFirewall {
    /// A sub-anchor of the com.apple anchor macOS's /etc/pf.conf already
    /// loads: /etc/pf.conf itself is never edited.
    public static let anchor = "com.apple/250.godeep.focus"
    /// Root's own directory for the block's state.
    public static let dir = "/var/db/godeep-focus"
    public static let maxAddrs = 4096

    public enum Problem: Error, Equatable { case badAddress(String), tooMany(Int) }

    /// The canonical form of a public IPv4 or IPv6 address, or nil for
    /// anything else (names, ranges, loopback, private, link-local,
    /// multicast, unspecified: blocking those cuts the Mac off from itself
    /// or its network).
    public static func publicAddress(_ s: String) -> String? {
        var v4 = in_addr(), v6 = in6_addr()
        if inet_pton(AF_INET, s, &v4) == 1 {
            let b = withUnsafeBytes(of: v4) { Array($0) }
            switch (b[0], b[1]) {
            case (0, _), (10, _), (127, _), (169, 254), (192, 168): return nil
            case (172, 16...31), (100, 64...127): return nil
            default: if b[0] >= 224 { return nil }
            }
            return ntop(AF_INET, &v4, Int(INET_ADDRSTRLEN))
        }
        if inet_pton(AF_INET6, s, &v6) == 1 {
            let b = withUnsafeBytes(of: v6) { Array($0) }
            if b.allSatisfy({ $0 == 0 }) || (b[0..<15].allSatisfy { $0 == 0 } && b[15] == 1) { return nil } // :: and ::1
            if b[0] == 0xff || b[0] & 0xfe == 0xfc || (b[0] == 0xfe && b[1] & 0xc0 == 0x80) { return nil }
            if b[0..<10].allSatisfy({ $0 == 0 }) && b[10] == 0xff && b[11] == 0xff { // ::ffff:a.b.c.d
                return publicAddress("\(b[12]).\(b[13]).\(b[14]).\(b[15])")
            }
            return ntop(AF_INET6, &v6, Int(INET6_ADDRSTRLEN))
        }
        return nil
    }

    private static func ntop<T>(_ af: Int32, _ a: inout T, _ len: Int) -> String? {
        var buf = [CChar](repeating: 0, count: len)
        guard inet_ntop(af, &a, &buf, socklen_t(len)) != nil else { return nil }
        return String(cString: buf)
    }

    /// Checked, canonical, sorted and distinct.
    public static func check(_ addrs: [String]) throws -> [String] {
        guard addrs.count <= maxAddrs else { throw Problem.tooMany(addrs.count) }
        var out = Set<String>()
        for a in addrs {
            guard let c = publicAddress(a) else { throw Problem.badAddress(a) }
            out.insert(c)
        }
        return out.sorted()
    }

    /// The anchor's text (same as apps/focus PFRules): "block return"
    /// fails a browser at once rather than leaving it hanging.
    public static func rules(_ checked: [String]) -> String {
        guard !checked.isEmpty else { return "" }
        return "table <godeep_focus> const { \(checked.joined(separator: ", ")) }\n"
            + "block return out quick proto { tcp, udp } from any to <godeep_focus>\n"
    }

    /// The script root runs at the block's end (SelfControl keeps a root
    /// daemon for this; godeep leaves one sleeping shell): empty the
    /// anchor, give back the pf token, and put /etc/hosts back, but only
    /// if it still holds what was written at the start.
    public static func endScript(afterSeconds secs: Int) -> String {
        """
        #!/bin/sh
        # godeep focus: ends the block (written by GoDeep.app as root)
        /bin/sleep \(max(1, secs))
        /sbin/pfctl -q -a '\(anchor)' -F all 2>/dev/null
        if [ -s \(dir)/pftoken ]; then /sbin/pfctl -q -X "$(/bin/cat \(dir)/pftoken)" 2>/dev/null; fi
        if [ -f \(dir)/hosts.applied ] && /usr/bin/cmp -s /etc/hosts \(dir)/hosts.applied; then /bin/cp \(dir)/hosts.cleared /etc/hosts; fi
        /bin/rm -f \(dir)/pftoken \(dir)/hosts.applied \(dir)/hosts.cleared \(dir)/end.pid
        /usr/bin/dscacheutil -flushcache; /usr/bin/killall -HUP mDNSResponder

        """
    }

    /// One root shell command that applies a block (addresses not empty)
    /// or ends one (empty). `hostsTmp` is a copy of `hosts` in a 0700
    /// directory, copied over /etc/hosts when `hosts` is not nil; the caller
    /// verifies the result. Everything else is inline and quoted.
    public static func command(checked: [String], hostsTmp: String?, hosts: String?, cleared: String, endsIn secs: Int) -> String {
        let q = shellQuote
        var c = ["/bin/mkdir -p \(dir)", "/bin/chmod 700 \(dir)",
                 // The last block's end timer, if still sleeping (by pid,
                 // checked: a pid kept across a restart may be reused).
                 "p=$(/bin/cat \(dir)/end.pid 2>/dev/null); if [ -n \"$p\" ] && /bin/ps -p \"$p\" -o command= | /usr/bin/grep -q '\(dir)/end.sh'; then /bin/kill \"$p\"; fi; /bin/rm -f \(dir)/end.pid"]
        if let hostsTmp, hosts != nil { c.append("/bin/cp \(q(hostsTmp)) /etc/hosts") }
        if checked.isEmpty {
            c.append("/sbin/pfctl -q -a '\(anchor)' -F all 2>/dev/null; true")
            c.append("if [ -s \(dir)/pftoken ]; then /sbin/pfctl -q -X \"$(/bin/cat \(dir)/pftoken)\" 2>/dev/null; fi; true")
            c.append("/bin/rm -f \(dir)/pftoken \(dir)/hosts.applied \(dir)/hosts.cleared \(dir)/end.sh")
        } else {
            c.append("/usr/bin/printf %s \(q(rules(checked))) | /sbin/pfctl -q -a '\(anchor)' -f -")
            // pf on, counted: our token keeps it on until we give it back,
            // without turning it off under anyone else (a VPN) at the end.
            c.append("if [ ! -s \(dir)/pftoken ]; then /sbin/pfctl -E 2>&1 | /usr/bin/sed -n 's/^Token : //p' > \(dir)/pftoken; fi")
            // Cut connections already open to them (a tab left on x.com).
            for a in checked { c.append("/sbin/pfctl -q -k \(a.contains(":") ? "::/0" : "0.0.0.0/0") -k \(a) 2>/dev/null; true") }
            c.append("/bin/cp /etc/hosts \(dir)/hosts.applied")
            c.append("/usr/bin/printf %s \(q(cleared)) > \(dir)/hosts.cleared")
            c.append("/usr/bin/printf %s \(q(endScript(afterSeconds: secs))) > \(dir)/end.sh")
            c.append("/usr/bin/nohup /bin/sh \(dir)/end.sh >/dev/null 2>&1 & echo $! > \(dir)/end.pid")
        }
        c.append("/usr/bin/dscacheutil -flushcache; /usr/bin/killall -HUP mDNSResponder; true")
        // What pf holds now, for the app to report (see `report`).
        c.append("echo \"rules=$(/sbin/pfctl -a '\(anchor)' -sr 2>/dev/null | /usr/bin/grep -c godeep_focus) $(/sbin/pfctl -s info 2>/dev/null | /usr/bin/grep -o 'Status: [A-Za-z]*')\"")
        return c.joined(separator: "\n")
    }

    /// The command's last line, read: anchor rules loaded and pf enabled.
    public static func report(_ out: String) -> (rules: Int, enabled: Bool) {
        let last = out.split(separator: "\n").last.map(String.init) ?? out
        var rules = 0
        if let r = last.range(of: #"rules=(\d+)"#, options: .regularExpression) {
            rules = Int(last[r].dropFirst("rules=".count)) ?? 0
        }
        return (rules, last.contains("Status: Enabled"))
    }

    public static func shellQuote(_ s: String) -> String { "'" + s.replacingOccurrences(of: "'", with: "'\\''") + "'" }
}

extension ISO8601DateFormatter {
    /// RFC 3339 with or without fractional seconds (Go writes both).
    public static func lenient(_ s: String) -> Date? {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f.date(from: s) { return d }
        f.formatOptions = [.withInternetDateTime]
        return f.date(from: s)
    }
}
