import GoDeepKit
import SwiftUI

struct RootView: View {
    @EnvironmentObject var app: AppModel
    @AppStorage("ui.sidebar") private var showSidebar = true

    var body: some View {
        // The Banquet Bar across the top (BanquetBar.swift), then
        // a plain split view, not NavigationSplitView: on macOS 26 that one
        // floats the sidebar as a rounded glass panel and gives the window a
        // toolbar (and its larger corner radius). This keeps a flush sidebar
        // under a real title bar that names the page (AppDelegate sets it).
        VStack(spacing: 0) {
        BanquetBar()
        HSplitView {
            if showSidebar {
            List(selection: Binding(get: { app.page }, set: { if let p = $0 { app.page = p } })) {
                ForEach(Page.sections, id: \.0) { section in
                    Section(section.0) {
                        ForEach(section.1) { p in
                            HStack {
                                Label(p.title, systemImage: p.icon)
                                Spacer()
                                if let n = count(p) { Pill(text: n) }
                            }
                            .tag(p)
                        }
                    }
                }
            }
            .listStyle(.sidebar)
            .safeAreaInset(edge: .bottom) { ConnectionFooter() }
            .frame(minWidth: 190, idealWidth: 215, maxWidth: 320)
            }
            Group {
                switch app.connection {
                case .connected:
                    if let c = app.client { PageView(page: app.page, client: c).id(app.page) }
                case .connecting(let s):
                    VStack(spacing: 12) { ProgressView(); Text(s).foregroundStyle(Color.gdDim) }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                case .failed(let s):
                    VStack(spacing: 12) {
                        Image(systemName: "bolt.horizontal.circle").font(.system(size: 40)).foregroundStyle(Color.gdWarn)
                        Text("Not connected to godeep").font(.title3.weight(.semibold))
                        Text(s).font(.system(size: 12, design: .monospaced)).foregroundStyle(Color.gdDim)
                            .multilineTextAlignment(.center).textSelection(.enabled).frame(maxWidth: 560)
                        Button("Start godeep") { app.connect() }.keyboardShortcut(.defaultAction)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            .frame(minWidth: 600, maxWidth: .infinity, maxHeight: .infinity)
        }
        }
        .frame(minWidth: 820, minHeight: 480)
    }

    private func count(_ p: Page) -> String? {
        let c = app.catalog
        switch p {
        case .commands: return c?.commands.map { String($0.count) }
        case .devices: return c?.devices.map { String($0.count) }
        case .ports: return c?.ports.map { String($0.count) }
        case .volumes: return c?.volumes.map { String($0.count) }
        case .features: return c?.features.map { String($0.count) }
        case .procs: return app.telemetry.map { String($0.proc_count) }
        case .goroutines: return app.telemetry.map { String($0.goroutines) }
        default: return nil
        }
    }
}

struct ConnectionFooter: View {
    @EnvironmentObject var app: AppModel
    var body: some View {
        HStack(spacing: 6) {
            Circle().fill(color).frame(width: 7, height: 7)
            Text(text).font(.system(size: 11)).foregroundStyle(Color.gdDim).lineLimit(1)
            Spacer()
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .help(app.launcher.socketPath)
    }
    private var color: Color {
        switch app.connection {
        case .connected: return .gdOK
        case .connecting: return .gdWarn
        case .failed: return .gdError
        }
    }
    private var text: String {
        switch app.connection {
        case .connected:
            if let p = app.ping { return "godeep \(p.version) · pid \(p.host_pid)" }
            return "connected"
        case .connecting: return "connecting…"
        case .failed: return "not running"
        }
    }
}

struct PageView: View {
    var page: Page
    var client: HostIPCClient

    var body: some View {
        switch page {
        case .hub: OverviewPage(client: client)
        case .procs: ProcessesPage(client: client)
        case .goroutines: GoroutinesPage(client: client)
        case .run: CommandTablePage(client: client)
        case .shell: ShellPage(client: client)
        case .sql: SQLPage(client: client)
        case .settings: SettingsPage(client: client)
        case .targets: TargetsPage(client: client)
        case .files: FilesPage(client: client)
        case .logs: KernelLogPage(client: client)
        case .telemetry: TelemetryPage()
        case .commands, .devices, .ports, .volumes, .features: CatalogPage(page: page)
        case .focus: FocusPage(client: client)
        }
    }
}
