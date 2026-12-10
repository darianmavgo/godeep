// GoDeepView: shows one of godeep's views. godeep sends it as SwiftUI
// code (ui.view, format "swiftui"; kernel/views/<view>.swiftui), once
// whole and then as patches to nodes by .id; ViewDoc (GoDeepKit) keeps the
// tree and DocView draws it with real SwiftUI views. What the person does
// goes back with ui.input by id. Nothing here knows what a view means.

import GoDeepKit
import SwiftUI

@MainActor
final class GoDeepViewModel: ObservableObject {
    @Published var root: ViewNode?
    @Published var error = ""
    /// What is typed in each TextField, by id: the UI's own input until it
    /// is sent, never kept.
    @Published var texts: [String: String] = [:]

    let view: String
    private let client: HostIPCClient
    private var task: Task<Void, Never>?

    init(client: HostIPCClient, view: String) {
        self.client = client
        self.view = view
    }

    func open() {
        task?.cancel()
        let c = client, v = view
        task = Task { [weak self] in
            guard let st = try? c.open("ui.view", UIViewParams(view: v)) else {
                await MainActor.run { self?.error = "could not open ui.view" }
                return
            }
            for await f in st.events.protobuf(UIViewFrame.self, message: "UIViewFrame") {
                if Task.isCancelled { st.cancel(); return }
                let inStep = await MainActor.run { self?.apply(f) ?? true }
                if !inStep {
                    st.cancel()
                    await MainActor.run { self?.open() } // start again from a whole document
                    return
                }
            }
        }
    }

    func close() {
        task?.cancel()
        task = nil
    }

    private func apply(_ f: UIViewFrame) -> Bool {
        if let e = f.error, !e.isEmpty {
            error = e
            return true
        }
        if f.full == true {
            do {
                root = try ViewDoc.parse(f.markup ?? "")
                error = ""
            } catch {
                self.error = "\(error)"
            }
            return true
        }
        guard var r = root else { return false }
        guard ViewDoc.apply(f.patches ?? [], to: &r) else { return false }
        root = r
        return true
    }

    /// A click carries the view's text fields as {id: text}, so godeep
    /// reads a form without a round trip.
    func input(_ id: String, _ event: String, _ value: String? = nil) {
        let v: String
        if let value { v = value } else {
            let data = (try? JSONSerialization.data(withJSONObject: texts, options: [.sortedKeys])) ?? Data("{}".utf8)
            v = String(decoding: data, as: UTF8.self)
        }
        let c = client, params = UIInputParams(view: view, id: id, event: event, value: v)
        Task { [weak self] in
            do {
                _ = try await c.call("ui.input", params, as: UIInputResult.self) // the note comes back in the view
                await MainActor.run { self?.error = "" }
            } catch {
                await MainActor.run { self?.error = "\(error)" }
            }
        }
    }
}

struct GoDeepView: View {
    @StateObject private var model: GoDeepViewModel

    init(client: HostIPCClient, view: String) {
        _model = StateObject(wrappedValue: GoDeepViewModel(client: client, view: view))
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                if let root = model.root {
                    DocView(node: root, model: model)
                }
                if !model.error.isEmpty {
                    Text(model.error).foregroundStyle(.red).padding()
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .onAppear { model.open() }
        .onDisappear { model.close() }
    }
}

/// Draws one node and its children; unknown views and modifiers are
/// shown or skipped, never guessed at.
struct DocView: View {
    let node: ViewNode
    @ObservedObject var model: GoDeepViewModel

    var body: some View {
        modified(base)
    }

    private var title: String { node.first?.string ?? "" }

    @ViewBuilder private var children: some View {
        ForEach(node.children) { DocView(node: $0, model: model) }
    }

    private var hAlign: HorizontalAlignment {
        switch node.arg("alignment")?.member {
        case "leading": return .leading
        case "trailing": return .trailing
        default: return .center
        }
    }

    private var vAlign: VerticalAlignment {
        switch node.arg("alignment")?.member {
        case "top": return .top
        case "bottom": return .bottom
        default: return .center
        }
    }

    private var spacing: CGFloat? { node.arg("spacing")?.number.map { CGFloat($0) } }

    @ViewBuilder private var base: some View {
        switch node.kind {
        case "VStack": VStack(alignment: hAlign, spacing: spacing) { children }
        case "HStack": HStack(alignment: vAlign, spacing: spacing) { children }
        case "ZStack": ZStack { children }
        case "Text": Text(title)
        case "Spacer": Spacer()
        case "Divider": Divider()
        case "Image": Image(systemName: node.arg("systemName")?.string ?? "questionmark")
        case "Button":
            Button(title) { if let k = node.key { model.input(k, "click") } }
        case "TextField":
            if let k = node.key {
                TextField(title, text: Binding(
                    get: { model.texts[k] ?? node.arg("text")?.string ?? "" },
                    set: { model.texts[k] = $0 }))
                    .onSubmit { model.input(k, "submit", model.texts[k] ?? "") }
            } else {
                Text(title)
            }
        case "Toggle":
            Toggle(title, isOn: Binding(
                get: { node.arg("isOn")?.bool ?? false },
                set: { on in if let k = node.key { model.input(k, "change", on ? "true" : "false") } }))
        default:
            Text("[\(node.kind)]").foregroundStyle(.red)
        }
    }

    private func modified(_ v: some View) -> AnyView {
        var out = AnyView(v)
        for m in node.modifiers {
            out = apply(m, to: out)
        }
        return out
    }

    private func font(_ name: String?) -> Font {
        switch name {
        case "largeTitle": return .largeTitle
        case "title": return .title
        case "title2": return .title2
        case "title3": return .title3
        case "headline": return .headline
        case "subheadline": return .subheadline
        case "caption": return .caption
        case "footnote": return .footnote
        default: return .body
        }
    }

    private func apply(_ m: ViewMod, to v: AnyView) -> AnyView {
        let a = m.args.first
        switch m.name {
        case "font": return AnyView(v.font(font(a?.member)))
        case "bold": return AnyView(v.bold())
        case "italic": return AnyView(v.italic())
        case "foregroundStyle":
            switch a?.member {
            case "secondary": return AnyView(v.foregroundStyle(.secondary))
            case "red": return AnyView(v.foregroundStyle(.red))
            case "green": return AnyView(v.foregroundStyle(.green))
            default: return v
            }
        case "padding":
            if let n = a?.number { return AnyView(v.padding(CGFloat(n))) }
            return AnyView(v.padding())
        case "frame":
            let w = m.args.first { $0.label == "width" }?.number
            let h = m.args.first { $0.label == "height" }?.number
            return AnyView(v.frame(width: w.map { CGFloat($0) }, height: h.map { CGFloat($0) }))
        case "disabled": return AnyView(v.disabled(a?.bool ?? false))
        case "opacity": return AnyView(v.opacity(a?.number ?? 1))
        default: return v // unknown modifiers are skipped
        }
    }
}
