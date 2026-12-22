// ViewDoc: godeep's views as SwiftUI code (ui.view, format "swiftui";
// written by godeep's swiftui/template, e.g. kernel/views/focus.swiftui).
// SwiftUI can't load code at run time, so this reads the small subset
// godeep writes into a tree, and GoDeepApp's DocView draws the tree with
// real SwiftUI views. Patches change nodes found by .id("…") in place.
// The grammar is the one swiftui/template's ParseDoc reads (keep them in
// step):
//
//     view  = Name [ "(" args ")" ] [ "{" { view } "}" ] { "." name [ "(" args ")" ] }
//     args  = [ label ":" ] expr { "," [ label ":" ] expr }
//
// No UI here: GoDeepKit stays UI-free (GoDeepChecks tests this).

import Foundation

public struct ViewArg: Equatable, Sendable {
    public var label: String? // nil: unlabeled
    public var value: String  // the argument's source text

    public init(label: String? = nil, value: String) {
        self.label = label
        self.value = value
    }

    /// The value as a string literal ("…" with Swift's escapes).
    public var string: String? { ViewDoc.unquote(value) }
    public var bool: Bool? { value == "true" ? true : value == "false" ? false : nil }
    public var number: Double? { Double(value) }
    public var int: Int? { Int(value) }
    /// ".title" as "title".
    public var member: String? { value.hasPrefix(".") ? String(value.dropFirst()) : nil }
    /// "0...100" as ClosedRange<Double>.
    public var range: ClosedRange<Double>? {
        let parts = value.components(separatedBy: "...")
        guard parts.count == 2,
              let lo = Double(parts[0].trimmingCharacters(in: .whitespaces)),
              let hi = Double(parts[1].trimmingCharacters(in: .whitespaces)),
              lo <= hi else { return nil }
        return lo...hi
    }
    /// "[.red, .blue]" or "[\"a\", \"b\"]" as trimmed element strings.
    public var array: [String]? {
        let t = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.hasPrefix("["), t.hasSuffix("]") else { return nil }
        let inner = String(t.dropFirst().dropLast())
        return ViewDoc.splitTop(Array(inner.utf8))
            .map { ViewDoc.str(ViewDoc.trim($0)) }
            .filter { !$0.isEmpty }
    }
    /// "#RRGGBB" or "#RRGGBBAA" (either raw or inside a string literal).
    public var hexColor: (r: Double, g: Double, b: Double, a: Double)? {
        let raw = string ?? value
        guard raw.hasPrefix("#") else { return nil }
        let hex = String(raw.dropFirst())
        guard hex.count == 6 || hex.count == 8, let v = UInt64(hex, radix: 16) else { return nil }
        if hex.count == 6 {
            return (Double((v >> 16) & 0xFF) / 255.0,
                    Double((v >> 8) & 0xFF) / 255.0,
                    Double(v & 0xFF) / 255.0,
                    1.0)
        }
        return (Double((v >> 24) & 0xFF) / 255.0,
                Double((v >> 16) & 0xFF) / 255.0,
                Double((v >> 8) & 0xFF) / 255.0,
                Double(v & 0xFF) / 255.0)
    }
}

public struct ViewMod: Equatable, Sendable {
    public var name: String
    public var args: [ViewArg]
    public var raw: String // the text between the parentheses

    public init(name: String, args: [ViewArg], raw: String) {
        self.name = name
        self.args = args
        self.raw = raw
    }

    public func arg(_ label: String) -> ViewArg? { args.first { $0.label == label } }
    public var first: ViewArg? { args.first { $0.label == nil } }
}

public struct ViewNode: Equatable, Sendable, Identifiable {
    public var kind: String
    public var key: String? // .id("…")
    public var args: [ViewArg]
    public var modifiers: [ViewMod]
    public var children: [ViewNode]
    /// A stable identity for ForEach: the key, else the place in the tree.
    public var id: String

    public init(kind: String, key: String? = nil, args: [ViewArg] = [], modifiers: [ViewMod] = [], children: [ViewNode] = [], id: String) {
        self.kind = kind
        self.key = key
        self.args = args
        self.modifiers = modifiers
        self.children = children
        self.id = id
    }

    public func arg(_ label: String) -> ViewArg? { args.first { $0.label == label } }
    public var first: ViewArg? { args.first { $0.label == nil } }
    public func argAt(_ index: Int) -> ViewArg? {
        let unlabeled = args.filter { $0.label == nil }
        return index < unlabeled.count ? unlabeled[index] : nil
    }
    public func modifier(_ name: String) -> ViewMod? { modifiers.first { $0.name == name } }

    /// App-lifecycle scene/system kinds materialized by DynamicAppHost.
    public static let appSceneKinds: Set<String> = [
        "App", "Window", "WindowGroup", "Panel", "Settings",
        "MenuBarExtra", "Commands", "CommandMenu",
        "Alert", "OpenPanel", "SavePanel", "DockBadge",
    ]
    public var isAppScene: Bool { Self.appSceneKinds.contains(kind) }

    /// The patch property names swiftui/template uses: "_0", "_1", … for
    /// unlabeled arguments, the label for the others, ".name" for modifiers.
    mutating func set(_ prop: String, _ value: String) -> Bool {
        if prop.hasPrefix(".") {
            let name = String(prop.dropFirst())
            guard let i = modifiers.firstIndex(where: { $0.name == name }) else { return false }
            guard let args = try? ViewDoc.parseArgs(value) else { return false }
            modifiers[i] = ViewMod(name: name, args: args, raw: value)
            return true
        }
        var unlabeled = 0
        for i in args.indices {
            let name: String
            if let l = args[i].label { name = l } else { name = "_\(unlabeled)"; unlabeled += 1 }
            if name == prop {
                args[i].value = value
                return true
            }
        }
        return false
    }
}

public enum ViewDocError: Error, CustomStringConvertible {
    case syntax(String)
    public var description: String { if case .syntax(let m) = self { return "swiftui: " + m }; return "swiftui" }
}

public enum ViewDoc {
    public static func decodeFrame(_ data: Data) throws -> UIViewFrame {
        guard let json = Proto.messageJSON("UIViewFrame", data, top: true) else {
            throw ViewDocError.syntax("failed to decode UIViewFrame protobuf (\(data.count) bytes)")
        }
        return try JSONDecoder().decode(UIViewFrame.self, from: json)
    }

    public static func parse(_ src: String) throws -> ViewNode {
        var p = Parser(src: Array(src.utf8))
        p.skip()
        let root = try p.view(path: "0")
        p.skip()
        if p.i != p.src.count { throw ViewDocError.syntax("text after the root view") }
        return root
    }

    /// Applies patches to root; false means the tree is out of step (ask
    /// for a whole document again).
    public static func apply(_ patches: [UIPatch], to root: inout ViewNode) -> Bool {
        for p in patches {
            let ok: Bool
            switch p.op {
            case "set":
                ok = update(&root, p.id) { $0.set(p.prop ?? "", p.value ?? "") }
            case "replace":
                guard let markup = p.markup, var made = try? parse(markup) else { return false }
                ok = update(&root, p.id) { n in
                    made.id = n.id
                    n = made
                    return true
                }
            default:
                ok = false
            }
            if !ok { return false }
        }
        return true
    }

    static func update(_ n: inout ViewNode, _ key: String, _ fn: (inout ViewNode) -> Bool) -> Bool {
        if n.key == key { return fn(&n) }
        for i in n.children.indices where update(&n.children[i], key, fn) { return true }
        return false
    }

    /// Reads a string literal swiftui/template writes; nil for anything
    /// else (an interpolation included).
    public static func unquote(_ lit: String) -> String? {
        let b = Array(lit.unicodeScalars)
        guard b.count >= 2, b.first == "\"", b.last == "\"" else { return nil }
        var out = String.UnicodeScalarView()
        var i = 1
        while i < b.count - 1 {
            let c = b[i]
            if c == "\"" { return nil }
            if c != "\\" { out.append(c); i += 1; continue }
            i += 1
            guard i < b.count - 1 else { return nil }
            switch b[i] {
            case "\\", "\"", "'": out.append(b[i])
            case "n": out.append("\n")
            case "r": out.append("\r")
            case "t": out.append("\t")
            case "0": out.append("\0")
            case "u":
                guard i + 1 < b.count - 1, b[i + 1] == "{", let close = b[(i + 1)...].firstIndex(of: "}") else { return nil }
                let hex = String(String.UnicodeScalarView(b[(i + 2)..<close]))
                guard let v = UInt32(hex, radix: 16), let s = Unicode.Scalar(v) else { return nil }
                out.append(s)
                i = close
            default: return nil
            }
            i += 1
        }
        return String(out)
    }

    static func parseArgs(_ inner: String) throws -> [ViewArg] {
        var out: [ViewArg] = []
        for part in splitTop(Array(inner.utf8)) {
            let t = trim(part)
            if t.isEmpty { continue }
            if let k = topColon(t), isLabel(trim(Array(t[..<k]))) {
                out.append(ViewArg(label: str(trim(Array(t[..<k]))), value: str(trim(Array(t[(k + 1)...])))))
            } else {
                out.append(ViewArg(label: nil, value: str(t)))
            }
        }
        return out
    }

    // MARK: lexing helpers on UTF-8 bytes

    static func str(_ b: [UInt8]) -> String { String(decoding: b, as: UTF8.self) }

    static func trim(_ b: [UInt8]) -> [UInt8] {
        var s = 0, e = b.count
        while s < e, isSpace(b[s]) { s += 1 }
        while e > s, isSpace(b[e - 1]) { e -= 1 }
        return Array(b[s..<e])
    }

    static func isSpace(_ c: UInt8) -> Bool { c == 32 || c == 9 || c == 10 || c == 13 }

    static func isIdent(_ c: UInt8) -> Bool {
        c == UInt8(ascii: "_") || (c >= 97 && c <= 122) || (c >= 65 && c <= 90) || (c >= 48 && c <= 57)
    }

    static func isLabel(_ b: [UInt8]) -> Bool { !b.isEmpty && b.allSatisfy(isIdent) }

    static func splitTop(_ s: [UInt8]) -> [[UInt8]] {
        var out: [[UInt8]] = []
        var depth = 0, last = 0, i = 0
        while i < s.count {
            switch s[i] {
            case UInt8(ascii: "\""):
                i += 1
                while i < s.count, s[i] != UInt8(ascii: "\"") {
                    if s[i] == UInt8(ascii: "\\") { i += 1 }
                    i += 1
                }
            case UInt8(ascii: "("), UInt8(ascii: "["), UInt8(ascii: "{"): depth += 1
            case UInt8(ascii: ")"), UInt8(ascii: "]"), UInt8(ascii: "}"): depth -= 1
            case UInt8(ascii: ","):
                if depth == 0 {
                    out.append(Array(s[last..<i]))
                    last = i + 1
                }
            default: break
            }
            i += 1
        }
        out.append(Array(s[min(last, s.count)...]))
        return out
    }

    static func topColon(_ s: [UInt8]) -> Int? {
        var depth = 0
        for (i, c) in s.enumerated() {
            switch c {
            case UInt8(ascii: "\""): return nil
            case UInt8(ascii: "("), UInt8(ascii: "["), UInt8(ascii: "{"): depth += 1
            case UInt8(ascii: ")"), UInt8(ascii: "]"), UInt8(ascii: "}"): depth -= 1
            case UInt8(ascii: ":"): if depth == 0 { return i }
            default: break
            }
        }
        return nil
    }

    struct Parser {
        let src: [UInt8]
        var i = 0

        func peek(_ c: Character) -> Bool { i < src.count && src[i] == c.asciiValue! }

        mutating func skip() {
            while i < src.count {
                let c = src[i]
                if ViewDoc.isSpace(c) || c == UInt8(ascii: ";") { i += 1; continue }
                if c == UInt8(ascii: "/"), i + 1 < src.count, src[i + 1] == UInt8(ascii: "/") {
                    while i < src.count, src[i] != 10 { i += 1 }
                    continue
                }
                if c == UInt8(ascii: "/"), i + 1 < src.count, src[i + 1] == UInt8(ascii: "*") {
                    i += 2
                    while i + 1 < src.count, !(src[i] == UInt8(ascii: "*") && src[i + 1] == UInt8(ascii: "/")) { i += 1 }
                    i = min(i + 2, src.count)
                    continue
                }
                return
            }
        }

        mutating func ident() -> String {
            let s = i
            while i < src.count, ViewDoc.isIdent(src[i]) { i += 1 }
            return ViewDoc.str(Array(src[s..<i]))
        }

        mutating func blanks() { while i < src.count, src[i] == 32 || src[i] == 9 { i += 1 } }

        /// A modifier may start on the next line.
        mutating func spacesBeforeDot() {
            var j = i
            while j < src.count, ViewDoc.isSpace(src[j]) { j += 1 }
            if j < src.count, src[j] == UInt8(ascii: ".") { i = j }
        }

        /// Passes a bracketed group from its opening bracket; returns the
        /// text inside it.
        mutating func balanced() throws -> String {
            let open = i
            var depth = 0
            while i < src.count {
                switch src[i] {
                case UInt8(ascii: "\""):
                    i += 1
                    while i < src.count, src[i] != UInt8(ascii: "\"") {
                        if src[i] == UInt8(ascii: "\\") { i += 1 }
                        i += 1
                    }
                case UInt8(ascii: "("), UInt8(ascii: "["), UInt8(ascii: "{"): depth += 1
                case UInt8(ascii: ")"), UInt8(ascii: "]"), UInt8(ascii: "}"):
                    depth -= 1
                    if depth == 0 {
                        i += 1
                        return ViewDoc.str(Array(src[(open + 1)..<(i - 1)]))
                    }
                default: break
                }
                i += 1
            }
            throw ViewDocError.syntax("unclosed bracket")
        }

        mutating func view(path: String) throws -> ViewNode {
            let name = ident()
            guard let f = name.unicodeScalars.first, f.properties.isUppercase else {
                throw ViewDocError.syntax("expected a view name at byte \(i)")
            }
            var n = ViewNode(kind: name, key: nil, args: [], modifiers: [], children: [], id: path)
            if peek("(") { n.args = try ViewDoc.parseArgs(try balanced()) }
            blanks()
            if peek("{") {
                i += 1
                while true {
                    skip()
                    guard i < src.count else { throw ViewDocError.syntax("\(name)'s children are not closed") }
                    if peek("}") { i += 1; break }
                    n.children.append(try view(path: path + "." + String(n.children.count)))
                }
            }
            while true {
                spacesBeforeDot()
                guard peek(".") else { break }
                i += 1
                let mod = ident()
                guard !mod.isEmpty else { throw ViewDocError.syntax("expected a modifier after .") }
                var raw = ""
                if peek("(") { raw = try balanced().trimmingCharacters(in: .whitespacesAndNewlines) }
                if mod == "id", let key = ViewDoc.unquote(raw) {
                    n.key = key
                    n.id = key
                    continue
                }
                n.modifiers.append(ViewMod(name: mod, args: try ViewDoc.parseArgs(raw), raw: raw))
            }
            return n
        }
    }
}
