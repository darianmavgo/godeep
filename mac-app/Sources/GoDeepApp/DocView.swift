// GoDeepView: shows one of godeep's views. godeep sends it as SwiftUI
// code (ui.view, format "swiftui"; kernel/views/<view>.swiftui), once
// whole and then as patches to nodes by .id; ViewDoc (GoDeepKit) keeps the
// tree and DocView draws it with real SwiftUI views. What the person does
// goes back with ui.input by id. Nothing here knows what a view means.
//
// Dynamic App Lifecycle nodes (App, Window, WindowGroup, Panel, Settings,
// MenuBarExtra, Commands, CommandMenu, Alert, OpenPanel, SavePanel,
// DockBadge) are synchronized to DynamicAppHost so Go can spawn and control
// native macOS scenes after GoDeep.app is compiled.

import AppKit
import GoDeepKit
import SwiftUI

@MainActor
final class GoDeepViewModel: ObservableObject {
    @Published var root: ViewNode?
    @Published var error = ""
    /// Ephemeral local input state while typing/dragging, never persisted.
    @Published var texts: [String: String] = [:]
    @Published var doubles: [String: Double] = [:]
    @Published var selections: [String: String] = [:]
    @Published var dates: [String: Date] = [:]
    @Published var colors: [String: Color] = [:]
    @Published var expanded: [String: Bool] = [:]

    let view: String
    let appHost = DynamicAppHost()
    private let client: HostIPCClient
    private var task: Task<Void, Never>?
    private var sysEvents: Set<String> = []

    init(client: HostIPCClient, view: String) {
        self.client = client
        self.view = view
    }

    func emitSys(_ name: String, _ value: String) {
        guard sysEvents.contains(name.lowercased()) else { return }
        input("$sys", "sys." + name, value)
    }

    private func updateSysSubscriptions() {
        sysEvents.removeAll()
        guard let raw = root?.modifier("accessibilityIdentifier")?.args.first?.string,
              raw.lowercased().hasPrefix("sys:") else { return }
        for part in raw.dropFirst(4).split(separator: ",") {
            let trimmed = part.trimmingCharacters(in: .whitespaces).lowercased()
            if !trimmed.isEmpty { sysEvents.insert(trimmed) }
        }
    }

    func open() {
        task?.cancel()
        let c = client, v = view
        task = Task { [weak self] in
            let st: IPCStream
            do {
                st = try c.open("ui.view", UIViewParams(view: v))
            } catch {
                await MainActor.run { self?.error = "open ui.view(\(v)): \(error)" }
                return
            }
            for await ev in st.events {
                if Task.isCancelled { st.cancel(); return }
                switch ev {
                case .data(let d):
                    let f: UIViewFrame
                    do {
                        f = try ViewDoc.decodeFrame(d)
                    } catch {
                        await MainActor.run { self?.error = "ui.view(\(v)): \(error)" }
                        continue
                    }
                    let inStep = await MainActor.run { self?.apply(f) ?? true }
                    if !inStep {
                        st.cancel()
                        await MainActor.run { self?.open() }
                        return
                    }
                case .response(let resp):
                    if !resp.ok {
                        await MainActor.run { self?.error = "ui.view(\(v)): \(resp.error.isEmpty ? "rejected" : resp.error)" }
                        return
                    }
                case .closed:
                    await MainActor.run {
                        if self?.root == nil && (self?.error.isEmpty ?? true) {
                            self?.error = "ui.view(\(v)): stream closed before first frame"
                        }
                    }
                    return
                }
            }
        }
    }

    func close() {
        task?.cancel()
        task = nil
        appHost.teardown()
    }

    private func apply(_ f: UIViewFrame) -> Bool {
        if let e = f.error, !e.isEmpty {
            error = e
            return true
        }
        if f.full == true {
            do {
                let parsed = try ViewDoc.parse(f.markup ?? "")
                root = parsed
                updateSysSubscriptions()
                appHost.sync(root: parsed, model: self)
                error = ""
            } catch {
                self.error = "\(error)"
            }
            return true
        }
        guard var r = root else { return false }
        guard ViewDoc.apply(f.patches ?? [], to: &r) else { return false }
        root = r
        appHost.sync(root: r, model: self)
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
                _ = try await c.call("ui.input", params, as: UIInputResult.self)
                await MainActor.run { self?.error = "" }
            } catch {
                await MainActor.run { self?.error = "\(error)" }
            }
        }
    }
}

struct GoDeepView: View {
    @ObservedObject var model: GoDeepViewModel

    init(model: GoDeepViewModel) {
        self.model = model
    }

    init(client: HostIPCClient, view: String) {
        self.model = GoDeepViewModel(client: client, view: view)
    }

    var body: some View {
        Group {
            if let root = model.root {
                if root.kind == "TabView" || root.kind == "NavigationSplitView" || root.kind == "HSplitView" || root.kind == "VSplitView" || root.kind == "App" {
                    DocView(node: root, model: model)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 0) {
                            DocView(node: root, model: model)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            } else if model.error.isEmpty {
                VStack(spacing: 10) {
                    ProgressView()
                    Text("Loading \(model.view)…")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            if !model.error.isEmpty {
                Text(model.error).foregroundStyle(.red).padding()
            }
        }
        .onAppear { model.open() }
        .onDisappear { model.close() }
    }
}

/// Draws one node and its children with real SwiftUI views and modifiers.
/// Unknown views are shown in red; unknown modifiers are skipped.
struct DocView: View {
    let node: ViewNode
    @ObservedObject var model: GoDeepViewModel

    var body: some View {
        modified(base)
    }

    private var title: String { node.first?.string ?? "" }

    @ViewBuilder private var children: some View {
        ForEach(node.children.filter { !$0.isAppScene }) { DocView(node: $0, model: model) }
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
        case "firstTextBaseline": return .firstTextBaseline
        case "lastTextBaseline": return .lastTextBaseline
        default: return .center
        }
    }

    private var zAlign: Alignment {
        Self.alignment(node.arg("alignment")?.member)
    }

    private var spacing: CGFloat? { node.arg("spacing")?.number.map { CGFloat($0) } }

    @ViewBuilder private var base: some View {
        switch node.kind {
        // MARK: App Lifecycle (rendered inline as primary content or EmptyView; managed by DynamicAppHost)
        case "App":
            if let primary = node.children.first(where: { !$0.isAppScene }) {
                DocView(node: primary, model: model)
            } else {
                EmptyView()
            }
        case "Window", "WindowGroup", "Panel", "Settings",
             "MenuBarExtra", "Commands", "CommandMenu",
             "Alert", "OpenPanel", "SavePanel", "DockBadge":
            EmptyView()

        // MARK: Layout & Containers
        case "VStack": VStack(alignment: hAlign, spacing: spacing) { children }
        case "HStack": HStack(alignment: vAlign, spacing: spacing) { children }
        case "ZStack": ZStack(alignment: zAlign) { children }
        case "LazyVStack": LazyVStack(alignment: hAlign, spacing: spacing) { children }
        case "LazyHStack": LazyHStack(alignment: vAlign, spacing: spacing) { children }
        case "LazyVGrid":
            let cols = max(1, node.arg("columns")?.int ?? 3)
            let gridItems = Array(repeating: GridItem(.flexible(), spacing: spacing), count: cols)
            LazyVGrid(columns: gridItems, alignment: hAlign, spacing: spacing) { children }
        case "LazyHGrid":
            let rows = max(1, node.arg("rows")?.int ?? 2)
            let gridItems = Array(repeating: GridItem(.flexible(), spacing: spacing), count: rows)
            LazyHGrid(rows: gridItems, alignment: vAlign, spacing: spacing) { children }
        case "Grid":
            Grid(alignment: zAlign, horizontalSpacing: node.arg("horizontalSpacing")?.number.map { CGFloat($0) } ?? spacing,
                 verticalSpacing: node.arg("verticalSpacing")?.number.map { CGFloat($0) } ?? spacing) { children }
        case "GridRow":
            GridRow(alignment: node.arg("alignment") != nil ? vAlign : nil) { children }
        case "ScrollView":
            let axes: Axis.Set = {
                switch node.first?.member ?? node.arg("axes")?.member {
                case "horizontal": return .horizontal
                case "both": return [.horizontal, .vertical]
                default: return .vertical
                }
            }()
            ScrollView(axes, showsIndicators: node.arg("showsIndicators")?.bool ?? true) { children }
        case "List":
            List { children }
        case "Form":
            Form { children }
        case "Section":
            if let header = node.first?.string ?? node.arg("header")?.string {
                Section(header) { children }
            } else {
                Section { children }
            }
        case "Group":
            Group { children }
        case "GroupBox":
            if !title.isEmpty {
                GroupBox(title) { children }
            } else {
                GroupBox { children }
            }
        case "LabeledContent":
            if let val = node.arg("value")?.string ?? node.argAt(1)?.string {
                LabeledContent(title, value: val)
            } else {
                LabeledContent(title) { children }
            }
        case "ControlGroup":
            if !title.isEmpty {
                ControlGroup(title) { children }
            } else {
                ControlGroup { children }
            }
        case "DisclosureGroup":
            let key = node.key ?? node.id
            let isExp = Binding<Bool>(
                get: { model.expanded[key] ?? node.arg("isExpanded")?.bool ?? false },
                set: { v in
                    model.expanded[key] = v
                    if let k = node.key { model.input(k, "change", v ? "true" : "false") }
                }
            )
            DisclosureGroup(title, isExpanded: isExp) { children }
        case "TabView":
            if let k = node.key {
                let sel = Binding<String>(
                    get: { model.selections[k] ?? node.arg("selection")?.string ?? "" },
                    set: { v in
                        model.selections[k] = v
                        model.input(k, "change", v)
                    }
                )
                TabView(selection: sel) { children }
            } else {
                TabView { children }
            }
        case "NavigationStack":
            NavigationStack { children }
        case "NavigationSplitView":
            let vis = node.children.filter { !$0.isAppScene }
            if vis.count >= 2 {
                NavigationSplitView {
                    DocView(node: vis[0], model: model)
                } detail: {
                    DocView(node: vis[1], model: model)
                }
            } else {
                NavigationSplitView { children } detail: { EmptyView() }
            }
        case "HSplitView":
            HSplitView { children }
        case "VSplitView":
            VSplitView { children }
        case "ViewThatFits":
            ViewThatFits { children }
        case "Spacer":
            Spacer(minLength: node.arg("minLength")?.number.map { CGFloat($0) })
        case "Divider":
            Divider()
        case "EmptyView":
            EmptyView()
        case "Color":
            Self.parseColor(node.first?.value) ?? Color.clear

        // MARK: Text, Media & Display
        case "Text":
            Text(title)
        case "Label":
            Label(title, systemImage: node.arg("systemImage")?.string ?? "star")
        case "Image":
            if let sys = node.arg("systemName")?.string {
                Image(systemName: sys)
            } else if let name = node.first?.string {
                Image(name)
            } else {
                Image(systemName: "questionmark")
            }
        case "AsyncImage":
            if let urlStr = node.arg("url")?.string ?? node.first?.string, let url = URL(string: urlStr) {
                AsyncImage(url: url) { phase in
                    switch phase {
                    case .success(let img): img.resizable().aspectRatio(contentMode: .fit)
                    case .failure: Image(systemName: "photo.badge.exclamationmark").foregroundStyle(.secondary)
                    case .empty: ProgressView()
                    @unknown default: EmptyView()
                    }
                }
            } else {
                Image(systemName: "photo")
            }
        case "Link":
            if let dest = node.arg("destination")?.string ?? node.argAt(1)?.string, let url = URL(string: dest) {
                Link(title.isEmpty ? dest : title, destination: url)
            } else {
                Text(title)
            }
        case "ProgressView":
            if let val = node.arg("value")?.number {
                let total = node.arg("total")?.number ?? 1.0
                if !title.isEmpty {
                    ProgressView(title, value: min(max(val, 0), total), total: total)
                } else {
                    ProgressView(value: min(max(val, 0), total), total: total)
                }
            } else if !title.isEmpty {
                ProgressView(title)
            } else {
                ProgressView()
            }
        case "Gauge":
            let val = node.arg("value")?.number ?? 0
            let range = node.arg("in")?.range ?? 0...1
            Gauge(value: min(max(val, range.lowerBound), range.upperBound), in: range) {
                Text(title)
            } currentValueLabel: {
                Text(node.arg("current")?.string ?? String(format: "%.0f", val))
            }
        case "ContentUnavailableView":
            let sys = node.arg("systemImage")?.string ?? "tray"
            if let desc = node.arg("description")?.string {
                ContentUnavailableView(title, systemImage: sys, description: Text(desc))
            } else {
                ContentUnavailableView(title, systemImage: sys)
            }

        // MARK: Controls & Inputs
        case "Button":
            let role: ButtonRole? = {
                switch node.arg("role")?.member {
                case "destructive": return .destructive
                case "cancel": return .cancel
                default: return nil
                }
            }()
            if !node.children.isEmpty {
                Button(role: role) {
                    if let k = node.key { model.input(k, "click") }
                } label: {
                    children
                }
            } else if let sys = node.arg("systemImage")?.string {
                Button(title, systemImage: sys, role: role) {
                    if let k = node.key { model.input(k, "click") }
                }
            } else {
                Button(title, role: role) {
                    if let k = node.key { model.input(k, "click") }
                }
            }
        case "Toggle":
            let isOn = Binding<Bool>(
                get: { node.arg("isOn")?.bool ?? false },
                set: { on in if let k = node.key { model.input(k, "change", on ? "true" : "false") } }
            )
            if let sys = node.arg("systemImage")?.string {
                Toggle(title, systemImage: sys, isOn: isOn)
            } else {
                Toggle(title, isOn: isOn)
            }
        case "TextField":
            if let k = node.key {
                TextField(title, text: Binding(
                    get: { model.texts[k] ?? node.arg("text")?.string ?? "" },
                    set: { model.texts[k] = $0 }))
                    .onSubmit { model.input(k, "submit", model.texts[k] ?? "") }
            } else {
                Text(title)
            }
        case "SecureField":
            if let k = node.key {
                SecureField(title, text: Binding(
                    get: { model.texts[k] ?? node.arg("text")?.string ?? "" },
                    set: { model.texts[k] = $0 }))
                    .onSubmit { model.input(k, "submit", model.texts[k] ?? "") }
            } else {
                Text(title)
            }
        case "TextEditor":
            if let k = node.key {
                TextEditor(text: Binding(
                    get: { model.texts[k] ?? node.arg("text")?.string ?? "" },
                    set: {
                        model.texts[k] = $0
                        model.input(k, "change", $0)
                    }))
            } else {
                Text(node.arg("text")?.string ?? "")
            }
        case "Slider":
            let key = node.key ?? node.id
            let range = node.arg("in")?.range ?? 0...100
            let step = node.arg("step")?.number
            let val = Binding<Double>(
                get: { model.doubles[key] ?? node.arg("value")?.number ?? range.lowerBound },
                set: { v in
                    model.doubles[key] = v
                    if let k = node.key { model.input(k, "change", String(format: "%.2f", v)) }
                }
            )
            if let step, step > 0 {
                Slider(value: val, in: range, step: step)
            } else {
                Slider(value: val, in: range)
            }
        case "Stepper":
            let key = node.key ?? node.id
            let range = node.arg("in")?.range ?? 0...100
            let step = node.arg("step")?.number ?? 1
            let val = Binding<Double>(
                get: { model.doubles[key] ?? node.arg("value")?.number ?? range.lowerBound },
                set: { v in
                    model.doubles[key] = v
                    if let k = node.key { model.input(k, "change", String(format: "%.0f", v)) }
                }
            )
            Stepper(title, value: val, in: range, step: step)
        case "Picker":
            let key = node.key ?? node.id
            let sel = Binding<String>(
                get: { model.selections[key] ?? node.arg("selection")?.string ?? "" },
                set: { v in
                    model.selections[key] = v
                    if let k = node.key { model.input(k, "change", v) }
                }
            )
            Picker(title, selection: sel) {
                ForEach(node.children.filter { !$0.isAppScene }) { child in
                    let tagVal = child.modifier("tag")?.first?.string ?? child.first?.string ?? child.id
                    DocView(node: child, model: model).tag(tagVal)
                }
            }
        case "DatePicker":
            let key = node.key ?? node.id
            let dateBinding = Binding<Date>(
                get: {
                    if let d = model.dates[key] { return d }
                    if let s = node.arg("selection")?.string, let d = ISO8601DateFormatter().date(from: s) { return d }
                    return Date()
                },
                set: { d in
                    model.dates[key] = d
                    if let k = node.key { model.input(k, "change", ISO8601DateFormatter().string(from: d)) }
                }
            )
            DatePicker(title, selection: dateBinding, displayedComponents: [.date, .hourAndMinute])
        case "ColorPicker":
            let key = node.key ?? node.id
            let colorBinding = Binding<Color>(
                get: {
                    if let c = model.colors[key] { return c }
                    return Self.parseColor(node.arg("selection")?.value) ?? .accentColor
                },
                set: { c in
                    model.colors[key] = c
                    if let k = node.key { model.input(k, "change", Self.hexString(from: c)) }
                }
            )
            ColorPicker(title, selection: colorBinding)
        case "Menu":
            if let sys = node.arg("systemImage")?.string {
                Menu(title, systemImage: sys) { children }
            } else {
                Menu(title) { children }
            }
        case "ShareLink":
            let item = node.arg("item")?.string ?? title
            ShareLink(item: item)

        // MARK: Shapes & Gradients
        case "Rectangle":
            Rectangle()
        case "RoundedRectangle":
            RoundedRectangle(cornerRadius: CGFloat(node.arg("cornerRadius")?.number ?? 8))
        case "Circle":
            Circle()
        case "Ellipse":
            Ellipse()
        case "Capsule":
            Capsule()
        case "LinearGradient":
            let cols = (node.arg("colors")?.array ?? []).compactMap { Self.parseColor($0) }
            LinearGradient(
                colors: cols.isEmpty ? [.blue, .purple] : cols,
                startPoint: Self.unitPoint(node.arg("startPoint")?.member) ?? .leading,
                endPoint: Self.unitPoint(node.arg("endPoint")?.member) ?? .trailing
            )
        case "RadialGradient":
            let cols = (node.arg("colors")?.array ?? []).compactMap { Self.parseColor($0) }
            RadialGradient(
                colors: cols.isEmpty ? [.blue, .purple] : cols,
                center: Self.unitPoint(node.arg("center")?.member) ?? .center,
                startRadius: CGFloat(node.arg("startRadius")?.number ?? 0),
                endRadius: CGFloat(node.arg("endRadius")?.number ?? 80)
            )
        case "AngularGradient":
            let cols = (node.arg("colors")?.array ?? []).compactMap { Self.parseColor($0) }
            AngularGradient(
                colors: cols.isEmpty ? [.red, .yellow, .green, .blue, .purple, .red] : cols,
                center: Self.unitPoint(node.arg("center")?.member) ?? .center
            )

        default:
            Text("[\(node.kind)]").foregroundStyle(.red)
        }
    }

    // MARK: Modifiers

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
        case "callout": return .callout
        case "caption": return .caption
        case "caption2": return .caption2
        case "footnote": return .footnote
        default: return .body
        }
    }

    private func apply(_ m: ViewMod, to v: AnyView) -> AnyView {
        let a = m.args.first
        switch m.name {
        // Typography
        case "font":
            if let sz = m.arg("size")?.number {
                return AnyView(v.font(.system(size: CGFloat(sz))))
            }
            return AnyView(v.font(font(a?.member)))
        case "fontWeight":
            let w: Font.Weight = {
                switch a?.member {
                case "ultraLight": return .ultraLight
                case "thin": return .thin
                case "light": return .light
                case "medium": return .medium
                case "semibold": return .semibold
                case "bold": return .bold
                case "heavy": return .heavy
                case "black": return .black
                default: return .regular
                }
            }()
            return AnyView(v.fontWeight(w))
        case "fontDesign":
            let d: Font.Design = {
                switch a?.member {
                case "monospaced": return .monospaced
                case "rounded": return .rounded
                case "serif": return .serif
                default: return .default
                }
            }()
            return AnyView(v.fontDesign(d))
        case "monospaced": return AnyView(v.monospaced())
        case "monospacedDigit": return AnyView(v.monospacedDigit())
        case "bold": return AnyView(v.bold())
        case "italic": return AnyView(v.italic())
        case "underline": return AnyView(v.underline(a?.bool ?? true))
        case "strikethrough": return AnyView(v.strikethrough(a?.bool ?? true))
        case "lineLimit": return AnyView(v.lineLimit(a?.int))
        case "multilineTextAlignment":
            let al: TextAlignment = {
                switch a?.member {
                case "center": return .center
                case "trailing": return .trailing
                default: return .leading
                }
            }()
            return AnyView(v.multilineTextAlignment(al))
        case "textSelection":
            if a?.member == "enabled" { return AnyView(v.textSelection(.enabled)) }
            return AnyView(v.textSelection(.disabled))

        // Color & Visual
        case "foregroundStyle", "foregroundColor":
            if let c = Self.parseColor(a?.value) { return AnyView(v.foregroundStyle(c)) }
            if a?.member == "secondary" { return AnyView(v.foregroundStyle(.secondary)) }
            if a?.member == "tertiary" { return AnyView(v.foregroundStyle(.tertiary)) }
            if a?.member == "primary" { return AnyView(v.foregroundStyle(.primary)) }
            return v
        case "tint":
            if let c = Self.parseColor(a?.value) { return AnyView(v.tint(c)) }
            return v
        case "background":
            if let mat = Self.parseMaterial(a?.member) { return AnyView(v.background(mat)) }
            if let c = Self.parseColor(a?.value) { return AnyView(v.background(c)) }
            return v
        case "opacity": return AnyView(v.opacity(a?.number ?? 1))
        case "hidden": return AnyView(v.hidden())
        case "blur": return AnyView(v.blur(radius: CGFloat(m.arg("radius")?.number ?? a?.number ?? 4)))
        case "brightness": return AnyView(v.brightness(a?.number ?? 0))
        case "contrast": return AnyView(v.contrast(a?.number ?? 1))
        case "saturation": return AnyView(v.saturation(a?.number ?? 1))
        case "grayscale": return AnyView(v.grayscale(a?.number ?? 1))

        // Layout & Geometry
        case "padding":
            if let edge = Self.edgeSet(a?.member) {
                if m.args.count >= 2, let n = m.args[1].number {
                    return AnyView(v.padding(edge, CGFloat(n)))
                }
                return AnyView(v.padding(edge))
            }
            if let n = a?.number { return AnyView(v.padding(CGFloat(n))) }
            return AnyView(v.padding())
        case "frame":
            let w = m.arg("width")?.number.map { CGFloat($0) }
            let h = m.arg("height")?.number.map { CGFloat($0) }
            let minW = m.arg("minWidth")?.number.map { CGFloat($0) }
            let maxW = Self.dimension(m.arg("maxWidth"))
            let minH = m.arg("minHeight")?.number.map { CGFloat($0) }
            let maxH = Self.dimension(m.arg("maxHeight"))
            let al = Self.alignment(m.arg("alignment")?.member)
            if minW != nil || maxW != nil || minH != nil || maxH != nil {
                return AnyView(v.frame(minWidth: minW, maxWidth: maxW, minHeight: minH, maxHeight: maxH, alignment: al))
            }
            return AnyView(v.frame(width: w, height: h, alignment: al))
        case "fixedSize": return AnyView(v.fixedSize())
        case "layoutPriority": return AnyView(v.layoutPriority(a?.number ?? 0))
        case "aspectRatio":
            let mode: ContentMode = m.arg("contentMode")?.member == "fill" ? .fill : .fit
            return AnyView(v.aspectRatio(a?.number.map { CGFloat($0) }, contentMode: mode))
        case "offset":
            let x = CGFloat(m.arg("x")?.number ?? 0)
            let y = CGFloat(m.arg("y")?.number ?? 0)
            return AnyView(v.offset(x: x, y: y))
        case "scaleEffect": return AnyView(v.scaleEffect(CGFloat(a?.number ?? 1)))
        case "rotationEffect": return AnyView(v.rotationEffect(.degrees(a?.number ?? 0)))
        case "zIndex": return AnyView(v.zIndex(a?.number ?? 0))
        case "cornerRadius": return AnyView(v.clipShape(RoundedRectangle(cornerRadius: CGFloat(a?.number ?? 8))))
        case "clipShape":
            switch a?.member {
            case "circle": return AnyView(v.clipShape(Circle()))
            case "capsule": return AnyView(v.clipShape(Capsule()))
            case "ellipse": return AnyView(v.clipShape(Ellipse()))
            default: return AnyView(v.clipShape(RoundedRectangle(cornerRadius: 8)))
            }
        case "border":
            let c = Self.parseColor(a?.value) ?? .secondary
            let w = CGFloat(m.arg("width")?.number ?? 1)
            return AnyView(v.border(c, width: w))
        case "shadow":
            let r = CGFloat(m.arg("radius")?.number ?? a?.number ?? 4)
            let x = CGFloat(m.arg("x")?.number ?? 0)
            let y = CGFloat(m.arg("y")?.number ?? 2)
            return AnyView(v.shadow(radius: r, x: x, y: y))

        // Control Styles & Interaction
        case "disabled": return AnyView(v.disabled(a?.bool ?? false))
        case "allowsHitTesting": return AnyView(v.allowsHitTesting(a?.bool ?? true))
        case "labelsHidden": return AnyView(v.labelsHidden())
        case "controlSize":
            switch a?.member {
            case "mini": return AnyView(v.controlSize(.mini))
            case "small": return AnyView(v.controlSize(.small))
            case "large": return AnyView(v.controlSize(.large))
            case "extraLarge": return AnyView(v.controlSize(.extraLarge))
            default: return AnyView(v.controlSize(.regular))
            }
        case "buttonStyle":
            switch a?.member {
            case "borderedProminent": return AnyView(v.buttonStyle(.borderedProminent))
            case "bordered": return AnyView(v.buttonStyle(.bordered))
            case "borderless": return AnyView(v.buttonStyle(.borderless))
            case "plain": return AnyView(v.buttonStyle(.plain))
            case "link": return AnyView(v.buttonStyle(.link))
            default: return AnyView(v.buttonStyle(.automatic))
            }
        case "toggleStyle":
            switch a?.member {
            case "switch": return AnyView(v.toggleStyle(.switch))
            case "checkbox": return AnyView(v.toggleStyle(.checkbox))
            case "button": return AnyView(v.toggleStyle(.button))
            default: return AnyView(v.toggleStyle(.automatic))
            }
        case "pickerStyle":
            switch a?.member {
            case "segmented": return AnyView(v.pickerStyle(.segmented))
            case "menu": return AnyView(v.pickerStyle(.menu))
            case "radioGroup": return AnyView(v.pickerStyle(.radioGroup))
            case "inline": return AnyView(v.pickerStyle(.inline))
            default: return AnyView(v.pickerStyle(.automatic))
            }
        case "textFieldStyle":
            switch a?.member {
            case "roundedBorder": return AnyView(v.textFieldStyle(.roundedBorder))
            case "plain": return AnyView(v.textFieldStyle(.plain))
            case "squareBorder": return AnyView(v.textFieldStyle(.squareBorder))
            default: return AnyView(v.textFieldStyle(.automatic))
            }
        case "progressViewStyle":
            switch a?.member {
            case "linear": return AnyView(v.progressViewStyle(.linear))
            case "circular": return AnyView(v.progressViewStyle(.circular))
            default: return AnyView(v.progressViewStyle(.automatic))
            }
        case "gaugeStyle":
            switch a?.member {
            case "accessoryCircular": return AnyView(v.gaugeStyle(.accessoryCircular))
            case "accessoryCircularCapacity": return AnyView(v.gaugeStyle(.accessoryCircularCapacity))
            case "accessoryLinear": return AnyView(v.gaugeStyle(.accessoryLinear))
            case "accessoryLinearCapacity": return AnyView(v.gaugeStyle(.accessoryLinearCapacity))
            case "linearCapacity": return AnyView(v.gaugeStyle(.linearCapacity))
            default: return AnyView(v.gaugeStyle(.automatic))
            }
        case "listStyle":
            switch a?.member {
            case "inset": return AnyView(v.listStyle(.inset))
            case "bordered": return AnyView(v.listStyle(.bordered))
            case "plain": return AnyView(v.listStyle(.plain))
            case "sidebar": return AnyView(v.listStyle(.sidebar))
            default: return AnyView(v.listStyle(.automatic))
            }
        case "formStyle":
            switch a?.member {
            case "grouped": return AnyView(v.formStyle(.grouped))
            case "columns": return AnyView(v.formStyle(.columns))
            default: return AnyView(v.formStyle(.automatic))
            }

        // Tabs, Badges, Help & Navigation
        case "tabItem":
            let title = a?.string ?? m.arg("title")?.string ?? "Tab"
            let icon = m.arg("systemImage")?.string ?? "square"
            return AnyView(v.tabItem { Label(title, systemImage: icon) })
        case "tag":
            if let s = a?.string { return AnyView(v.tag(s)) }
            return v
        case "badge":
            if let n = a?.int { return AnyView(v.badge(n)) }
            if let s = a?.string { return AnyView(v.badge(s)) }
            return v
        case "help":
            if let s = a?.string { return AnyView(v.help(s)) }
            return v
        case "accessibilityLabel":
            if let s = a?.string { return AnyView(v.accessibilityLabel(s)) }
            return v
        case "navigationTitle":
            if let s = a?.string { return AnyView(v.navigationTitle(s)) }
            return v
        case "navigationSubtitle":
            if let s = a?.string { return AnyView(v.navigationSubtitle(s)) }
            return v

        default: return v // unknown modifiers are skipped
        }
    }

    // MARK: Value Parsers

    static func alignment(_ name: String?) -> Alignment {
        switch name {
        case "leading": return .leading
        case "trailing": return .trailing
        case "top": return .top
        case "bottom": return .bottom
        case "topLeading": return .topLeading
        case "topTrailing": return .topTrailing
        case "bottomLeading": return .bottomLeading
        case "bottomTrailing": return .bottomTrailing
        default: return .center
        }
    }

    static func edgeSet(_ name: String?) -> Edge.Set? {
        switch name {
        case "horizontal": return .horizontal
        case "vertical": return .vertical
        case "top": return .top
        case "bottom": return .bottom
        case "leading": return .leading
        case "trailing": return .trailing
        case "all": return .all
        default: return nil
        }
    }

    static func dimension(_ arg: ViewArg?) -> CGFloat? {
        guard let arg else { return nil }
        if arg.member == "infinity" || arg.value == ".infinity" { return .infinity }
        return arg.number.map { CGFloat($0) }
    }

    static func unitPoint(_ name: String?) -> UnitPoint? {
        switch name {
        case "top": return .top
        case "bottom": return .bottom
        case "leading": return .leading
        case "trailing": return .trailing
        case "topLeading": return .topLeading
        case "topTrailing": return .topTrailing
        case "bottomLeading": return .bottomLeading
        case "bottomTrailing": return .bottomTrailing
        case "center": return .center
        default: return nil
        }
    }

    static func parseMaterial(_ name: String?) -> Material? {
        switch name {
        case "ultraThinMaterial": return .ultraThinMaterial
        case "thinMaterial": return .thinMaterial
        case "regularMaterial": return .regularMaterial
        case "thickMaterial": return .thickMaterial
        case "ultraThickMaterial": return .ultraThickMaterial
        case "bar": return .bar
        default: return nil
        }
    }

    static func parseColor(_ raw: String?) -> Color? {
        guard let raw else { return nil }
        let arg = ViewArg(label: nil, value: raw)
        if let hex = arg.hexColor {
            return Color(.sRGB, red: hex.r, green: hex.g, blue: hex.b, opacity: hex.a)
        }
        let name = raw.hasPrefix(".") ? String(raw.dropFirst()) : raw
        switch name {
        case "red": return .red
        case "orange": return .orange
        case "yellow": return .yellow
        case "green": return .green
        case "mint": return .mint
        case "teal": return .teal
        case "cyan": return .cyan
        case "blue": return .blue
        case "indigo": return .indigo
        case "purple": return .purple
        case "pink": return .pink
        case "brown": return .brown
        case "white": return .white
        case "gray": return .gray
        case "black": return .black
        case "clear": return .clear
        case "accentColor": return .accentColor
        case "primary": return .primary
        case "secondary": return .secondary
        default: return nil
        }
    }

    static func hexString(from color: Color) -> String {
        guard let ns = NSColor(color).usingColorSpace(.sRGB) else { return "#000000" }
        let r = Int(round(ns.redComponent * 255))
        let g = Int(round(ns.greenComponent * 255))
        let b = Int(round(ns.blueComponent * 255))
        return String(format: "#%02X%02X%02X", r, g, b)
    }
}
