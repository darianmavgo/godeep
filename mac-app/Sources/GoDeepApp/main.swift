import AppKit
import GoDeepKit
import SwiftUI

// GoDeep.app: minimal empty native macOS UI container.
// Connects to `godeep --tray` over hostipc, mounts a single GoDeepView("app"),
// and forwards subscribed macOS system events (resize, activate, deactivate,
// theme, closing) back to Go. All layout, widgets, and state live in Go.

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private var window: NSWindow?
    private var client: HostIPCClient?
    private var viewModel: GoDeepViewModel?

    func applicationDidFinishLaunching(_ note: Notification) {
        NSApp.setActivationPolicy(.regular)
        let args = CommandLine.arguments
        let viewName = args.firstIndex(of: "--view").flatMap { $0 + 1 < args.count ? args[$0 + 1] : nil } ?? "app"

        let win = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 1120, height: 740),
            styleMask: [.titled, .closable, .miniaturizable, .resizable],
            backing: .buffered,
            defer: false
        )
        win.title = "GoDeep"
        win.center()
        win.delegate = self
        win.contentView = NSHostingView(rootView: Text("Connecting to godeep...").padding())
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        self.window = win

        Task { @MainActor in
            do {
                let c = try await Daemon.connectOrStart()
                self.client = c
                let vm = GoDeepViewModel(client: c, view: viewName)
                self.viewModel = vm
                win.contentView = NSHostingView(rootView: GoDeepView(model: vm))
                vm.open()
                self.emitCurrentAppearance(win)
                let sz = win.contentLayoutRect.size
                vm.emitSys("resize", "{\"width\":\(Int(sz.width)),\"height\":\(Int(sz.height))}")
            } catch {
                win.contentView = NSHostingView(rootView: Text("Could not connect to godeep: \(error)").padding())
            }
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func windowDidResize(_ notification: Notification) {
        guard let win = notification.object as? NSWindow else { return }
        let sz = win.contentLayoutRect.size
        viewModel?.emitSys("resize", "{\"width\":\(Int(sz.width)),\"height\":\(Int(sz.height))}")
    }

    func windowDidBecomeKey(_ notification: Notification) {
        viewModel?.emitSys("activate", "")
    }

    func windowDidResignKey(_ notification: Notification) {
        viewModel?.emitSys("deactivate", "")
    }

    func windowWillClose(_ notification: Notification) {
        viewModel?.emitSys("closing", "")
        viewModel?.close()
        client?.close()
    }

    private func emitCurrentAppearance(_ win: NSWindow) {
        let isDark = win.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        viewModel?.emitSys("theme", isDark ? "dark" : "light")
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.run()
