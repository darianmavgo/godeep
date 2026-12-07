import Foundation

/// godeep's kernel log (klog) lines as table rows:
/// `[    12.345] sshd: listening on :22` → seq, time_s, subsystem, message.
public enum KernelLog {
    public static let columns = ["seq", "time_s", "subsystem", "message"]

    public static func row(_ line: String, seq: Int) -> [String] {
        var rest = Substring(TextTable.stripANSI(line))
        var time = ""
        if rest.hasPrefix("["), let close = rest.firstIndex(of: "]") {
            time = rest[rest.index(after: rest.startIndex)..<close].trimmingCharacters(in: .whitespaces)
            rest = rest[rest.index(after: close)...]
        }
        let msg = rest.trimmingCharacters(in: .whitespaces)
        var sub = ""
        var body = msg
        // "subsystem: message", where subsystem is one short word.
        if let colon = msg.range(of: ": ") {
            let head = msg[msg.startIndex..<colon.lowerBound]
            if !head.isEmpty, head.count <= 24, !head.contains(" ") {
                sub = String(head)
                body = String(msg[colon.upperBound...])
            }
        }
        return [String(seq), time, sub, body]
    }
}
