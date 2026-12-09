import AppKit
import GoDeepKit
import SwiftUI

// MARK: Command → Table

/// Runs any godeep shell command (exec.run) and shows its output as a
/// table: JSON, TSV, CSV, key: value and aligned columns are recognised
/// (TextTable), so `ps`, `lsdev`, `df`, `ports`, `irqstat`… become sortable,
/// filterable, groupable grids. Watch re-runs it on a timer.
struct CommandTablePage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @AppStorage("run.command") private var command = "ps"
    @State private var raw = ""
    @State private var shape = ""
    @State private var showRaw = false
    @State private var running = false
    @State private var exitInfo = ""
    @State private var history: [String] = UserDefaults.standard.stringArray(forKey: "run.history") ?? []

    var body: some View {
        let g = app.grid("run")
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: "chevron.right").foregroundStyle(Color.gdAccent)
                TextField("a godeep command, e.g. ps, lsdev, df, ports, irqstat, ls -l host:", text: $command)
                    .textFieldStyle(.plain)
                    .font(.system(size: 14, design: .monospaced))
                    .onSubmit { Task { await run(g) } }
                if running { ProgressView().controlSize(.small) }
                Button("Run") { Task { await run(g) } }.keyboardShortcut(.return, modifiers: .command)
                Menu("History") {
                    ForEach(history, id: \.self) { h in Button(h) { command = h; Task { await run(g) } } }
                }
                .fixedSize()
                Menu("Try") {
                    ForEach(["ps", "top -n 1", "lsdev", "df", "lsblk", "ports", "irqstat", "jobs", "mem", "uptime", "ls -l host:", "settings", "ifconfig"], id: \.self) { c in
                        Button(c) { command = c; Task { await run(g) } }
                    }
                }
                .fixedSize()
            }
            .padding(10)
            .background(Color.gdPage)
            Divider()
            if showRaw {
                ScrollView([.vertical, .horizontal]) {
                    Text(raw).font(.system(size: 12, design: .monospaced)).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .topLeading).padding(8)
                }
            } else {
                TableBrowser(model: g, title: command.isEmpty ? "Output" : command, refresh: { await run(g) }) {
                    if !shape.isEmpty { Pill(text: "parsed: \(shape)") }
                    if !exitInfo.isEmpty { Pill(text: exitInfo, tint: exitInfo.hasPrefix("exit 0") ? .gdOK : .gdError) }
                }
            }
            HStack {
                Toggle("Raw output", isOn: $showRaw).toggleStyle(.switch).controlSize(.small)
                Spacer()
                Text("Output is parsed as JSON, TSV, CSV, key: value or aligned columns; set the refresh arrow to watch.")
                    .font(.system(size: 11)).foregroundStyle(Color.gdDim)
            }
            .padding(.horizontal, 10).padding(.vertical, 4)
            .background(Color.gdHead)
        }
        .task {
            if let c = app.pendingCommand {
                command = c
                app.pendingCommand = nil
                await run(g)
            } else if g.loadedAt == nil {
                await run(g)
            }
        }
        .onChange(of: app.pendingCommand) { _, c in
            if let c { command = c; app.pendingCommand = nil; Task { await run(g) } }
        }
    }

    private func run(_ g: GridModel) async {
        let cmd = command.trimmingCharacters(in: .whitespaces)
        guard !cmd.isEmpty, !running else { return }
        running = true
        defer { running = false }
        history.removeAll { $0 == cmd }
        history.insert(cmd, at: 0)
        history = Array(history.prefix(40))
        UserDefaults.standard.set(history, forKey: "run.history")
        let t0 = Date()
        do {
            let st = try client.open("exec.run", ExecParams(cmd: cmd))
            var out = Data()
            var result: ExecResult?
            for await ev in st.events {
                switch ev {
                case .data(let d): out.append(d)
                case .response(let r):
                    if r.ok { result = try? r.decode(ExecResult.self) } else { g.error = r.error }
                case .closed: break
                }
            }
            raw = TextTable.stripANSI(String(decoding: out, as: UTF8.self))
            let (t, s) = TextTable.parse(raw)
            shape = s.rawValue
            exitInfo = result.map { r in
                var s = "exit \(r.exit_code) · \(r.duration_ms) ms"
                if let e = r.error_text, !e.isEmpty { s += " · \(e)" }
                return s
            } ?? ""
            if g.source.columns.map(\.name) != t.columns.map(\.name) {
                g.mode = .rows
                g.sortKeys = []
                g.hidden = []
            }
            g.setSource(t, ms: Int64(Date().timeIntervalSince(t0) * 1000))
        } catch {
            g.setError(error)
        }
    }
}

// MARK: Shell

/// A godeep shell on tty.open, as the Linux and Windows windows have one.
/// The input line is local (echo off), with history and Tab completion.
struct ShellPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @StateObject private var session = ShellSession()
    @State private var line = ""
    @FocusState private var focused: Bool

    var body: some View {
        VStack(spacing: 0) {
            ScrollViewReader { proxy in
                ScrollView {
                    Text(session.transcript)
                        .font(.system(size: 12.5, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .topLeading)
                        .padding(10)
                    Color.clear.frame(height: 1).id("end")
                }
                .background(Color.gdPage)
                .onChange(of: session.transcript) { _, _ in proxy.scrollTo("end", anchor: .bottom) }
            }
            Divider()
            HStack(spacing: 6) {
                Text("godeep$").font(.system(size: 13, design: .monospaced)).foregroundStyle(Color.gdAccent)
                TextField("", text: $line)
                    .textFieldStyle(.plain)
                    .font(.system(size: 13, design: .monospaced))
                    .focused($focused)
                    .onSubmit { session.send(line); line = "" }
                    .onKeyPress(.upArrow) { line = session.history(-1, current: line); return .handled }
                    .onKeyPress(.downArrow) { line = session.history(1, current: line); return .handled }
                    .onKeyPress(.tab) { complete(); return .handled }
                Button("⌃C") { session.interrupt() }.help("Interrupt the running command")
                Button("As table") { app.run(session.lastCommand) }
                    .disabled(session.lastCommand.isEmpty)
                    .help("Run the last command in Command → Table")
                Button("Clear") { session.transcript = "" }.keyboardShortcut("l", modifiers: .control)
            }
            .padding(8)
            .background(Color.gdHead)
        }
        .onAppear {
            session.start(client)
            focused = true
        }
    }

    private func complete() {
        let l = line
        Task {
            guard let r = try? await client.call("tty.complete", CompleteParams(line: l), as: CompleteResult.self),
                  let cands = r.candidates, !cands.isEmpty else { return }
            let start = l.index(l.startIndex, offsetBy: min(max(0, r.start), l.count))
            if cands.count == 1 {
                line = String(l[..<start]) + cands[0] + (cands[0].hasSuffix("/") ? "" : " ")
            } else {
                // The longest common prefix, and the choices in the transcript.
                var p = cands[0]
                for c in cands.dropFirst() { while !c.hasPrefix(p) { p.removeLast() } }
                line = String(l[..<start]) + p
                session.transcript += cands.joined(separator: "  ") + "\n"
            }
        }
    }
}

@MainActor
final class ShellSession: ObservableObject {
    @Published var transcript = ""
    private var stream: IPCStream?
    private var past: [String] = UserDefaults.standard.stringArray(forKey: "shell.history") ?? []
    private var cursor = 0
    private(set) var lastCommand = ""

    func start(_ c: HostIPCClient) {
        guard stream == nil else { return }
        do {
            let st = try c.open("tty.open", ["cols": 140, "rows": 48, "echo": false] as [String: AnyCodable])
            stream = st
            Task {
                for await ev in st.events {
                    switch ev {
                    case .data(let d): append(String(decoding: d, as: UTF8.self))
                    case .response(let r): if !r.ok { append("tty.open: \(r.error)\n") }
                    case .closed: append("\n[shell exited]\n")
                    }
                }
                stream = nil
            }
        } catch {
            append("tty.open: \(error.localizedDescription)\n")
        }
    }

    private func append(_ s: String) {
        let clean = TextTable.stripANSI(s).replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "")
        transcript += clean
        if transcript.count > 400_000 { transcript = String(transcript.suffix(300_000)) }
    }

    func send(_ line: String) {
        transcript += "godeep$ \(line)\n"
        let t = line.trimmingCharacters(in: .whitespaces)
        if !t.isEmpty {
            lastCommand = t
            past.removeAll { $0 == t }
            past.append(t)
            if past.count > 200 { past.removeFirst() }
            UserDefaults.standard.set(past, forKey: "shell.history")
        }
        cursor = past.count
        stream?.write(line + "\n")
    }

    func interrupt() { stream?.write(Data([3])) }

    func history(_ dir: Int, current: String) -> String {
        guard !past.isEmpty else { return current }
        cursor = max(0, min(past.count, cursor + dir))
        return cursor < past.count ? past[cursor] : ""
    }
}

/// tty.open's params mix ints and a bool.
enum AnyCodable: Encodable, ExpressibleByIntegerLiteral, ExpressibleByBooleanLiteral {
    case int(Int), bool(Bool)
    init(integerLiteral v: Int) { self = .int(v) }
    init(booleanLiteral v: Bool) { self = .bool(v) }
    func encode(to e: Encoder) throws {
        var c = e.singleValueContainer()
        switch self {
        case .int(let i): try c.encode(i)
        case .bool(let b): try c.encode(b)
        }
    }
}

// MARK: Kernel Log

/// klog as a table (dmesg.subscribe): the backlog, then each new line.
/// Group by subsystem to see who is talking.
struct KernelLogPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @StateObject private var feed = LogFeed()

    var body: some View {
        let g = app.grid("logs")
        TableBrowser(model: g, title: "Kernel Log") {
            Button("By subsystem") { g.mode = .grouped(["subsystem"], .count) }
            Pill(text: feed.live ? "live" : "stopped", tint: feed.live ? .gdOK : .gdWarn)
        }
        .onAppear {
            if g.sortKeys.isEmpty { g.sortKeys = [SortKey("seq", ascending: false)] }
            feed.start(client, into: g)
        }
        .onDisappear { feed.stop() }
    }
}

@MainActor
final class LogFeed: ObservableObject {
    @Published var live = false
    private var task: Task<Void, Never>?

    func start(_ c: HostIPCClient, into g: GridModel) {
        stop()
        task = Task {
            guard let st = try? c.open("dmesg.subscribe") else { return }
            live = true
            var rows: [[String]] = []
            var lastFlush = Date.distantPast
            var pending = false
            for await line in st.events.lines() {
                rows.append(KernelLog.row(line, seq: rows.count + 1))
                pending = true
                // Batch: a burst of lines repaints the grid a few times a second, not per line.
                if Date().timeIntervalSince(lastFlush) > 0.25 {
                    g.setSource(DataTable(names: KernelLog.columns, rows: rows))
                    lastFlush = Date()
                    pending = false
                } else if pending {
                    let snapshot = rows
                    Task { @MainActor in
                        try? await Task.sleep(nanoseconds: 300_000_000)
                        if g.source.rowCount < snapshot.count { g.setSource(DataTable(names: KernelLog.columns, rows: snapshot)) }
                    }
                }
            }
            live = false
            st.cancel()
        }
    }

    func stop() {
        task?.cancel()
        task = nil
        live = false
    }
}
