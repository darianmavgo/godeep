import GoDeepKit
import SwiftUI

struct ProcessesPage: View {
    var client: HostIPCClient
    @State private var procs: [ProcInfo] = []
    @State private var search = ""
    @State private var error: String?
    @State private var killTarget: ProcInfo?

    private var filtered: [ProcInfo] {
        let q = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let list = q.isEmpty ? procs : procs.filter {
            $0.name.localizedCaseInsensitiveContains(q) ||
            String($0.numeric_pid).contains(q) ||
            $0.state.localizedCaseInsensitiveContains(q)
        }
        return list
    }

    var body: some View {
        List {
            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
            }
            ForEach(filtered, id: \.numeric_pid) { proc in
                NavigationLink {
                    GoroutinesDetailView(client: client, proc: proc)
                } label: {
                    HStack {
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 6) {
                                Text(proc.name)
                                    .font(.subheadline.weight(.medium))
                                Text("pid \(proc.numeric_pid)")
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(Color.gdDim)
                            }
                            Text("\(proc.state) · \(proc.uptime) · \(proc.goroutine_states)")
                                .font(.caption2)
                                .foregroundStyle(Color.gdDim)
                                .lineLimit(1)
                        }
                        Spacer()
                        Pill(text: "\(proc.goroutines) g", tint: .gdAccent)
                    }
                }
                .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                    if proc.killable && proc.numeric_pid > 1 {
                        Button("Kill", role: .destructive) {
                            killTarget = proc
                        }
                    }
                }
            }
        }
        .searchable(text: $search, prompt: "Filter processes")
        .refreshable { await load() }
        .task { await load() }
        .confirmationDialog(
            "Kill \(killTarget?.name ?? "process") (pid \(killTarget?.numeric_pid ?? 0))?",
            isPresented: Binding(get: { killTarget != nil }, set: { if !$0 { killTarget = nil } }),
            titleVisibility: .visible
        ) {
            Button("Kill Process", role: .destructive) {
                if let p = killTarget {
                    Task {
                        do {
                            try await client.call("proc.kill", PIDParams(pid: p.numeric_pid))
                            await load()
                        } catch {
                            self.error = error.localizedDescription
                        }
                    }
                }
            }
        }
    }

    private func load() async {
        do {
            let list = try await client.call("proc.list", as: [ProcInfo]?.self) ?? []
            procs = list.sorted { $0.goroutines > $1.goroutines }
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct GoroutinesDetailView: View {
    var client: HostIPCClient
    var proc: ProcInfo
    @State private var goroutines: [GoroutineInfo] = []
    @State private var error: String?

    var body: some View {
        List {
            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
            }
            ForEach(goroutines, id: \.gid) { g in
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text("g\(g.gid)")
                            .font(.caption.weight(.semibold).monospacedDigit())
                        Pill(text: g.state, tint: g.state == "running" ? .gdOK : .gdDim)
                        if !g.waiting.isEmpty {
                            Text(g.waiting)
                                .font(.caption2)
                                .foregroundStyle(Color.gdDim)
                        }
                    }
                    Text(g.function)
                        .font(.system(size: 12, design: .monospaced))
                        .lineLimit(3)
                }
                .padding(.vertical, 2)
            }
        }
        .navigationTitle("\(proc.name) (\(proc.numeric_pid))")
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        do {
            goroutines = try await client.call("proc.goroutines", PIDParams(pid: proc.numeric_pid), as: [GoroutineInfo]?.self) ?? []
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}
