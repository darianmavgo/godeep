import GoDeepKit
import SwiftUI

struct LogsPage: View {
    var client: HostIPCClient
    @StateObject private var feed = LogFeed()
    @State private var search = ""
    @State private var paused = false

    private var visibleRows: [LogRow] {
        let q = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let src = feed.rows.reversed()
        if q.isEmpty { return Array(src) }
        return src.filter {
            $0.subsystem.localizedCaseInsensitiveContains(q) ||
            $0.message.localizedCaseInsensitiveContains(q)
        }
    }

    var body: some View {
        List(visibleRows) { row in
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text("#\(row.seq)")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(Color.gdDim)
                    if !row.time.isEmpty {
                        Text(row.time)
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(Color.gdDim)
                    }
                    if !row.subsystem.isEmpty {
                        Pill(text: row.subsystem, tint: .gdAccent)
                    }
                }
                Text(row.message)
                    .font(.system(size: 12, design: .monospaced))
                    .textSelection(.enabled)
            }
            .padding(.vertical, 2)
        }
        .searchable(text: $search, prompt: "Filter kernel log")
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button(paused ? "Resume" : "Pause") {
                    paused.toggle()
                    if paused {
                        feed.stop()
                    } else {
                        feed.start(client)
                    }
                }
                Button("Clear") {
                    feed.rows.removeAll()
                }
            }
        }
        .onAppear {
            if !paused { feed.start(client) }
        }
        .onDisappear {
            feed.stop()
        }
    }
}

private struct LogRow: Identifiable {
    let seq: Int
    let time: String
    let subsystem: String
    let message: String
    var id: Int { seq }
}

@MainActor
private final class LogFeed: ObservableObject {
    @Published var rows: [LogRow] = []
    private var task: Task<Void, Never>?

    func start(_ client: HostIPCClient) {
        stop()
        task = Task {
            guard let st = try? client.open("dmesg.subscribe") else { return }
            for await line in st.events.lines() {
                if Task.isCancelled { break }
                let parsed = KernelLog.row(line, seq: rows.count + 1)
                let row = LogRow(
                    seq: Int(parsed[0]) ?? (rows.count + 1),
                    time: parsed[1],
                    subsystem: parsed[2],
                    message: parsed[3]
                )
                rows.append(row)
                if rows.count > 2000 {
                    rows.removeFirst(rows.count - 1500)
                }
            }
            st.cancel()
        }
    }

    func stop() {
        task?.cancel()
        task = nil
    }
}
