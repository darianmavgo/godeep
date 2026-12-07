import AppKit
import SwiftUI

/// sqlswift's design tokens (SQLDocCore/Generated/DesignTokens.swift),
/// resolved for light and dark: the same ink, rule, head and green accent,
/// so GoDeep reads as a sibling of sqldoc and FileStudio.
enum Token {
    static let page = dyn("#ffffff", "#202124")
    static let ground = dyn("#d6d9dc", "#16171a")
    static let ink = dyn("#202124", "#e8eaed")
    static let dim = dyn("#5f6368", "#9aa0a6")
    static let rule = dyn("#e3e5e8", "#35373b")
    static let ruleStrong = dyn("#c8cbcf", "#4a4d52")
    static let head = dyn("#f5f6f7", "#292a2d")
    static let accent = dyn("#0f9d58", "#0f9d58")
    static let mark = dyn("#ffd54f", "#ffd54f")
    static let ok = dyn("#1e8e3e", "#34a853")
    static let warn = dyn("#e37400", "#f29900")
    static let error = dyn("#d93025", "#f28b82")
    static let zebra = dyn("#fafbfc", "#232427")

    static let rowHeight: CGFloat = 22
    static let statusHeight: CGFloat = 22
    static let colDefaultWidth: CGFloat = 120
    static let colMinWidth: CGFloat = 44
    static let colMaxWidth: CGFloat = 460
    static let cellPadX: CGFloat = 8

    static func dyn(_ light: String, _ dark: String) -> NSColor {
        NSColor(name: nil) { ap in
            ap.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? hex(dark) : hex(light)
        }
    }

    static func hex(_ s: String) -> NSColor {
        let h = s.hasPrefix("#") ? String(s.dropFirst()) : s
        let v = UInt64(h, radix: 16) ?? 0
        return NSColor(srgbRed: CGFloat(v >> 16 & 0xff) / 255, green: CGFloat(v >> 8 & 0xff) / 255,
                       blue: CGFloat(v & 0xff) / 255, alpha: 1)
    }
}

extension Color {
    static let gdAccent = Color(nsColor: Token.accent)
    static let gdDim = Color(nsColor: Token.dim)
    static let gdHead = Color(nsColor: Token.head)
    static let gdRule = Color(nsColor: Token.rule)
    static let gdPage = Color(nsColor: Token.page)
    static let gdOK = Color(nsColor: Token.ok)
    static let gdWarn = Color(nsColor: Token.warn)
    static let gdError = Color(nsColor: Token.error)
}

/// A rounded count, as sqlswift's navigator shows them.
struct Pill: View {
    var text: String
    var tint: Color = .gdDim
    var body: some View {
        Text(text)
            .font(.system(size: 10, weight: .semibold).monospacedDigit())
            .padding(.horizontal, 6).padding(.vertical, 1)
            .background(Capsule().fill(tint.opacity(0.15)))
            .foregroundStyle(tint)
    }
}

/// sqlswift's uppercase section header.
struct SectionHeader: View {
    var title: String
    var body: some View {
        Text(title.uppercased())
            .font(.system(size: 10, weight: .semibold))
            .foregroundStyle(Color.gdDim)
            .tracking(0.6)
    }
}

/// The timing badge of sqlswift's status bar: green when fast, amber when slow.
struct TimingBadge: View {
    var ms: Int64?
    var body: some View {
        if let ms {
            Text(ms < 1000 ? "\(ms) ms" : String(format: "%.2f s", Double(ms) / 1000))
                .font(.system(size: 10, weight: .semibold).monospacedDigit())
                .padding(.horizontal, 5).padding(.vertical, 1)
                .background(RoundedRectangle(cornerRadius: 3).fill((ms < 250 ? Color.gdOK : Color.gdWarn).opacity(0.18)))
                .foregroundStyle(ms < 250 ? Color.gdOK : Color.gdWarn)
        }
    }
}

enum Logo {
    /// godeep's logo for the menu bar: the app icon, small. Shipped in the
    /// bundle's Resources (or found in the checkout when run from .build).
    @MainActor static let image: NSImage? = {
        let names = ["menubar.png", "icon-192.png"]
        for n in names {
            if let url = Bundle.main.resourceURL?.appendingPathComponent(n), let img = NSImage(contentsOf: url) { return img }
        }
        var dir = URL(fileURLWithPath: CommandLine.arguments[0]).resolvingSymlinksInPath().deletingLastPathComponent()
        for _ in 0..<6 {
            if let img = NSImage(contentsOf: dir.appendingPathComponent("assets/logo/icon-192.png")) { return img }
            dir = dir.deletingLastPathComponent()
        }
        return nil
    }()
}
