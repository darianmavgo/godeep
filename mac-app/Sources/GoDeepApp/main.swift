import AppKit
import Combine
import GoDeepKit
import SwiftUI

// GoDeep.app: godeep's icon in the menu bar and its native window. The Mac
// counterpart of GoDeepUI.exe + godeep.exe's tray icon (Windows) and
// godeep-ui + the StatusNotifierItem (Omarchy): here one app owns both the
// icon and the window, and `godeep --tray` is the headless engine behind
// them, reached over $TMPDIR/godeep/control.sock (docs/mac/TargetMacUI.md).

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate, NSMenuDelegate {
    let model = AppModel()
    var statusItem: NSStatusItem!
    var window: NSWindow?
    private var pageTitle: AnyCancellable?
    let statsItem = NSMenuItem()
    let statsView = MenuStatsView()

    var instanceLock: UIInstanceLock?

    func applicationDidFinishLaunching(_ note: Notification) {
        // One GoDeep app per user: a second launch asks the first to come
        // forward (through godeep's UIHub, which the first listens on) and quits.
        let args = CommandLine.arguments
        let isStandaloneView = args.contains("--view")
        if !isStandaloneView {
            guard let lock = UIInstanceLock.acquire(replaceOlder: true) else {
                handOffToRunningInstance()
                return
            }
            instanceLock = lock
        }
        // A menu bar app: no Dock icon until the window is open (set
        // regular in applicationWillFinishLaunching when it will be).
        if CommandLine.arguments.contains("--background") { NSApp.setActivationPolicy(.accessory) }
        buildMainMenu()
        buildStatusItem()
        model.onShowWindow = { [weak self] page in self?.showWindow(page) }
        model.connect()

        if let i = args.firstIndex(of: "--shots"), i + 1 < args.count {
            showWindow(.hub)
            Task { await takeShots(to: args[i + 1]) }
            return
        }
        if let i = args.firstIndex(of: "--go"), i + 1 < args.count {
            // A Banquet Bar address: GoDeep --go kernel.db/procs/-goroutines
            let address = args[i + 1]
            showWindow(nil)
            Task { @MainActor in
                for _ in 0..<100 where model.connection != .connected { try? await Task.sleep(nanoseconds: 100_000_000) }
                if let e = model.go(to: address) { FileHandle.standardError.write(Data("godeep: \(e)\n".utf8)) }
            }
        } else if let i = args.firstIndex(of: "--view"), i + 1 < args.count {
            showDynamicViewWindow(args[i + 1])
        } else if let i = args.firstIndex(of: "--page"), i + 1 < args.count {
            showWindow(Page(name: args[i + 1]))
        } else if !args.contains("--background") {
            showWindow(nil)
        }
    }

    private func handOffToRunningInstance() {
        let args = CommandLine.arguments
        let page = args.firstIndex(of: "--page").flatMap { $0 + 1 < args.count ? args[$0 + 1] : nil }
        let ev = UIEvent(event: page == nil ? "activate" : "open_page", page: page)
        // Cooperative activation (macOS 14): if this launch was the person's
        // (Dock, Finder, Spotlight), this copy is active and hands that to
        // the running one; a launch nobody asked for has nothing to hand
        // over, so the running copy can't jump over what they're using.
        if let id = Bundle.main.bundleIdentifier {
            NSApp.yieldActivation(toApplicationWithBundleIdentifier: id)
        }
        Task {
            var handled = false
            if let c = try? HostIPCClient.connect(path: ControlSocket.path()),
               let r = try? await c.callRaw("ui.activate", ev) {
                handled = (try? r.decode(HandledResult.self))?.handled == true
                c.close()
            }
            if !handled, let id = Bundle.main.bundleIdentifier {
                NSRunningApplication.runningApplications(withBundleIdentifier: id)
                    .first { $0 != .current }?.activate(from: .current)
            }
            exit(0)
        }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        // A reopen is always the person's (Dock click, Finder, `open`):
        // the window comes up whether or not activation has landed yet.
        showWindow(nil)
        frontWhenActive = false
        window?.makeKeyAndOrderFront(nil)
        return true
    }

    func applicationWillFinishLaunching(_ notification: Notification) {
        // A regular app before the launch completes, so LaunchServices
        // activates GoDeep when the person opened it (Dock, Finder,
        // Spotlight, `open`) and leaves it in the background otherwise
        // (`open -g`, a build, a login item): showWindow then waits for
        // that activation. --background is the menu bar alone.
        if CommandLine.arguments.contains("--shots") {
            // A shots run renders off screen and must never take the
            // keyboard from the app in use (launched from a terminal, a
            // regular app is activated).
            NSApp.setActivationPolicy(.prohibited)
        } else if !CommandLine.arguments.contains("--background") {
            NSApp.setActivationPolicy(.regular)
        }
    }

    // Closing the window leaves GoDeep in the menu bar, as closing the
    // window leaves godeep in the tray on Windows and Omarchy.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    // MARK: Menu bar item

    private func buildStatusItem() {
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        if let b = statusItem.button {
            if let logo = Logo.image {
                let img = NSImage(size: NSSize(width: 18, height: 18), flipped: false) { r in
                    NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).addClip()
                    logo.draw(in: r)
                    return true
                }
                b.image = img
            } else {
                b.image = NSImage(systemSymbolName: "cpu", accessibilityDescription: "GoDeep")
            }
            b.toolTip = "GoDeep"
        }
        let menu = monospaced(NSMenu())
        menu.delegate = self
        statusItem.menu = menu
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let header = NSMenuItem(title: headerTitle(), action: nil, keyEquivalent: "")
        header.isEnabled = false
        menu.addItem(header)
        // A live table of godeep's vitals, right in the menu.
        statsView.update(model)
        statsItem.view = statsView
        menu.addItem(statsItem)
        menu.addItem(.separator())

        func page(_ title: String, _ p: Page, _ key: String = "") {
            let it = NSMenuItem(title: title, action: #selector(openPage(_:)), keyEquivalent: key)
            it.target = self
            it.representedObject = p.rawValue
            it.image = symbol(p.icon)
            menu.addItem(it)
        }
        // The items come from this Mac's column of ui_targets (tray_menu),
        // the same row Windows' and Omarchy's trays read; "!quit" is the
        // Quit item below. Before the first connect, a built-in list.
        let items = model.target?.trayMenu ?? []
        if items.isEmpty {
            page("Open GoDeep", .hub, "o")
            page("Shell", .shell)
            page("Processes", .procs)
            page("SQL (godeep.db)", .sql)
            page("Kernel Log", .logs)
        } else {
            for (i, it) in items.enumerated() where !it.target.hasPrefix("!") {
                if let p = Page(name: it.target) { page(it.label, p, i == 0 ? "o" : "") }
            }
        }
        page("Native UI Targets", .targets)
        menu.addItem(.separator())
        let site = NSMenuItem(title: "Block or Allow a Site…", action: #selector(blockSite), keyEquivalent: "b")
        site.target = self
        site.image = NSImage(systemSymbolName: "hand.raised", accessibilityDescription: nil)
        site.isEnabled = model.client != nil
        menu.addItem(site)
        if !model.hostsInSync {
            let active = model.telemetry?.focus_active == true
            let apply = NSMenuItem(title: active ? "Block in Safari & Other Apps (Touch ID)…" : "Remove Ended Block (Touch ID)…",
                                   action: #selector(applyHosts), keyEquivalent: "")
            apply.target = self
            apply.image = NSImage(systemSymbolName: "touchid", accessibilityDescription: nil)
            menu.addItem(apply)
        }
        menu.addItem(.separator())
        if case .failed = model.connection {
            let it = NSMenuItem(title: "Start godeep", action: #selector(reconnect), keyEquivalent: "")
            it.target = self
            it.image = symbol("play.circle")
            menu.addItem(it)
        }
        let quitUI = NSMenuItem(title: "Hide Menu Bar Icon (godeep keeps running)", action: #selector(quitUIOnly), keyEquivalent: "")
        quitUI.target = self
        quitUI.image = symbol("eye.slash")
        menu.addItem(quitUI)
        let quit = NSMenuItem(title: "Quit GoDeep", action: #selector(quitAll), keyEquivalent: "q")
        quit.target = self
        quit.image = symbol("power")
        menu.addItem(quit)
    }

    private func headerTitle() -> String {
        switch model.connection {
        case .connected:
            if let p = model.ping { return "GoDeep \(p.version) · pid \(p.host_pid)" }
            return "GoDeep · connected"
        case .connecting(let s): return s
        case .failed: return "GoDeep · not running"
        }
    }

    @objc func openPage(_ sender: NSMenuItem) {
        showWindow((sender.representedObject as? String).flatMap(Page.init(name:)))
    }

    @objc func reconnect() { model.connect() }

    /// Bring /etc/hosts in line with the focus policy (Touch ID or password).
    @objc func applyHosts() {
        Task { @MainActor in
            guard let r = await model.applySystemHosts() else { return }
            let a = NSAlert()
            a.alertStyle = r.ok ? .informational : .warning
            a.messageText = r.ok ? "Done" : "Not applied"
            a.informativeText = r.message
            a.runModal()
        }
    }

    /// A small dialog straight from the menu bar: type or paste sites
    /// (cnn.com, a URL from the clipboard, a list), then Block or Allow.
    @objc func blockSite() {
        let alert = NSAlert()
        alert.messageText = "Block or Allow a Site"
        alert.informativeText = "One or more sites, separated by commas or spaces. URLs work too: https://www.cnn.com/us blocks www.cnn.com; cnn.com blocks all of cnn.com."
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 340, height: 24))
        field.placeholderString = "cnn.com, foxnews.com"
        if let clip = NSPasteboard.general.string(forType: .string)?.trimmingCharacters(in: .whitespacesAndNewlines),
           clip.count < 300, clip.hasPrefix("http://") || clip.hasPrefix("https://") {
            field.stringValue = clip
        }
        alert.accessoryView = field
        alert.addButton(withTitle: "Block")
        alert.addButton(withTitle: "Allow")
        alert.addButton(withTitle: "Cancel")
        alert.window.initialFirstResponder = field
        NSApp.activate() // the person just chose this from our menu
        let r = alert.runModal()
        let text = field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard r != .alertThirdButtonReturn, !text.isEmpty, let c = model.client else { return }
        let action = r == .alertFirstButtonReturn ? "block" : "allow"
        Task { @MainActor in
            let done = NSAlert()
            do {
                let st = try await c.call("focus.action", FocusActionParams(action: action, hosts: [text]), as: FocusStatusResult.self)
                done.messageText = st.summary(verb: action == "block" ? "Blocked" : "Allowed")
                done.informativeText = "Block list: \((st.blocked_hosts ?? []).joined(separator: ", "))\nAllow list: \((st.allowed_hosts ?? []).joined(separator: ", "))"
            } catch {
                done.alertStyle = .warning
                done.messageText = "Couldn't \(action) \(text)"
                done.informativeText = error.localizedDescription
            }
            done.runModal()
        }
    }
    @objc func quitAll() { model.quitAll() }
    @objc func quitUIOnly() { NSApp.terminate(nil) }

    // MARK: Window

    func showDynamicViewWindow(_ viewName: String) {
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 900, height: 680),
                         styleMask: [.titled, .closable, .miniaturizable, .resizable],
                         backing: .buffered, defer: false)
        w.title = "GoDeep — \(viewName)"
        w.isReleasedWhenClosed = false
        w.delegate = self
        w.contentViewController = NSHostingController(
            rootView: DynamicViewWindowRoot(viewName: viewName).environmentObject(model).fontDesign(.monospaced)
        )
        w.center()
        window = w
        NSApp.setActivationPolicy(.regular)
        w.makeKeyAndOrderFront(nil)
        NSApp.activate()
    }

    func showWindow(_ page: Page?) {
        if let page { model.page = page }
        if window == nil {
            let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1280, height: 800),
                             styleMask: [.titled, .closable, .miniaturizable, .resizable],
                             backing: .buffered, defer: false)
            w.title = "GoDeep — \(model.page.title)"
            // The title bar names the page shown.
            pageTitle = model.$page.receive(on: RunLoop.main).sink { [weak w] p in w?.title = "GoDeep — \(p.title)" }
            w.titlebarAppearsTransparent = false
            w.isReleasedWhenClosed = false
            w.delegate = self
            w.contentViewController = NSHostingController(rootView: RootView().environmentObject(model).fontDesign(.monospaced))
            let shots = CommandLine.arguments.contains("--shots")
            if !shots { w.setFrameAutosaveName("GoDeepMain") }
            if w.frame.width < 600 { w.setContentSize(NSSize(width: 1280, height: 800)) }
            w.center()
            window = w
            if shots {
                // Rendered, but off every screen: a 40-second shots run
                // never covers what the person is using.
                w.setFrameOrigin(NSPoint(x: -30000, y: -30000))
                w.orderFrontRegardless()
                return
            }
        } else if CommandLine.arguments.contains("--shots") {
            return
        }
        NSApp.setActivationPolicy(.regular)
        // Cooperative, not ignoringOtherApps: macOS makes GoDeep active
        // when the request follows something the person did (our menu bar
        // item, a Dock or Finder launch handed over by yieldActivation) and
        // otherwise leaves the app they're in alone. The window comes to the
        // front only once GoDeep is active (applicationDidBecomeActive):
        // makeKeyAndOrderFront from an inactive app still stacks its window
        // over the active one, so GoDeep covered Ghostty while Ghostty kept
        // the keyboard. Until then it stays off screen (ordering it in
        // behind doesn't hold: AppKit brings a launching app's windows
        // forward when the launch completes); the Dock icon or the menu
        // bar item makes GoDeep active and shows it.
        if NSApp.isActive {
            window?.makeKeyAndOrderFront(nil)
        } else {
            frontWhenActive = true
            NSApp.activate()
        }
    }

    /// showWindow asked for the window while another app was active.
    private var frontWhenActive = false

    func applicationDidBecomeActive(_ notification: Notification) {
        guard frontWhenActive else { return }
        frontWhenActive = false
        window?.makeKeyAndOrderFront(nil)
    }

    /// Dev check (`GoDeep --shots DIR`): every page, rendered from the live
    /// window into DIR/<page>.png, then the app quits. Use a private TMPDIR
    /// to get a private daemon (bin/shots does).
    func takeShots(to dir: String) async {
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        for _ in 0..<100 where model.connection != .connected { try? await Task.sleep(nanoseconds: 100_000_000) }
        try? await Task.sleep(nanoseconds: 1_500_000_000)
        func shot(_ name: String) {
            guard let v = window?.contentView, let rep = v.bitmapImageRepForCachingDisplay(in: v.bounds) else { return }
            v.cacheDisplay(in: v.bounds, to: rep)
            try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(dir)/\(name).png"))
        }
        for p in Page.allCases {
            model.page = p
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            shot(p.rawValue)
        }
        // The grid's modes, on the goroutines table.
        model.page = .goroutines
        try? await Task.sleep(nanoseconds: 1_000_000_000)
        let g = model.grid("goroutines")
        g.mode = .grouped(["state"], .count)
        try? await Task.sleep(nanoseconds: 800_000_000)
        shot("goroutines-grouped")
        g.mode = .pivot(rows: "proc", columns: "state", measure: nil, .count)
        g.numericStyle = .heat
        try? await Task.sleep(nanoseconds: 800_000_000)
        shot("goroutines-pivot")
        g.mode = .stats
        try? await Task.sleep(nanoseconds: 800_000_000)
        shot("goroutines-stats")
        g.mode = .rows
        g.numericStyle = .bars
        g.filterText = "state:wait gid>10"
        g.showInspector = true
        g.selection = IndexSet(integer: 0)
        try? await Task.sleep(nanoseconds: 800_000_000)
        shot("goroutines-filter-inspector")
        print("shots written to \(dir)")
        if ProcessInfo.processInfo.environment["GODEEP_SHOTS_KEEP_DAEMON"] == nil && !model.launcher.remote {
            if let c = model.client { try? await c.call("daemon.shutdown", NoParams()) }
        }
        NSApp.terminate(nil)
    }

    func windowWillClose(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)
    }

    private func buildMainMenu() {
        let main = NSMenu()
        // item adds a menu item with its SF Symbol.
        @discardableResult
        func item(_ m: NSMenu, _ title: String, _ action: Selector?, _ key: String, _ icon: String) -> NSMenuItem {
            let it = m.addItem(withTitle: title, action: action, keyEquivalent: key)
            it.image = symbol(icon)
            return it
        }
        let appItem = NSMenuItem()
        let appMenu = monospaced(NSMenu())
        item(appMenu, "About GoDeep", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), "", "info.circle")
        appMenu.addItem(.separator())
        item(appMenu, "Hide GoDeep", #selector(NSApplication.hide(_:)), "h", "eye.slash")
        let close = item(appMenu, "Close Window (godeep keeps running)", #selector(NSWindow.performClose(_:)), "w", "xmark.square")
        close.target = nil
        let q = item(appMenu, "Quit GoDeep", #selector(quitAll), "q", "power")
        q.target = self
        appItem.submenu = appMenu
        main.addItem(appItem)

        let editItem = NSMenuItem()
        let edit = monospaced(NSMenu(title: "Edit"))
        item(edit, "Undo", Selector(("undo:")), "z", "arrow.uturn.backward")
        item(edit, "Redo", Selector(("redo:")), "Z", "arrow.uturn.forward")
        edit.addItem(.separator())
        item(edit, "Cut", #selector(NSText.cut(_:)), "x", "scissors")
        item(edit, "Copy", #selector(NSText.copy(_:)), "c", "doc.on.doc")
        item(edit, "Paste", #selector(NSText.paste(_:)), "v", "doc.on.clipboard")
        item(edit, "Select All", #selector(NSText.selectAll(_:)), "a", "selection.pin.in.out")
        editItem.submenu = edit
        main.addItem(editItem)

        let goItem = NSMenuItem()
        let go = monospaced(NSMenu(title: "Go"))
        for (i, p) in [Page.hub, .procs, .goroutines, .run, .shell, .sql, .settings, .files, .logs].enumerated() {
            let it = item(go, p.title, #selector(openPage(_:)), String(i + 1), p.icon)
            it.target = self
            it.representedObject = p.rawValue
        }
        goItem.submenu = go
        main.addItem(goItem)

        let winItem = NSMenuItem()
        let win = monospaced(NSMenu(title: "Window"))
        item(win, "Minimize", #selector(NSWindow.performMiniaturize(_:)), "m", "minus.square")
        item(win, "Zoom", #selector(NSWindow.performZoom(_:)), "", "arrow.up.left.and.arrow.down.right")
        winItem.submenu = win
        main.addItem(winItem)
        NSApp.mainMenu = main
        NSApp.windowsMenu = win
    }
}

/// monospaced sets m's items in the monospaced system font at the menu
/// size: godeep's menus are monospace everywhere (other fonts don't fit
/// its column layouts). The menu bar's own titles stay the system's.
@discardableResult
func monospaced(_ m: NSMenu) -> NSMenu {
    m.font = .monospacedSystemFont(ofSize: NSFont.menuFont(ofSize: 0).pointSize, weight: .regular)
    return m
}

/// symbol is an SF Symbol for a menu item, or nil on a macOS without it.
func symbol(_ name: String) -> NSImage? {
    NSImage(systemSymbolName: name, accessibilityDescription: nil)
}

/// The menu's live vitals: a small two-column table fed by telemetry.
final class MenuStatsView: NSView {
    private let grid = NSGridView()

    init() {
        super.init(frame: NSRect(x: 0, y: 0, width: 250, height: 110))
        grid.translatesAutoresizingMaskIntoConstraints = false
        grid.rowSpacing = 2
        grid.columnSpacing = 12
        addSubview(grid)
        NSLayoutConstraint.activate([
            grid.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 22),
            grid.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor, constant: -14),
            grid.topAnchor.constraint(equalTo: topAnchor, constant: 4),
            grid.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -4),
        ])
    }

    required init?(coder: NSCoder) { fatalError() }

    @MainActor func update(_ m: AppModel) {
        while grid.numberOfRows > 0 { grid.removeRow(at: 0) }
        var rows: [(String, String)] = []
        if let t = m.telemetry {
            rows = [
                ("uptime", CellFormat.duration(ms: Double(t.uptime_ms))),
                ("procs", String(t.proc_count)),
                ("goroutines", String(t.goroutines)),
                ("heap", CellFormat.byteSize(Int64(t.heap_bytes))),
                ("GC cycles", String(t.gc_cycles)),
                ("cores", String(t.gomaxprocs)),
            ]
        } else {
            rows = [("status", "waiting for telemetry")]
        }
        for (k, v) in rows {
            let a = NSTextField(labelWithString: k)
            a.font = .monospacedSystemFont(ofSize: 11, weight: .regular)
            a.textColor = .secondaryLabelColor
            a.alignment = .right
            let b = NSTextField(labelWithString: v)
            b.font = .monospacedSystemFont(ofSize: 11, weight: .medium)
            grid.addRow(with: [a, b])
        }
        frame.size.height = CGFloat(rows.count) * 16 + 10
    }
}

/// Hosts a single godeep dynamic view once the IPC client connects.
private struct DynamicViewWindowRoot: View {
    let viewName: String
    @EnvironmentObject var model: AppModel

    var body: some View {
        if let c = model.client {
            GoDeepView(client: c, view: viewName)
        } else {
            VStack(spacing: 10) {
                ProgressView()
                Text("Connecting to godeep over IPC…")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.run()
