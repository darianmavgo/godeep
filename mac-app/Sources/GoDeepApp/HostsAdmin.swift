import AppKit
import GoDeepKit

/// Applies a focus block to the whole Mac as an administrator, through
/// macOS's own authorization dialog ("GoDeep wants to make changes"),
/// answered with Touch ID where the Mac has it, or the account password.
/// One prompt does both halves, as SelfControl does: /etc/hosts, and pf
/// rules refusing the blocked sites' addresses (FocusFirewall), plus a
/// root timer that undoes both when the block ends. The daemon can't show
/// that dialog (no window, no cgo), so it only says what the block needs
/// (focus.hosts); the app checks it (HostsFile.refusal, FocusFirewall.check)
/// and builds the root command itself.
enum HostsAdminError: LocalizedError {
    case cancelled
    case refused(String)
    case failed(String)

    var errorDescription: String? {
        switch self {
        case .cancelled: return "Not applied to the rest of the Mac: authentication was cancelled."
        case .refused(let why): return "GoDeep refused to apply the block: \(why)."
        case .failed(let why): return "Couldn't apply the block: \(why)"
        }
    }
}

@MainActor
enum HostsAdmin {
    struct Applied { var names: Int; var addrs: Int; var exempt: [String]; var pfRules: Int; var pfOn: Bool }

    /// Applies hf (a block when hf.firewall or hf.names is not empty,
    /// else the end of one). `endsAt` is when the root timer undoes it.
    static func apply(_ hf: FocusHostsResult, endsAt: Date?) throws -> Applied {
        let current = (try? String(contentsOfFile: HostsFile.path, encoding: .utf8)) ?? ""
        let hosts: String? = current == hf.content ? nil : hf.content
        if let hosts, let why = HostsFile.refusal(current: current, proposed: hosts) { throw HostsAdminError.refused(why) }
        let cleared = hf.cleared ?? current
        if let why = HostsFile.refusal(current: hf.content, proposed: cleared) { throw HostsAdminError.refused("end-of-block hosts file: \(why)") }
        let addrs: [String]
        do { addrs = try FocusFirewall.check(hf.firewall ?? []) } catch {
            throw HostsAdminError.refused("bad firewall address list (\(error))")
        }
        let blocking = !(hf.names ?? []).isEmpty || !addrs.isEmpty
        let secs = Int((endsAt ?? Date()).timeIntervalSinceNow.rounded(.up))
        if blocking && secs <= 0 { throw HostsAdminError.refused("the block has already ended") }

        // The hosts text goes to a file only this user can reach; root
        // copies it (cp keeps /etc/hosts's owner and mode).
        let fm = FileManager.default
        let dir = fm.temporaryDirectory.appendingPathComponent("godeep-hosts-\(UUID().uuidString)")
        try fm.createDirectory(at: dir, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        defer { try? fm.removeItem(at: dir) }
        let tmp = dir.appendingPathComponent("hosts")
        if let hosts { try hosts.write(to: tmp, atomically: false, encoding: .utf8) }

        let cmd = FocusFirewall.command(checked: blocking ? addrs : [], hostsTmp: tmp.path, hosts: hosts,
                                        cleared: cleared, endsIn: secs)
        let reason = reason(names: hf.names ?? [], addrs: addrs.count, blocking: blocking)
        let source = "do shell script \(appleScriptString(cmd)) with prompt \(appleScriptString(reason)) with administrator privileges"
        var err: NSDictionary?
        let out = NSAppleScript(source: source)?.executeAndReturnError(&err).stringValue ?? ""
        if let err {
            if (err[NSAppleScript.errorNumber] as? Int) == -128 { throw HostsAdminError.cancelled }
            throw HostsAdminError.failed(err[NSAppleScript.errorMessage] as? String ?? "\(err)")
        }
        if let hosts, ((try? String(contentsOfFile: HostsFile.path, encoding: .utf8)) ?? "") != hosts {
            throw HostsAdminError.failed("/etc/hosts doesn't hold the new text after the copy")
        }
        let r = FocusFirewall.report(out)
        if blocking && !addrs.isEmpty && (r.rules == 0 || !r.enabled) {
            throw HostsAdminError.failed("the firewall didn't take the rules (\(out.split(separator: "\n").last ?? "no output"))")
        }
        return Applied(names: (hf.names ?? []).count, addrs: addrs.count, exempt: hf.firewall_exempt ?? [], pfRules: r.rules, pfOn: r.enabled)
    }

    /// The dialog's line: what is about to change, in words.
    static func reason(names: [String], addrs: Int, blocking: Bool) -> String {
        if !blocking { return "GoDeep wants to end its focus block, so every site opens again in Safari, Chrome and other apps." }
        let sites = names.filter { !$0.hasPrefix("www.") }
        let shown = sites.prefix(4).joined(separator: ", ")
        let more = sites.count > 4 ? " and \(sites.count - 4) more" : ""
        return "GoDeep wants to block \(shown)\(more) in Safari, Chrome and other apps until the focus block ends (/etc/hosts and the firewall: \(addrs) addresses)."
    }

    static func appleScriptString(_ s: String) -> String {
        "\"" + s.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\""
    }
}
