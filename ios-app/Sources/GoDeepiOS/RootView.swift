import GoDeepKit
import SwiftUI

struct RootView: View {
    @EnvironmentObject var app: AppModel
    @Environment(\.horizontalSizeClass) private var hSize

    var body: some View {
        Group {
            if hSize == .regular {
                splitLayout
            } else {
                compactLayout
            }
        }
        .tint(Color.gdAccent)
        .sheet(isPresented: $app.showingConnectionSheet) {
            ConnectionSheet()
                .environmentObject(app)
        }
    }

    private var splitLayout: some View {
        NavigationSplitView {
            List(Page.allCases, selection: Binding(
                get: { Optional(app.page) },
                set: { if let p = $0 { app.page = p } }
            )) { p in
                Label(p.title, systemImage: p.icon)
                    .tag(p)
            }
            .navigationTitle("GoDeep")
            .toolbar {
                ToolbarItem(placement: .bottomBar) {
                    statusButton
                }
            }
        } detail: {
            NavigationStack {
                pageHost(app.page)
                    .navigationTitle(app.page.title)
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .topBarTrailing) {
                            statusButton
                        }
                    }
            }
        }
    }

    private var compactLayout: some View {
        TabView(selection: $app.page) {
            ForEach(Page.primaryTabs) { p in
                NavigationStack {
                    pageHost(p)
                        .navigationTitle(p.title)
                        .navigationBarTitleDisplayMode(.inline)
                        .toolbar {
                            ToolbarItem(placement: .topBarTrailing) {
                                statusButton
                            }
                        }
                }
                .tabItem {
                    Label(p.title, systemImage: p.icon)
                }
                .tag(p)
            }

            NavigationStack {
                List {
                    Section("More") {
                        NavigationLink {
                            pageHost(.logs)
                                .navigationTitle(Page.logs.title)
                                .navigationBarTitleDisplayMode(.inline)
                        } label: {
                            Label(Page.logs.title, systemImage: Page.logs.icon)
                        }
                        NavigationLink {
                            pageHost(.settings)
                                .navigationTitle(Page.settings.title)
                                .navigationBarTitleDisplayMode(.inline)
                        } label: {
                            Label(Page.settings.title, systemImage: Page.settings.icon)
                        }
                    }
                    Section("Connection") {
                        Button {
                            app.showingConnectionSheet = true
                        } label: {
                            HStack {
                                Label(app.mode.label, systemImage: app.mode.isRemote ? "network" : "cpu")
                                Spacer()
                                statusPill
                            }
                        }
                    }
                }
                .navigationTitle("More")
            }
            .tabItem {
                Label("More", systemImage: "ellipsis.circle")
            }
            .tag(Page.settings)
        }
    }

    @ViewBuilder
    private func pageHost(_ p: Page) -> some View {
        if let client = app.client {
            switch p {
            case .hub: HubPage(client: client)
            case .shell: ShellPage(client: client)
            case .procs: ProcessesPage(client: client)
            case .sql: SQLPage(client: client)
            case .files: FilesPage(client: client)
            case .logs: LogsPage(client: client)
            case .settings: SettingsPage(client: client)
            }
        } else {
            connectionPlaceholder
        }
    }

    private var connectionPlaceholder: some View {
        VStack(spacing: 14) {
            switch app.connection {
            case .idle, .connecting(let msg):
                ProgressView()
                Text(msg.isEmpty ? "Connecting…" : msg)
                    .font(.subheadline)
                    .foregroundStyle(Color.gdDim)
                    .multilineTextAlignment(.center)
            case .failed(let err):
                Image(systemName: "exclamationmark.triangle")
                    .font(.largeTitle)
                    .foregroundStyle(Color.gdWarn)
                Text("GoDeep Not Connected")
                    .font(.headline)
                Text(err)
                    .font(.footnote)
                    .foregroundStyle(Color.gdDim)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal)
                HStack(spacing: 12) {
                    Button("Retry") {
                        Task { await app.connect() }
                    }
                    .buttonStyle(.borderedProminent)
                    Button("Connection…") {
                        app.showingConnectionSheet = true
                    }
                    .buttonStyle(.bordered)
                }
            case .connected:
                ProgressView()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .padding()
        .background(Color.gdGround)
    }

    private var statusButton: some View {
        Button {
            app.showingConnectionSheet = true
        } label: {
            statusPill
        }
    }

    @ViewBuilder
    private var statusPill: some View {
        switch app.connection {
        case .connected:
            Pill(text: app.mode.isRemote ? "remote" : "local", tint: .gdOK)
        case .connecting:
            Pill(text: "connecting", tint: .gdWarn)
        case .failed:
            Pill(text: "offline", tint: .gdError)
        case .idle:
            Pill(text: "idle", tint: .gdDim)
        }
    }
}

struct ConnectionSheet: View {
    @EnvironmentObject var app: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var useRemote = false
    @State private var host = "127.0.0.1"
    @State private var portText = "5643"

    var body: some View {
        NavigationStack {
            Form {
                Section("Target") {
                    Picker("Mode", selection: $useRemote) {
                        Text("Embedded Kernel (On-Device)").tag(false)
                        Text("Remote GoDeep (TCP hostipc)").tag(true)
                    }
                    .pickerStyle(.inline)
                }
                if useRemote {
                    Section("Remote Endpoint") {
                        TextField("Host or IP", text: $host)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .keyboardType(.URL)
                        TextField("Port (default 5643)", text: $portText)
                            .keyboardType(.numberPad)
                    }
                }
                Section("Status") {
                    LabeledContent("Active", value: app.mode.label)
                    if let ping = app.ping {
                        LabeledContent("Platform", value: "\(ping.goos)/\(ping.goarch)")
                        LabeledContent("Go", value: ping.go_version)
                        LabeledContent("Version", value: ping.version)
                    }
                }
            }
            .navigationTitle("Connection")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Connect") {
                        let next: ConnectionMode
                        if useRemote {
                            let h = host.trimmingCharacters(in: .whitespacesAndNewlines)
                            let p = UInt16(portText.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 5643
                            next = .remote(host: h.isEmpty ? "127.0.0.1" : h, port: p)
                        } else {
                            next = .embedded
                        }
                        dismiss()
                        Task { await app.switchMode(next) }
                    }
                }
            }
            .onAppear {
                switch app.mode {
                case .embedded:
                    useRemote = false
                case .remote(let h, let p):
                    useRemote = true
                    host = h
                    portText = String(p)
                }
            }
        }
    }
}
