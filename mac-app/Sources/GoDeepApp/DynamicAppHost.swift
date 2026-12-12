// DynamicAppHost: materializes App-lifecycle scenes (Window, WindowGroup,
// Panel, Settings, MenuBarExtra, Commands, CommandMenu, Alert, OpenPanel,
// SavePanel, DockBadge) from godeep's SwiftUI markup at run time, after
// GoDeep.app is compiled. No scene logic or state lives here: Go owns the
// tree and receives every close/click/select event via ui.input.

import AppKit
import GoDeepKit
import SwiftUI

@MainActor
final class DynamicAppHost: NSObject, NSWindowDelegate {
    private var windows: [String: NSWindow] = [:]
    private var windowIDs: [ObjectIdentifier: String] = [:]
    private var statusItems: [String: NSStatusItem] = [:]
    private var popovers: [String: NSPopover] = [:]
    private var statusMenuTargets: [String: [MenuActionTarget]] = [:]
    private var commandMenuItems: [String: NSMenuItem] = [:]
    private var commandMenuTargets: [String: [MenuActionTarget]] = [:]
    private var shownDialogs: Set<String> = []
    private weak var lastModel: GoDeepViewModel?

    /// Reconciles all App-lifecycle nodes anywhere in `root` against live
    /// macOS windows, panels, status items, menus, dialogs, and Dock badge.
    func sync(root: ViewNode, model: GoDeepViewModel) {
        self.lastModel = model
        var scenes: [ViewNode] = []
        collectScenes(root, into: &scenes)

        var activeWindows: Set<String> = []
        var activeStatusItems: Set<String> = []
        var activeCommandMenus: Set<String> = []
        var activeDialogs: Set<String> = []
        var dockBadge: String? = nil

        for node in scenes {
            let sid = node.key ?? node.id
            switch node.kind {
            case "Window", "WindowGroup", "Panel", "Settings":
                activeWindows.insert(sid)
                syncWindow(id: sid, node: node, model: model)
            case "MenuBarExtra":
                activeStatusItems.insert(sid)
                syncMenuBarExtra(id: sid, node: node, model: model)
            case "Commands", "CommandMenu":
                activeCommandMenus.insert(sid)
                syncCommandMenu(id: sid, node: node, model: model)
            case "Alert":
                activeDialogs.insert(sid)
                if !shownDialogs.contains(sid) {
                    shownDialogs.insert(sid)
                    presentAlert(id: sid, node: node, model: model)
                }
            case "OpenPanel":
                activeDialogs.insert(sid)
                if !shownDialogs.contains(sid) {
                    shownDialogs.insert(sid)
                    presentOpenPanel(id: sid, node: node, model: model)
                }
            case "SavePanel":
                activeDialogs.insert(sid)
                if !shownDialogs.contains(sid) {
                    shownDialogs.insert(sid)
                    presentSavePanel(id: sid, node: node, model: model)
                }
            case "DockBadge":
                dockBadge = node.first?.string ?? node.arg("label")?.string
            default:
                break
            }
        }

        // Tear down scenes removed by Go.
        for (id, win) in windows where !activeWindows.contains(id) {
            windowIDs.removeValue(forKey: ObjectIdentifier(win))
            win.delegate = nil
            win.close()
            windows.removeValue(forKey: id)
        }
        for (id, item) in statusItems where !activeStatusItems.contains(id) {
            NSStatusBar.system.removeStatusItem(item)
            statusItems.removeValue(forKey: id)
            popovers[id]?.close()
            popovers.removeValue(forKey: id)
            statusMenuTargets.removeValue(forKey: id)
        }
        for (id, menuItem) in commandMenuItems where !activeCommandMenus.contains(id) {
            if let main = NSApp.mainMenu, main.items.contains(menuItem) {
                main.removeItem(menuItem)
            }
            commandMenuItems.removeValue(forKey: id)
            commandMenuTargets.removeValue(forKey: id)
        }
        shownDialogs = shownDialogs.intersection(activeDialogs)
        NSApp.dockTile.badgeLabel = (dockBadge?.isEmpty == false) ? dockBadge : nil
    }

    func teardown() {
        for (_, win) in windows {
            win.delegate = nil
            win.close()
        }
        windows.removeAll()
        windowIDs.removeAll()
        for (_, item) in statusItems {
            NSStatusBar.system.removeStatusItem(item)
        }
        statusItems.removeAll()
        for (_, pop) in popovers { pop.close() }
        popovers.removeAll()
        statusMenuTargets.removeAll()
        for (_, menuItem) in commandMenuItems {
            if let main = NSApp.mainMenu, main.items.contains(menuItem) {
                main.removeItem(menuItem)
            }
        }
        commandMenuItems.removeAll()
        commandMenuTargets.removeAll()
        shownDialogs.removeAll()
        NSApp.dockTile.badgeLabel = nil
    }

    private func collectScenes(_ node: ViewNode, into out: inout [ViewNode]) {
        if node.isAppScene && node.kind != "App" {
            out.append(node)
        }
        for c in node.children {
            collectScenes(c, into: &out)
        }
    }

    // MARK: Window / WindowGroup / Panel / Settings

    private func syncWindow(id: String, node: ViewNode, model: GoDeepViewModel) {
        let title = node.first?.string ?? node.arg("title")?.string ?? node.kind
        let w = CGFloat(node.arg("width")?.number ?? (node.kind == "Panel" ? 340 : 480))
        let h = CGFloat(node.arg("height")?.number ?? (node.kind == "Panel" ? 240 : 320))
        let contentNode = ViewNode(
            kind: "VStack", key: nil,
            args: [ViewArg(label: "alignment", value: ".leading"), ViewArg(label: "spacing", value: "8")],
            modifiers: [ViewMod(name: "padding", args: [], raw: "")],
            children: node.children.filter { !$0.isAppScene },
            id: id + ".root"
        )
        let swiftUIView = ScrollView {
            DocView(node: contentNode, model: model)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .fontDesign(.monospaced)

        if let existing = windows[id] {
            existing.title = title
            if let hc = existing.contentViewController as? NSHostingController<AnyView> {
                hc.rootView = AnyView(swiftUIView)
            }
            return
        }

        let rect = NSRect(x: 0, y: 0, width: w, height: h)
        let win: NSWindow
        if node.kind == "Panel" {
            let panel = NSPanel(
                contentRect: rect,
                styleMask: [.titled, .closable, .resizable, .utilityWindow, .nonactivatingPanel],
                backing: .buffered, defer: false
            )
            panel.isFloatingPanel = node.arg("floating")?.bool ?? true
            panel.level = .floating
            win = panel
        } else {
            var mask: NSWindow.StyleMask = [.titled, .closable, .miniaturizable]
            if node.arg("resizable")?.bool ?? (node.kind != "Settings") {
                mask.insert(.resizable)
            }
            win = NSWindow(contentRect: rect, styleMask: mask, backing: .buffered, defer: false)
            if node.arg("floating")?.bool == true {
                win.level = .floating
            }
        }
        win.title = title
        win.isReleasedWhenClosed = false
        win.delegate = self
        win.contentViewController = NSHostingController(rootView: AnyView(swiftUIView))
        win.center()
        windows[id] = win
        windowIDs[ObjectIdentifier(win)] = id
        win.makeKeyAndOrderFront(nil)
    }

    func windowWillClose(_ notification: Notification) {
        guard let win = notification.object as? NSWindow,
              let id = windowIDs.removeValue(forKey: ObjectIdentifier(win)) else { return }
        windows.removeValue(forKey: id)
        lastModel?.input(id, "close", "")
    }

    // MARK: MenuBarExtra

    private func syncMenuBarExtra(id: String, node: ViewNode, model: GoDeepViewModel) {
        let title = node.first?.string ?? ""
        let icon = node.arg("systemImage")?.string
        let item: NSStatusItem
        if let existing = statusItems[id] {
            item = existing
        } else {
            item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
            statusItems[id] = item
        }
        if let btn = item.button {
            if let icon {
                btn.image = NSImage(systemSymbolName: icon, accessibilityDescription: title)
            }
            btn.title = title.isEmpty ? "" : " " + title
            btn.toolTip = title.isEmpty ? "GoDeep" : title
        }

        let isWindowStyle = node.arg("style")?.member == "window"
        if isWindowStyle {
            item.menu = nil
            let pop = popovers[id] ?? {
                let p = NSPopover()
                p.behavior = .transient
                popovers[id] = p
                return p
            }()
            let contentNode = ViewNode(
                kind: "VStack", key: nil,
                args: [ViewArg(label: "alignment", value: ".leading"), ViewArg(label: "spacing", value: "8")],
                modifiers: [ViewMod(name: "padding", args: [], raw: "")],
                children: node.children.filter { !$0.isAppScene },
                id: id + ".pop"
            )
            pop.contentViewController = NSHostingController(rootView: AnyView(DocView(node: contentNode, model: model).frame(width: 280)))
            let target = MenuActionTarget { [weak pop, weak item] in
                guard let pop, let btn = item?.button else { return }
                if pop.isShown { pop.performClose(nil) }
                else { pop.show(relativeTo: btn.bounds, of: btn, preferredEdge: .minY) }
            }
            statusMenuTargets[id] = [target]
            item.button?.target = target
            item.button?.action = #selector(MenuActionTarget.fire)
        } else {
            var targets: [MenuActionTarget] = []
            let menu = buildNSMenu(title: title, children: node.children, model: model, targets: &targets)
            statusMenuTargets[id] = targets
            item.menu = menu
        }
    }

    // MARK: Commands / CommandMenu

    private func syncCommandMenu(id: String, node: ViewNode, model: GoDeepViewModel) {
        guard let main = NSApp.mainMenu else { return }
        let title = node.first?.string ?? "Dynamic"
        var targets: [MenuActionTarget] = []
        let submenu = buildNSMenu(title: title, children: node.children, model: model, targets: &targets)
        commandMenuTargets[id] = targets

        if let existing = commandMenuItems[id] {
            existing.title = title
            existing.submenu = submenu
        } else {
            let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
            item.submenu = submenu
            main.addItem(item)
            commandMenuItems[id] = item
        }
    }

    private func buildNSMenu(title: String, children: [ViewNode], model: GoDeepViewModel, targets: inout [MenuActionTarget]) -> NSMenu {
        let menu = NSMenu(title: title)
        for child in children {
            switch child.kind {
            case "Divider":
                menu.addItem(.separator())
            case "Button":
                let label = child.first?.string ?? "Item"
                let key = child.arg("key")?.string ?? ""
                let cid = child.key ?? child.id
                let t = MenuActionTarget { [weak model] in model?.input(cid, "click") }
                targets.append(t)
                let mi = NSMenuItem(title: label, action: #selector(MenuActionTarget.fire), keyEquivalent: key)
                mi.target = t
                if let icon = child.arg("systemImage")?.string {
                    mi.image = NSImage(systemSymbolName: icon, accessibilityDescription: nil)
                }
                menu.addItem(mi)
            case "Text":
                let mi = NSMenuItem(title: child.first?.string ?? "", action: nil, keyEquivalent: "")
                mi.isEnabled = false
                menu.addItem(mi)
            case "Menu":
                let sub = buildNSMenu(title: child.first?.string ?? "", children: child.children, model: model, targets: &targets)
                let mi = NSMenuItem(title: child.first?.string ?? "Menu", action: nil, keyEquivalent: "")
                mi.submenu = sub
                menu.addItem(mi)
            default:
                break
            }
        }
        return menu
    }

    // MARK: Alert / OpenPanel / SavePanel

    private func presentAlert(id: String, node: ViewNode, model: GoDeepViewModel) {
        let alert = NSAlert()
        alert.messageText = node.first?.string ?? "Alert"
        alert.informativeText = node.arg("message")?.string ?? ""
        switch node.arg("style")?.member {
        case "warning": alert.alertStyle = .warning
        case "critical": alert.alertStyle = .critical
        default: alert.alertStyle = .informational
        }
        let buttons = node.children.filter { $0.kind == "Button" }
        if buttons.isEmpty {
            alert.addButton(withTitle: "OK")
        } else {
            for b in buttons {
                alert.addButton(withTitle: b.first?.string ?? "OK")
            }
        }
        let resp = alert.runModal()
        let idx = resp.rawValue - NSApplication.ModalResponse.alertFirstButtonReturn.rawValue
        if idx >= 0, idx < buttons.count {
            let b = buttons[idx]
            model.input(b.key ?? id, "click", b.first?.string ?? "")
        } else {
            model.input(id, "click", "OK")
        }
    }

    private func presentOpenPanel(id: String, node: ViewNode, model: GoDeepViewModel) {
        let panel = NSOpenPanel()
        panel.title = node.first?.string ?? "Open"
        panel.canChooseFiles = node.arg("files")?.bool ?? true
        panel.canChooseDirectories = node.arg("directories")?.bool ?? false
        panel.allowsMultipleSelection = node.arg("multiple")?.bool ?? false
        panel.begin { [weak model] resp in
            if resp == .OK {
                let paths = panel.urls.map(\.path).joined(separator: "\n")
                model?.input(id, "select", paths)
            } else {
                model?.input(id, "cancel", "")
            }
        }
    }

    private func presentSavePanel(id: String, node: ViewNode, model: GoDeepViewModel) {
        let panel = NSSavePanel()
        panel.title = node.first?.string ?? "Save"
        if let name = node.arg("name")?.string { panel.nameFieldStringValue = name }
        panel.begin { [weak model] resp in
            if resp == .OK, let url = panel.url {
                model?.input(id, "select", url.path)
            } else {
                model?.input(id, "cancel", "")
            }
        }
    }
}

@MainActor
private final class MenuActionTarget: NSObject {
    private let fn: @MainActor () -> Void
    init(_ fn: @escaping @MainActor () -> Void) { self.fn = fn }
    @objc func fire() { fn() }
}
