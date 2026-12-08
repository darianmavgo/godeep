import SwiftUI
import UIKit

/// sqlswift's design tokens adapted for UIKit/SwiftUI dynamic light & dark mode,
/// keeping the same visual identity across macOS and iOS.
enum Token {
    static let page = dyn("#ffffff", "#202124")
    static let ground = dyn("#f2f3f5", "#16171a")
    static let ink = dyn("#202124", "#e8eaed")
    static let dim = dyn("#5f6368", "#9aa0a6")
    static let rule = dyn("#e3e5e8", "#35373b")
    static let head = dyn("#f5f6f7", "#292a2d")
    static let accent = dyn("#0f9d58", "#0f9d58")
    static let ok = dyn("#1e8e3e", "#34a853")
    static let warn = dyn("#e37400", "#f29900")
    static let error = dyn("#d93025", "#f28b82")

    static func dyn(_ light: String, _ dark: String) -> UIColor {
        UIColor { traits in
            traits.userInterfaceStyle == .dark ? hex(dark) : hex(light)
        }
    }

    static func hex(_ s: String) -> UIColor {
        let h = s.hasPrefix("#") ? String(s.dropFirst()) : s
        let v = UInt64(h, radix: 16) ?? 0
        return UIColor(
            red: CGFloat((v >> 16) & 0xff) / 255,
            green: CGFloat((v >> 8) & 0xff) / 255,
            blue: CGFloat(v & 0xff) / 255,
            alpha: 1
        )
    }
}

extension Color {
    static let gdAccent = Color(uiColor: Token.accent)
    static let gdDim = Color(uiColor: Token.dim)
    static let gdHead = Color(uiColor: Token.head)
    static let gdRule = Color(uiColor: Token.rule)
    static let gdPage = Color(uiColor: Token.page)
    static let gdGround = Color(uiColor: Token.ground)
    static let gdInk = Color(uiColor: Token.ink)
    static let gdOK = Color(uiColor: Token.ok)
    static let gdWarn = Color(uiColor: Token.warn)
    static let gdError = Color(uiColor: Token.error)
}

struct Pill: View {
    var text: String
    var tint: Color = .gdDim

    var body: some View {
        Text(text)
            .font(.system(size: 11, weight: .semibold).monospacedDigit())
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(Capsule().fill(tint.opacity(0.15)))
            .foregroundStyle(tint)
    }
}

struct SectionHeader: View {
    var title: String

    var body: some View {
        Text(title.uppercased())
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(Color.gdDim)
            .tracking(0.6)
    }
}

struct TimingBadge: View {
    var ms: Int64?

    var body: some View {
        if let ms {
            Text(ms < 1000 ? "\(ms) ms" : String(format: "%.2f s", Double(ms) / 1000))
                .font(.system(size: 11, weight: .semibold).monospacedDigit())
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(RoundedRectangle(cornerRadius: 4).fill((ms < 250 ? Color.gdOK : Color.gdWarn).opacity(0.18)))
                .foregroundStyle(ms < 250 ? Color.gdOK : Color.gdWarn)
        }
    }
}

struct Sparkline: View {
    var values: [Double]

    var body: some View {
        GeometryReader { geo in
            if let lo = values.min(), let hi = values.max(), values.count > 1 {
                Path { p in
                    for (i, v) in values.enumerated() {
                        let x = geo.size.width * CGFloat(i) / CGFloat(values.count - 1)
                        let y = geo.size.height * (hi > lo ? 1 - CGFloat((v - lo) / (hi - lo)) : 0.5)
                        if i == 0 {
                            p.move(to: CGPoint(x: x, y: y))
                        } else {
                            p.addLine(to: CGPoint(x: x, y: y))
                        }
                    }
                }
                .stroke(Color.gdAccent, lineWidth: 1.5)
            }
        }
    }
}
