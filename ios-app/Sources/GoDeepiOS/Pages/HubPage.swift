import GoDeepKit
import SwiftUI

struct HubPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @State private var procs: [ProcInfo] = []
    @State private var error: String?

    private let columns = [
        GridItem(.adaptive(minimum: 155), spacing: 10)
    ]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                headerCard
                vitalsGrid
                busiestSection
            }
            .padding()
        }
        .background(Color.gdGround)
        .refreshable {
            await refresh()
        }
        .task {
            await refresh()
        }
    }

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(app.catalog?.board ?? "GoDeep Kernel")
                        .font(.headline)
                    if let ping = app.ping {
                        Text("\(ping.goos)/\(ping.goarch) · \(ping.go_version)")
                            .font(.caption)
                            .foregroundStyle(Color.gdDim)
                    }
                }
                Spacer()
                Pill(text: app.mode.label, tint: .gdAccent)
            }
            if let ping = app.ping {
                HStack(spacing: 12) {
                    Text("Version \(ping.version)")
                    Text("PID \(ping.host_pid)")
                    Text("Channel: \(client.socketPath)")
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                .font(.caption2.monospaced())
                .foregroundStyle(Color.gdDim)
            }
        }
        .padding(12)
        .background(RoundedRectangle(cornerRadius: 12).fill(Color.gdPage))
        .overlay(RoundedRectangle(cornerRadius: 12).stroke(Color.gdRule))
    }

    private var vitalsGrid: some View {
        let t = app.telemetry
        let cards: [(String, String, String, [Double])] = [
            ("Uptime", t.map { CellFormat.duration(ms: Double($0.uptime_ms)) } ?? "–", "clock",
             app.telemetryHistory.suffix(60).map { Double($0.1.uptime_ms) }),
            ("Processes", t.map { String($0.proc_count) } ?? "–", "cpu",
             app.telemetryHistory.suffix(60).map { Double($0.1.proc_count) }),
            ("Goroutines", t.map { String($0.goroutines) } ?? "–", "point.3.connected.trianglepath.dotted",
             app.telemetryHistory.suffix(60).map { Double($0.1.goroutines) }),
            ("Heap", t.map { CellFormat.byteSize(Int64($0.heap_bytes)) } ?? "–", "memorychip",
             app.telemetryHistory.suffix(60).map { Double($0.1.heap_bytes) }),
            ("GC Cycles", t.map { String($0.gc_cycles) } ?? "–", "arrow.3.trianglepath",
             app.telemetryHistory.suffix(60).map { Double($0.1.gc_cycles) }),
            ("Cores", t.map { String($0.gomaxprocs) } ?? "–", "square.grid.3x3",
             app.telemetryHistory.suffix(60).map { Double($0.1.gomaxprocs) }),
        ]

        return VStack(alignment: .leading, spacing: 8) {
            SectionHeader(title: "Vitals")
            LazyVGrid(columns: cards.isEmpty ? [] : columns, spacing: 10) {
                ForEach(cards, id: \.0) { title, value, icon, series in
                    VStack(alignment: .leading, spacing: 6) {
                        Label(title, systemImage: icon)
                            .font(.caption)
                            .foregroundStyle(Color.gdDim)
                        Text(value)
                            .font(.title2.weight(.semibold).monospacedDigit())
                        Sparkline(values: series)
                            .frame(height: 18)
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(RoundedRectangle(cornerRadius: 10).fill(Color.gdPage))
                    .overlay(RoundedRectangle(cornerRadius: 10).stroke(Color.gdRule))
                }
            }
        }
    }

    private var busiestSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                SectionHeader(title: "Busiest Processes")
                Spacer()
                Button("All") {
                    app.page = .procs
                }
                .font(.caption.weight(.semibold))
            }

            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
            }

            VStack(spacing: 0) {
                ForEach(Array(procs.prefix(8).enumerated()), id: \.element.numeric_pid) { idx, p in
                    if idx > 0 { Divider() }
                    HStack {
                        Text("\(p.numeric_pid)")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(Color.gdDim)
                            .frame(width: 34, alignment: .trailing)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(p.name)
                                .font(.subheadline.weight(.medium))
                                .lineLimit(1)
                            Text("\(p.state) · \(p.uptime)")
                                .font(.caption2)
                                .foregroundStyle(Color.gdDim)
                        }
                        Spacer()
                        Pill(text: "\(p.goroutines) g", tint: .gdAccent)
                    }
                    .padding(.horizontal, 12)
                    .padding(.vertical, 9)
                }
            }
            .background(RoundedRectangle(cornerRadius: 12).fill(Color.gdPage))
            .overlay(RoundedRectangle(cornerRadius: 12).stroke(Color.gdRule))
        }
    }

    private func refresh() async {
        await app.refreshCatalog()
        do {
            let list = try await client.call("proc.list", as: [ProcInfo]?.self) ?? []
            procs = list.sorted { $0.goroutines > $1.goroutines }
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}
