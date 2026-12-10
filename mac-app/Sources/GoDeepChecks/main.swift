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

func uiTargetChecks() {
    let t = UITargetResult(target: "darwin_arm64", fields: ["tray_menu": "Open GoDeep=hub, Shell=shell,bad,=x,Quit GoDeep=!quit", "poll_ms": "150"])
    eq(t.trayMenu.map(\.label), ["Open GoDeep", "Shell", "Quit GoDeep"], "tray_menu labels")
    eq(t.trayMenu.map(\.target), ["hub", "shell", "!quit"], "tray_menu targets")
    eq(t.int("poll_ms"), 150, "int field")
    check(UITargetResult(target: "x", fields: [:]).trayMenu.isEmpty, "no tray_menu")
    eq(UITargetResult(target: "x", fields: ["focus_presets": " cnn.com, ,x.com "]).list("focus_presets"), ["cnn.com", "x.com"], "list field")
    let fr = FocusStatusResult(active: false, remaining_sec: 0, changed: ["cnn.com"], rejected: ["localhost: stays reachable"])
    eq(fr.summary(verb: "Blocked"), "Blocked cnn.com · refused localhost: stays reachable", "focus summary")
}

func remoteSocketChecks() {
    eq(ControlSocket.path(environment: ["GODEEP_CONTROL_SOCKET": "/tmp/gd-remote.sock", "TMPDIR": "/t/"]), "/tmp/gd-remote.sock", "remote socket overrides the local one")
    eq(ControlSocket.path(environment: ["GODEEP_CONTROL_SOCKET": "", "TMPDIR": "/t/"]), "/t/godeep/control.sock", "empty override is the local socket")
    check(DaemonLauncher(environment: ["GODEEP_CONTROL_SOCKET": "/x"]).remote && !DaemonLauncher(environment: [:]).remote, "launcher knows it is remote")
}

func focusFirewallChecks() {
    typealias F = FocusFirewall
    eq(F.publicAddress("172.66.0.227"), "172.66.0.227", "v4 public")
    eq(F.publicAddress("2606:4700:0:0::6810:1"), "2606:4700::6810:1", "v6 canonical")
    eq(F.publicAddress("::ffff:172.66.0.227"), "172.66.0.227", "mapped v4")
    for bad in ["127.0.0.1", "0.0.0.0", "::", "::1", "10.1.2.3", "192.168.1.1", "172.20.0.1", "169.254.1.1", "224.0.0.1",
                "fe80::1", "fd00::1", "ff02::1", "x.com", "1.2.3.0/24", "1.2.3.4; rm -rf /", "1.2.3.4 ", ""] {
        eq(F.publicAddress(bad), nil, "refused address \(bad)")
    }
    eq(try? F.check(["2.2.2.2", "1.1.1.1", "1.1.1.1"]), ["1.1.1.1", "2.2.2.2"], "check sorts and dedupes")
    check((try? F.check(["1.1.1.1", "127.0.0.1"])) == nil, "check refuses the whole list on one bad address")
    eq(F.rules(["1.1.1.1", "2606:4700::6810:1"]),
       "table <godeep_focus> const { 1.1.1.1, 2606:4700::6810:1 }\nblock return out quick proto { tcp, udp } from any to <godeep_focus>\n",
       "rules text matches apps/focus PFRules")
    eq(F.rules([]), "", "no rules for no addresses")
    let on = F.command(checked: ["1.1.1.1"], hostsTmp: "/tmp/x/hosts", hosts: "h", cleared: "it's cleared", endsIn: 90)
    check(on.contains("pfctl -q -a 'com.apple/250.godeep.focus' -f -") && on.contains("pfctl -E") && on.contains("/bin/sleep 90"), "block command loads, enables and schedules the end")
    check(on.contains("'it'\\''s cleared'"), "inline text is shell-quoted")
    check(!on.contains("pkill"), "no pkill -f (it would match the root shell running the command)")
    let off = F.command(checked: [], hostsTmp: "/tmp/x/hosts", hosts: nil, cleared: "", endsIn: 0)
    check(off.contains("-F all") && off.contains("pfctl -q -X") && !off.contains("/bin/cp '/tmp"), "end command empties the anchor, gives back the token, leaves hosts alone when unchanged")
    eq(F.report("x\nrules=1 Status: Enabled").rules, 1, "report rules")
    check(F.report("rules=1 Status: Enabled").enabled && !F.report("rules=0 Status: Disabled").enabled, "report status")
    eq(ISO8601DateFormatter.lenient("2026-12-07T21:04:11.170547Z") != nil && ISO8601DateFormatter.lenient("2026-12-07T21:04:11Z") != nil, true, "dates with and without fractions")
    let base = "127.0.0.1 localhost\n"
    eq(HostsFile.refusal(current: base + "\n# godeep-focus begin\n127.0.0.1 x.com\n# godeep-focus end\n", proposed: base), nil, "the end-of-block hosts file passes the check")
}

func hostsFileChecks() {
    let base = "##\n127.0.0.1\tlocalhost\n255.255.255.255\tbroadcasthost\n::1             localhost\n"
    let section = "\n# godeep-focus begin\n# kept by godeep focus until the block ends\n0.0.0.0 cnn.com\n:: cnn.com\n0.0.0.0 x.com\n:: x.com\n# godeep-focus end\n"
    let blocked = base + section
    eq(HostsFile.refusal(current: base, proposed: blocked), nil, "adding godeep's section is allowed")
    eq(HostsFile.refusal(current: blocked, proposed: base), nil, "removing it is allowed")
    eq(HostsFile.refusal(current: blocked, proposed: blocked.replacingOccurrences(of: "x.com", with: "reddit.com")), nil, "changing it is allowed")
    eq(HostsFile.blockedNames(blocked), ["cnn.com", "x.com"], "blocked names")
    check(HostsFile.refusal(current: base, proposed: base + "1.2.3.4 bank.com\n" + section) != nil, "a line outside the section is refused")
    check(HostsFile.refusal(current: base, proposed: base.replacingOccurrences(of: "127.0.0.1", with: "10.0.0.1") + section) != nil, "editing a system line is refused")
    check(HostsFile.refusal(current: base, proposed: base + section.replacingOccurrences(of: "0.0.0.0 cnn.com", with: "6.6.6.6 cnn.com")) != nil, "redirecting to an address is refused")
    check(HostsFile.refusal(current: base, proposed: base + section.replacingOccurrences(of: "x.com", with: "localhost")) != nil, "blocking localhost is refused")
    check(HostsFile.refusal(current: base, proposed: base + "# godeep-focus begin\n0.0.0.0 cnn.com\n") != nil, "an unclosed section is refused")
    check(HostsFile.refusal(current: base, proposed: base + section + section) != nil, "two sections are refused")
    let loop = section.replacingOccurrences(of: "0.0.0.0 ", with: "127.0.0.1 ").replacingOccurrences(of: ":: ", with: "::1 ")
    eq(HostsFile.refusal(current: blocked, proposed: base + loop), nil, "moving to loopback is allowed")
    eq(HostsFile.blockedNames(base + loop), ["cnn.com", "x.com"], "loopback blocked names")
    check(HostsFile.refusal(current: base, proposed: base + loop.replacingOccurrences(of: "127.0.0.1 cnn", with: "127.0.0.2 cnn")) != nil, "other loopback addresses are refused")
    eq(HostsFile.refusal(current: base.replacingOccurrences(of: "\n", with: "\r\n"), proposed: (base + section).replacingOccurrences(of: "\n", with: "\r\n")), nil, "CRLF files")
}

func banquetChecks() {
    let pages = ["hub", "procs", "goroutines", "sql", "files", "commands"]
    typealias A = GoDeepAddress
    // kernel tables
    eq(try? A.resolve("kernel.db/procs/name,-goroutines?where=goroutines>3", pages: pages),
       .page("procs", .init(select: ["name", "goroutines"], sort: SortKey("goroutines", ascending: false), filter: "goroutines>3")), "kernel table address")
    eq(try? A.resolve("procs/-goroutines", pages: pages), .page("procs", .init(sort: SortKey("goroutines", ascending: false))), "page shorthand")
    eq(try? A.resolve("", pages: pages), .page("hub", .init()), "empty is the overview")
    eq(try? A.resolve("kernel.db", pages: pages), .page("hub", .init()), "kernel.db is the overview")
    check((try? A.resolve("kernel.db/nope", pages: pages)) == nil, "unknown kernel table refused")
    eq(try? A.resolve("kernel.db/goroutines?where=init wait", pages: pages), .page("goroutines", .init(filter: "init wait")), "filter language in where")
    // databases
    eq(try? A.resolve("godeep.db/settings/-updated", pages: pages), .database(dbPath: "", table: "settings", .init(sort: SortKey("updated", ascending: false))), "godeep.db shorthand")
    eq(try? A.resolve("GODEEPDATA:godeep/godeep.db/settings", pages: pages), .database(dbPath: "", table: "settings", .init()), "vfs spelling of godeep.db")
    eq(try? A.resolve("host/x/app.sqlite/users?where=age>30", pages: pages), .database(dbPath: "host:x/app.sqlite", table: "users", .init(filter: "age>30")), "other database")
    if case .database(_, _, let i)? = try? A.resolve("godeep.db/settings?where=length(value)>100", pages: pages) {
        eq(i.sql, "SELECT * FROM \"settings\" WHERE length(value)>100", "untranslatable where runs as SQL")
    } else { check(false, "untranslatable where") }
    if case .database(_, _, let i)? = try? A.resolve("godeep.db/settings/-updated[0:25]", pages: pages) {
        eq(i.sql, "SELECT * FROM \"settings\" ORDER BY \"updated\" DESC LIMIT 25 OFFSET 0", "slice runs as SQL")
    } else { check(false, "slice") }
    // folders
    eq(try? A.resolve("GODEEPDATA/godeep/", pages: pages), .folder("GODEEPDATA:godeep/"), "folder")
    eq(A.folderURL("host:Documents"), "host/Documents/", "folder url")
    eq(A.folderURL("host:"), "host/", "volume root url")
    // place → text, and back
    let cols = ["pid", "name", "goroutines", "state"]
    let u = A.pageURL("procs", columns: cols, visible: ["name", "goroutines"], sort: [SortKey("goroutines", ascending: false)], filter: "goroutines>3 name:init")
    eq(u, "kernel.db/procs/name,-goroutines?where=goroutines>3 AND name LIKE '%init%'", "page url")
    eq(try? A.resolve(u, pages: pages), .page("procs", .init(select: ["name", "goroutines"], sort: SortKey("goroutines", ascending: false), filter: "goroutines>3 name:init")), "page url round trip")
    eq(A.pageURL("hub", columns: [], visible: [], sort: [], filter: ""), "kernel.db", "hub url")
    eq(A.pageURL("goroutines", columns: cols, visible: cols, sort: [], filter: "wait"), "kernel.db/goroutines?where=wait", "word filter stays filter text")
    eq(A.databaseURL(dbPath: "", table: "settings", columns: ["ns"], visible: ["ns"], sort: [], filter: ""), "godeep.db/settings", "godeep.db url")
    eq(A.databaseURL(dbPath: "host:a/b.db", table: nil, columns: [], visible: [], sort: [], filter: ""), "host/a/b.db", "database url")
    // filter ⇄ where
    eq(A.whereClause(fromFilter: "state=\"chan receive\" | state=select"), "state='chan receive' OR state='select'", "or groups")
    eq(A.whereClause(fromFilter: "-name=init gid>=10"), "NOT name='init' AND gid>=10", "negation")
    eq(A.whereClause(fromFilter: "name~^i"), nil, "regex has no SQL")
    eq(A.filter(fromWhere: "state='chan receive' OR state='select'"), "state=\"chan receive\" | state=select", "where to filter")
    eq(A.filter(fromWhere: "name LIKE '%in''it%' AND gid<>3"), "name:in'it gid!=3", "LIKE and <>")
    eq(A.filter(fromWhere: "note IS NOT NULL"), "-note:", "is not null")
    eq(A.filter(fromWhere: "(a=1)"), nil, "parentheses are SQL only")
}

func requestChecks() {
    let p = try! HostIPCClient.requestPayload("exec.run", ExecParams(cmd: "ps"))
    eq(hex(p), "0a08657865632e72756e12040a027073", "exec.run request")
    let q = try! HostIPCClient.requestPayload("daemon.ping", NoParams())
    eq(hex(q), "0a0b6461656d6f6e2e70696e67", "no params")
    // CompleteResult { start: 3, candidates: ["ls", "lsdev"] } inside ResponseHeader ok.
    let result = Data([0x08, 0x03, 0x12, 0x02, 0x6c, 0x73, 0x12, 0x05, 0x6c, 0x73, 0x64, 0x65, 0x76])
    var payload = Data([0x08, 0x01, 0x12, 0x0d])
    payload.append(result)
    let r = IPCResponse(method: "tty.complete", payload: payload)
    eq((try? r.decode(CompleteResult.self))?.start, 3, "response start")
    eq((try? r.decode(CompleteResult.self))?.candidates ?? [], ["ls", "lsdev"], "response decode")
    // ExecResult with exit 0 is an empty protobuf. Defaults still decode.
    let zero = IPCResponse(method: "exec.run", payload: Data([0x08, 0x01]))
    eq((try? zero.decode(ExecResult.self))?.exit_code, 0, "zero exit")
    let vols = IPCResponse(method: "vfs.volumes", payload: Data([0x08, 0x01]))
    eq((try? vols.decode([VolumeInfo].self))?.count, 0, "empty volume list")
    let focus = IPCResponse(method: "focus.status", payload: Data([0x08, 0x01]))
    check((try? focus.decode(FocusStatusResult.self))?.hosts_in_sync == nil, "hosts_in_sync absent")
    // SQL row is a StringRow on the wire and an array of cells in the DTO.
    let row = Data([0x0a, 0x01, 0x31, 0x0a, 0x03, 0x74, 0x77, 0x6f])
    var sql = Data([
        0x0a, 0x03, 0x6f, 0x6e, 0x65,
        0x0a, 0x03, 0x74, 0x77, 0x6f,
        0x12, 0x08,
    ])
    sql.append(row)
    sql.append(contentsOf: [0x18, 0x01])
    var sqlPayload = Data([0x08, 0x01, 0x12, UInt8(sql.count)])
    sqlPayload.append(sql)
    let table = try? IPCResponse(method: "sql.query", payload: sqlPayload).decode(SQLQueryResult.self)
    eq(table?.columns ?? [], ["one", "two"], "sql columns")
    eq(table?.rows ?? [], [["1", "two"]], "sql rows")
    let err = Data("unknown method \"x\"".utf8)
    var badPayload = Data([0x1a, UInt8(err.count)])
    badPayload.append(err)
    let bad = IPCResponse(method: "no.such", payload: badPayload)
    check(!bad.ok && bad.error == "unknown method \"x\"", "error response")
}

func hex(_ d: Data) -> String { d.map { String(format: "%02x", $0) }.joined() }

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

        // ui.target: this Mac's column of godeep.db's ui_targets.
        let tgt = try await client.call("ui.target", UITargetParams(target: UITargetResult.current), as: UITargetResult.self)
        eq(tgt.target, UITargetResult.current, "ui.target target")
        eq(tgt.fields["ui_app"], "GoDeep.app", "ui.target ui_app")
        eq(tgt.fields["daemon_beside_ui"], "Contents/Helpers/godeep", "ui.target daemon_beside_ui")
        check(tgt.trayMenu.first?.target == "hub", "ui.target tray_menu \(tgt.trayMenu.map(\.label))")
        let win = try await client.call("ui.target", UITargetParams(target: "windows_amd64"), as: UITargetResult.self)
        eq(win.fields["daemon_dev_path"], "bin/windows-amd64/godeep.exe", "ui.target windows column")
        let view = try await client.call("sql.query",
            SQLQueryParams(dbPath: "", sql: "SELECT * FROM ui_targets WHERE field = 'ui_app'", limit: 10), as: SQLQueryResult.self)
        eq(view.columns ?? [], ["field", "windows_amd64", "windows_arm64", "linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64", "updated"], "ui_targets columns")
        do {
            _ = try await client.call("ui.target", UITargetParams(target: "plan9_386"), as: UITargetResult.self)
            check(false, "ui.target accepted plan9_386")
        } catch { check(true, "") }

        // focus.action takes a pasted list (commas, spaces, URLs), adds
        // the good ones and reports each bad one. Throwaway .example sites,
        // removed again; skipped while a block runs (removal is refused then).
        eq(tgt.list("focus_presets").first, "cnn.com", "focus_presets")
        let fs0 = try await client.call("focus.status", as: FocusStatusResult.self)
        // focus.hosts proposes a file the app's safety check accepts (with
        // or without a block running).
        let hf = try await client.call("focus.hosts", as: FocusHostsResult.self)
        eq(hf.path, "/etc/hosts", "focus.hosts path")
        let curHosts = (try? String(contentsOfFile: "/etc/hosts", encoding: .utf8)) ?? ""
        eq(HostsFile.refusal(current: curHosts, proposed: hf.content), nil, "focus.hosts proposal passes the check")
        eq(hf.in_sync, curHosts == hf.content, "in_sync matches the file")
        check(fs0.hosts_in_sync == hf.in_sync, "focus.status hosts_in_sync")
        if fs0.active { check(!(hf.names ?? []).isEmpty, "an active block proposes names") }
        if !fs0.active {
            let r = try await client.call("focus.action",
                FocusActionParams(action: "block", hosts: ["godeep-check-a.example, https://www.godeep-check-b.example/path?q=1 localhost"]),
                as: FocusStatusResult.self)
            eq(r.changed ?? [], ["godeep-check-a.example", "www.godeep-check-b.example"], "focus block changed")
            eq(r.rejected?.count, 1, "focus block rejected \(r.rejected ?? [])")
            check(r.rejected?.first?.hasPrefix("localhost") == true, "localhost refused")
            check(Set(r.blocked_hosts ?? []).isSuperset(of: ["godeep-check-a.example", "www.godeep-check-b.example"]), "block list has them")
            check(r.hosts_in_sync != nil, "focus.action reports hosts_in_sync")
            let u = try await client.call("focus.action",
                FocusActionParams(action: "unblock", hosts: ["godeep-check-a.example www.godeep-check-b.example"]), as: FocusStatusResult.self)
            check(!(u.blocked_hosts ?? []).contains { $0.hasPrefix("godeep-check") || $0.hasPrefix("www.godeep-check") }, "unblocked again")
            do {
                _ = try await client.call("focus.action", FocusActionParams(action: "block", hosts: [" , "]), as: FocusStatusResult.self)
                check(false, "empty site list accepted")
            } catch { check(true, "") }
        } else {
            print("focus: a block is running; skipping the block/unblock checks")
        }

        let procs = try await client.call("proc.list", as: [ProcInfo].self)
        check(procs.contains { $0.name.contains("init") }, "proc.list has init: \(procs.map(\.name))")
        try await client.call("vfs.write", VFSWriteParams(path: "ram:finish14.txt", text: "from-mac"))
        let file = try await client.call("vfs.read", VFSPathParams(path: "ram:finish14.txt"), as: VFSReadResult.self)
        eq(file.text, "from-mac", "vfs.read")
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

        // Telemetry is one protobuf TelemetrySnapshot per data frame.
        let tel = try client.open("telemetry.subscribe", TelemetryParams(intervalMs: 250))
        var snaps = 0
        for await _ in tel.events.protobuf(TelemetrySnapshot.self, message: "TelemetrySnapshot") {
            snaps += 1
            if snaps == 2 { break }
        }
        tel.cancel()
        eq(snaps, 2, "telemetry snapshots")

        // ui.activate with nobody listening, then with a listener.
        let none = try await client.call("ui.activate", UIEvent(event: "open_page", page: "procs"), as: HandledResult.self)
        eq(none.handled, false, "activate without UI")
        let listen = try client.open("ui.listen")
        var it = listen.events.protobuf(UIEvent.self, message: "UIEvent").makeAsyncIterator()
        try await Task.sleep(nanoseconds: 100_000_000)
        _ = try await client.callRaw("ui.activate", UIEvent(event: "open_page", page: "sql"))
        if let ev = await it.next() {
            eq(ev, UIEvent(event: "open_page", page: "sql"), "ui event")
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
// Dev aid: godeep-checks --banquet URL… prints how each URL parses.
if let i = args.firstIndex(of: "--banquet") {
    for u in args[(i + 1)...] {
        do {
            let b = try BanquetParser.parse(u)
            print("\(u)\n  dataset=\(b.dataSetPath) coll=\(b.isCollection) table=\(b.table) select=\(b.select) sort=\(b.sortColumn ?? "-")\(b.isSortDesc ? " desc" : "") where=\(b.whereClause ?? "-") limit=\(b.limit.map(String.init) ?? "-") offset=\(b.offset.map(String.init) ?? "-") scheme=\(b.scheme ?? "-")\n  canonical=\(BanquetSerializer.canonicalString(for: b))")
        } catch { print("\(u)\n  error: \(error)") }
    }
    exit(0)
}
let unitOnly = args.contains("--unit")
var repeats = 1
if let i = args.firstIndex(of: "--repeat"), i + 1 < args.count { repeats = Int(args[i + 1]) ?? 1 }

for _ in 0..<repeats {
    frameChecks()
    requestChecks()
    uiTargetChecks()
    hostsFileChecks()
    focusFirewallChecks()
    remoteSocketChecks()
    banquetChecks()
    tableChecks()
    textTableChecks()
    formatChecks()
}
if !unitOnly { await daemonChecks() }
print("\(passes) passed, \(failures) failed")
exit(failures == 0 ? 0 : 1)
