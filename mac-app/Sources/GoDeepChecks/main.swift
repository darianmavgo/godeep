// godeep-checks: GoDeepKit's tests, as an executable (Command Line Tools
// have neither XCTest nor Swift Testing).
//
//   swift run godeep-checks            pure logic, then the real daemon
//   swift run godeep-checks --unit     pure logic only
//   swift run godeep-checks --repeat 50
//
// The daemon checks start the real `godeep --tray` (GODEEP_BIN, or the
// checkout's bin/darwin-<arch>/godeep) in a private TMPDIR, so they never
// touch a daemon you are running, and talk hostipc to it over the real
// Unix socket. Nothing here stands in for godeep.
import Foundation
import GoDeepKit

nonisolated(unsafe) var failures = 0
nonisolated(unsafe) var passes = 0

func check(_ cond: @autoclosure () -> Bool, _ msg: String, file: String = #fileID, line: Int = #line) {
    if cond() { passes += 1 } else { failures += 1; print("FAIL \(file):\(line): \(msg)") }
}

func eq<T: Equatable>(_ a: T, _ b: T, _ what: String, file: String = #fileID, line: Int = #line) {
    check(a == b, "\(what): got \(a), want \(b)", file: file, line: line)
}

// MARK: Pure logic

func frameChecks() {
    let f = Frame(streamID: 0x01020304, kind: .data, payload: Data("hi".utf8))
    let e = f.encoded()
    eq(Array(e.prefix(9)), [0, 0, 0, 2, 1, 2, 3, 4, 3], "frame header")
    var d = FrameDecoder()
    // Byte at a time: frames only come out whole.
    var got: [Frame] = []
    for b in e + Frame(streamID: 7, kind: .close).encoded() {
        d.append(Data([b]))
        while let x = try! d.next() { got.append(x) }
    }
    eq(got, [f, Frame(streamID: 7, kind: .close)], "decoded frames")
    // An unknown kind is skipped.
    var raw = Frame(streamID: 1, kind: .data, payload: Data("x".utf8)).encoded()
    raw[8] = 99
    d.append(raw + Frame(streamID: 3, kind: .response, payload: Data("{}".utf8)).encoded())
    eq(try! d.next()?.streamID, 3, "unknown kind skipped")
    // A length no server sends is an error.
    var bad = FrameDecoder()
    bad.append(Data([0xff, 0xff, 0xff, 0xff, 0, 0, 0, 1, 3]))
    check((try? bad.next()) == nil, "oversized frame accepted")
}

func requestChecks() {
    let p = String(decoding: try! HostIPCClient.requestPayload("exec.run", ExecParams(cmd: "ps")), as: UTF8.self)
    check(p.contains("\"method\":\"exec.run\"") && p.contains("\"cmd\":\"ps\""), "request payload \(p)")
    let q = String(decoding: try! HostIPCClient.requestPayload("daemon.ping", NoParams()), as: UTF8.self)
    eq(q, "{\"method\":\"daemon.ping\"}", "no params")
    let r = IPCResponse(payload: Data(#"{"ok":true,"result":{"start":3,"candidates":["ls","lsdev"]}}"#.utf8))
    eq((try? r.decode(CompleteResult.self))?.candidates ?? [], ["ls", "lsdev"], "response decode")
    let bad = IPCResponse(payload: Data(#"{"ok":false,"error":"unknown method \"x\""}"#.utf8))
    check(!bad.ok && bad.error == "unknown method \"x\"", "error response")
}

let procs = DataTable(names: ["pid", "name", "state", "goroutines", "heap_bytes"], rows: [
    ["1", "initd", "running", "3", "2048"],
    ["2", "sh", "waiting", "12", "1048576"],
    ["10", "sshd", "running", "7", "512"],
    ["3", "httpd", "running", "40", "NULL"],
])

func tableChecks() {
    eq(procs.columns.map(\.kind), [.integer, .text, .text, .integer, .integer], "inferred kinds")
    eq(procs.sorted(by: [SortKey("pid")]).column("pid"), ["1", "2", "3", "10"], "numeric sort")
    eq(procs.sorted(by: [SortKey("goroutines", ascending: false)]).column("name"), ["httpd", "sh", "sshd", "initd"], "desc sort")
    eq(procs.sorted(by: [SortKey("state"), SortKey("pid", ascending: false)]).column("pid"), ["10", "3", "1", "2"], "multi-key sort")
    eq(procs.sorted(by: [SortKey("heap_bytes")]).column("name").first, "httpd", "NULL sorts first")
    let names = DataTable(names: ["n"], rows: [["proc10"], ["proc2"], ["Proc1"]])
    eq(names.sorted(by: [SortKey("n")]).column("n"), ["Proc1", "proc2", "proc10"], "natural text sort")

    func f(_ s: String) -> [String] { procs.filtered(TableFilter(s)).column("name") }
    eq(f("run"), ["initd", "sshd", "httpd"], "any-column contains")
    eq(f("-run"), ["sh"], "negated")
    eq(f("state:wait"), ["sh"], "column contains")
    eq(f("goroutines>=7"), ["sh", "sshd", "httpd"], "numeric >=")
    eq(f("gor>10 state=running"), ["httpd"], "prefix column + and")
    eq(f("name~^s"), ["sh", "sshd"], "regex")
    eq(f("pid=1 | pid=10"), ["initd", "sshd"], "or")
    eq(f("heap:"), ["httpd"], "empty or NULL")
    eq(f("-heap:"), ["initd", "sh", "sshd"], "not empty")
    eq(f("nosuch:x"), [], "missing column matches nothing")
    eq(f("name:'s'"), ["sh", "sshd"], "quoted value")
    eq(f(""), ["initd", "sh", "sshd", "httpd"], "empty filter")

    let g = procs.grouped(by: ["state"])
    eq(g.columns.map(\.name), ["state", "count", "sum(pid)", "sum(goroutines)", "sum(heap_bytes)"], "group columns")
    eq(g.rows.first, ["running", "3", "14", "50", "2560"], "group running")
    eq(procs.grouped(by: ["state"], aggregate: .max).rows.last?[3], "12", "group max")

    let p = procs.pivot(rows: "state", columns: "name")
    eq(p.columns.count, 1 + 4 + 1, "pivot width")
    eq(p.rows.last?.last, "4", "pivot grand total")
    let pm = procs.pivot(rows: "state", columns: "state", measure: "goroutines", aggregate: .sum)
    eq(pm.rows.first(where: { $0[0] == "running" })?.last, "50", "pivot measure total")
    let capped = DataTable(names: ["k", "v"], rows: (0..<10).map { ["a", "v\($0 % 5)"] } + [["a", "rare"]])
        .pivot(rows: "k", columns: "v", maxColumns: 5)
    check(capped.columns.contains { $0.name == "(other)" }, "pivot folds rare columns")

    let st = procs.columnStats()
    eq(st.rowCount, 5, "stats rows")
    let heap = st.rows[4]
    eq([heap[0], heap[3], heap[4], heap[5], heap[6]], ["heap_bytes", "1", "3", "512", "1048576"], "stats heap")
    eq(DataTable.summarize(["1", "2", "x"]), "3 cells · sum 3 · avg 1.5 · min 1 · max 2", "summary")

    eq(procs.record(1).rows[1], ["name", "sh"], "record")
    eq(procs.selecting(["name", "pid"]).transposed().columns.map(\.name), ["name", "initd", "sh", "sshd", "httpd"], "transpose")

    let csv = DataTable(names: ["a", "b"], rows: [["x,y", "say \"hi\""]]).export(.csv)
    eq(csv, "a,b\n\"x,y\",\"say \"\"hi\"\"\"\n", "csv quoting")
    let md = procs.selecting(["pid"]).export(.markdown)
    check(md.hasPrefix("| pid |\n|---:|\n| 1 |"), "markdown \(md)")
    check(procs.export(.json).contains("\"heap_bytes\" : null"), "json null")
}

func textTableChecks() {
    let ps = """
    PID  PPID NAME          STATE    UPTIME  G  GOROUTINE STATES
    1    0    initd         running  1m2s    3  1 select, 2 syscall
    12   1    sh            waiting  10s     4  4 select
    130  12   averylongname running  1s      1  1 IO wait
    """
    let (t, shape) = TextTable.parse(ps)
    eq(shape, .columns, "ps shape")
    eq(t.columns.map(\.name), ["PID", "PPID", "NAME", "STATE", "UPTIME", "G", "GOROUTINE STATES"], "ps header")
    eq(t.rows[2], ["130", "12", "averylongname", "running", "1s", "1", "1 IO wait"], "ragged row")
    eq(t.rows[0].last, "1 select, 2 syscall", "two-word header column")
    eq(t.columns[0].kind, .integer, "ps pid kind")

    let (j, js) = TextTable.parse("{\"a\":1,\"b\":\"x\"}\n{\"a\":2,\"b\":\"y\"}\n")
    eq(js, .json, "json lines")
    eq(j.column("a"), ["1", "2"], "json values")

    let (c, cs) = TextTable.parse("name,size\nfoo,10\n\"b,ar\",20\n")
    eq(cs, .csv, "csv shape")
    eq(c.column("name"), ["foo", "b,ar"], "csv values")

    let (kv, ks) = TextTable.parse("version: 0.9\nboard: hosted\ncpus: 8\n")
    eq(ks, .keyValue, "kv shape")
    eq(kv.rows[2], ["cpus", "8"], "kv row")

    let (l, ls) = TextTable.parse("hello world, this is prose.\n")
    eq(ls, .lines, "prose")
    eq(l.rowCount, 1, "prose rows")

    eq(TextTable.stripANSI("\u{1b}[1;32mok\u{1b}[0m"), "ok", "ansi")

    eq(KernelLog.row("[     0.000] sshd: listening on :22, host key SHA256:x", seq: 3),
       ["3", "0.000", "sshd", "listening on :22, host key SHA256:x"], "klog row")
    eq(KernelLog.row("type 'help' for commands: now", seq: 4), ["4", "", "", "type 'help' for commands: now"], "klog plain")
}

func formatChecks() {
    eq(CellFormat.kind(forColumn: "heap_bytes", columnKind: .integer), .size, "bytes kind")
    eq(CellFormat.pretty("1048576", kind: .size), "1.0 MB", "size")
    eq(CellFormat.pretty("420", kind: .mode), "rw-r--r-- (644)", "mode")
    eq(CellFormat.pretty("1500", kind: .millis), "1.50 s", "millis")
    eq(CellFormat.kind(forColumn: "uptime_ms", columnKind: .integer), .millis, "ms kind")
    eq(CellFormat.pretty("{\"b\":2,\"a\":\"x\"}", kind: .json), "a: x · b: 2", "json summary")
    eq(ControlSocket.path(environment: ["TMPDIR": "/var/folders/x/T/"]), "/var/folders/x/T/godeep/control.sock", "socket path")
    let lockDir = "/tmp/gdlock-\(getpid())"
    do {
        let first = UIInstanceLock.acquire(directory: lockDir)
        check(first != nil, "first UI lock")
        check(UIInstanceLock.acquire(directory: lockDir) == nil, "second UI refused while the first runs")
        _ = first
    }
    check(UIInstanceLock.acquire(directory: lockDir) != nil, "UI lock free again after release")
    try? FileManager.default.removeItem(atPath: lockDir)
    eq(ControlSocket.path(environment: [:]), "/tmp/godeep-\(getuid())/control.sock", "socket fallback")
}

// MARK: The real daemon

func daemonChecks() async {
    let tmp = "/tmp/gdchk-\(getpid())"
    try? FileManager.default.createDirectory(atPath: tmp, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    defer { try? FileManager.default.removeItem(atPath: tmp) }
    var env = ProcessInfo.processInfo.environment
    env["TMPDIR"] = tmp
    env["GODEEP_HOST_DIR"] = tmp
    var launcher = DaemonLauncher(environment: env)
    launcher.startTimeout = 30
    guard let exe = launcher.daemonExecutable() else {
        print("SKIP daemon checks: no godeep binary (make hosted, or set GODEEP_BIN)")
        return
    }
    print("daemon: \(exe) in \(tmp)")
    let client: HostIPCClient
    do {
        client = try await launcher.connect()
    } catch {
        check(false, "connect: \(error.localizedDescription)")
        print(String((try? String(contentsOfFile: launcher.logPath, encoding: .utf8))?.suffix(2000) ?? ""))
        return
    }
    defer { client.close() }

    do {
        let ping = try await client.call("daemon.ping", as: PingResult.self)
        check(ping.host_pid > 0 && ping.host_pid != getpid(), "ping host_pid \(ping.host_pid)")
        eq(ping.goos, "darwin", "daemon goos")

        // A second client while the first is open (the menu and the window).
        let second = try HostIPCClient.connect(path: launcher.socketPath)
        let cat = try await second.call("catalog.get", as: CatalogResult.self)
        second.close()
        check((cat.commands?.count ?? 0) > 20, "catalog commands \(cat.commands?.count ?? 0)")
        let cmdTable = DataTable.from(cat.commands ?? [])
        check(cmdTable.grouped(by: ["category"]).rowCount >= 3, "commands by category")

        let procs = try await client.call("proc.list", as: [ProcInfo].self)
        check(procs.contains { $0.name.contains("init") }, "proc.list has init: \(procs.map(\.name))")
        let pt = DataTable.from(procs)
        eq(pt.columns.first { $0.name == "numeric_pid" }?.kind, .integer, "proc table numeric pid")

        let gs = try await client.call("proc.goroutines", NoParams(), as: [GoroutineInfo].self)
        check(gs.count > 5, "goroutines \(gs.count)")

        // Streamed exec.run: data, close, then the result.
        let st = try client.open("exec.run", ExecParams(cmd: "echo over-the-mac-socket; ps"))
        var out = Data()
        var result: ExecResult?
        for await ev in st.events {
            switch ev {
            case .data(let d): out.append(d)
            case .response(let r): result = try? r.decode(ExecResult.self)
            case .closed: break
            }
        }
        let text = String(decoding: out, as: UTF8.self)
        check(text.contains("over-the-mac-socket"), "exec output \(text.prefix(200))")
        eq(result?.exit_code, 0, "exec exit code")
        let (psTable, _) = TextTable.parse(text.components(separatedBy: "\n").dropFirst().joined(separator: "\n"))
        check(psTable.rowCount >= 3 && psTable.columns.count >= 3, "ps as a table: \(psTable.columns.map(\.name))")

        // SQL against godeep.db (in the private TMPDIR's user data? no: the
        // daemon's own settings store), through the kernel's SQLite.
        let tables = try await client.call("sql.tables", SQLTablesParams(), as: [SQLTableInfo].self)
        check(!tables.isEmpty, "sql.tables")
        let q = try await client.call("sql.query", SQLQueryParams(sql: "select 1 as one, 'two' as two"), as: SQLQueryResult.self)
        eq(q.columns ?? [], ["one", "two"], "sql columns")
        eq(q.rows ?? [], [["1", "two"]], "sql rows")

        let unknown = try await client.callRaw("no.such.method", NoParams())
        check(!unknown.ok && unknown.error.contains("unknown method"), "unknown method: \(unknown.error)")

        // Telemetry streams JSON lines; take two and cancel.
        let tel = try client.open("telemetry.subscribe", TelemetryParams(intervalMs: 250))
        var snaps = 0
        for await line in tel.events.lines() {
            if (try? JSONDecoder().decode(TelemetrySnapshot.self, from: Data(line.utf8))) != nil { snaps += 1 }
            if snaps == 2 { break }
        }
        tel.cancel()
        eq(snaps, 2, "telemetry snapshots")

        // ui.activate with nobody listening, then with a listener.
        let none = try await client.callRaw("ui.activate", UIEvent(event: "open_page", page: "procs"))
        check(none.ok && !String(decoding: none.payload, as: UTF8.self).contains("\"handled\":true"), "activate without UI")
        let listen = try client.open("ui.listen")
        var it = listen.events.lines().makeAsyncIterator()
        try await Task.sleep(nanoseconds: 100_000_000)
        _ = try await client.callRaw("ui.activate", UIEvent(event: "open_page", page: "sql"))
        if let line = await it.next() {
            eq(try? JSONDecoder().decode(UIEvent.self, from: Data(line.utf8)), UIEvent(event: "open_page", page: "sql"), "ui event")
        } else {
            check(false, "ui.listen ended")
        }
        listen.cancel()

        // Only one daemon per user: a second --tray exits at once.
        let p = Process()
        p.executableURL = URL(fileURLWithPath: exe)
        p.arguments = ["--tray"]
        p.environment = env
        try p.run()
        p.waitUntilExit()
        eq(p.terminationStatus, 0, "second daemon exit status")

        // Quit: daemon.shutdown removes the socket.
        try await client.call("daemon.shutdown", NoParams())
        var gone = false
        for _ in 0..<100 where !gone {
            try await Task.sleep(nanoseconds: 50_000_000)
            gone = !FileManager.default.fileExists(atPath: launcher.socketPath)
        }
        check(gone, "socket removed after daemon.shutdown")
    } catch {
        check(false, "daemon: \(error.localizedDescription)")
    }
}

// MARK: Main

let args = CommandLine.arguments
let unitOnly = args.contains("--unit")
var repeats = 1
if let i = args.firstIndex(of: "--repeat"), i + 1 < args.count { repeats = Int(args[i + 1]) ?? 1 }

for _ in 0..<repeats {
    frameChecks()
    requestChecks()
    tableChecks()
    textTableChecks()
    formatChecks()
}
if !unitOnly { await daemonChecks() }
print("\(passes) passed, \(failures) failed")
exit(failures == 0 ? 0 : 1)
