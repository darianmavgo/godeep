import Foundation

/// Binary protobuf for pkg/hostipc, without a SwiftProtobuf dependency.
///
/// The app keeps its snake_case Codable DTOs. A call encodes the DTO to a
/// JSON object (nil optionals omitted), then writes that object with the
/// schema below. A reply parses the protobuf and builds JSON for JSONDecoder:
/// proto3 scalar defaults are present, proto3 optional fields stay absent
/// until set, StringRow becomes a cell array, and the list wrappers unwrap
/// to the array the pages already decode.
enum Proto {
    struct Failure: Error, LocalizedError {
        let message: String
        var errorDescription: String? { message }
    }

    struct Method {
        var params: String?
        var result: String?
        var data: String?
    }

    // name|params|result|data  (empty means none). data is the FrameData
    // message; tty, exec and dmesg stay raw bytes.
    private static let methodLines = """
    // METHOD-BEGIN
    daemon.ping||PingResult|
    daemon.shutdown||ShutdownResult|
    ui.activate|UIEvent|HandledResult|
    ui.listen||Subscribed|UIEvent
    catalog.get||CatalogResult|
    ui.target|UITargetParams|UITargetResult|
    exec.run|ExecParams|ExecResult|
    tty.open|TTYOpenParams|TTYOpenResult|
    tty.complete|CompleteParams|CompleteResult|
    proc.list||ProcList|
    proc.goroutines|GoroutineQuery|GoroutineList|
    proc.kill|KillParams|KilledResult|
    vfs.volumes||VolumeList|
    vfs.readdir|VFSPathParams|VFSDir|
    vfs.read|VFSPathParams|VFSReadResult|
    vfs.write|VFSWriteParams||
    vfs.mkdir|VFSPathParams||
    vfs.remove|VFSPathParams||
    sql.tables|SQLTablesParams|SQLTableList|
    sql.query|SQLQueryParams|SQLQueryResult|
    focus.status||FocusStatusResult|
    focus.hosts||FocusHostsResult|
    focus.action|FocusActionParams|FocusStatusResult|
    settings.namespaces||NamespaceList|
    settings.list|NamespaceQuery|SettingsList|
    settings.set|SettingsMutateParams||
    settings.delete|SettingsMutateParams||
    telemetry.subscribe|TelemetryQuery|Subscribed|TelemetrySnapshot
    dmesg.subscribe||Subscribed|
    goshare.status||GoShareStatusResult|
    goshare.subscribe||Subscribed|GoShareEventDTO
    goshare.scan||GoShareStatusResult|
    goshare.send|GoShareSendParams|GoShareTransferDTO|
    goshare.respond|GoShareRespondParams|OKResult|
    goshare.untrust|GoShareUntrustParams|OKResult|
    goshare.config|GoShareConfigParams|GoShareStatusResult|
    ui.view|UIViewParams|Subscribed|UIViewFrame
    ui.input|UIInputParams|UIInputResult|
    // METHOD-END
    """

    // One message per line: Name then fields `name:type:number`.
    // Types: b i32 i64 u64 f64 s y(bytes) map m:Msg. Prefix * repeated, ? proto3 optional.
    private static let schemaLines = """
    // SCHEMA-BEGIN
    RequestHeader method:s:1 params:y:2
    ResponseHeader ok:b:1 result:y:2 error:s:3
    ResizePayload cols:i32:1 rows:i32:2
    PingResult version:s:1 goos:s:2 goarch:s:3 go_version:s:4 gomaxprocs:i32:5 host_pid:i32:6 boot_unix_ms:i64:7 uptime_ms:i64:8 ui_connected:b:9
    CommandItem name:s:1 usage:s:2 kind:s:3 category:s:4
    FeatureInfo name:s:1 state:s:2 help:s:3
    VolumeInfo name:s:1 type:s:2 label:s:3 writable:b:4
    PortInfo name:s:1 type:s:2 calls:i64:3 servers:i32:4
    DeviceInfo name:s:1 compatible:s:2 state:s:3 pid:i32:4 restarts:i32:5
    CatalogResult version:s:1 board:s:2 commands:*m:CommandItem:3 features:*m:FeatureInfo:4 volumes:*m:VolumeInfo:5 ports:*m:PortInfo:6 devices:*m:DeviceInfo:7
    ExecParams cmd:s:1 cwd:s:2
    ExecResult exit_code:i32:1 duration_ms:i64:2 error_text:s:3
    TTYOpenParams cols:i32:1 rows:i32:2 cwd:s:3 echo:b:4
    TTYOpenResult pid:i32:1
    CompleteParams line:s:1 cwd:s:2
    CompleteResult start:i32:1 candidates:*s:2
    ProcInfo pid:s:1 numeric_pid:i32:2 ppid:s:3 name:s:4 state:s:5 uptime:s:6 goroutines:i32:7 goroutine_states:s:8 killable:b:9
    ProcList procs:*m:ProcInfo:1
    GoroutineInfo gid:i64:1 pid:i32:2 proc:s:3 state:s:4 waiting:s:5 function:s:6 locked:b:7
    GoroutineList goroutines:*m:GoroutineInfo:1
    GoroutineQuery pid:?i32:1
    KillParams pid:i32:1
    KilledResult killed:b:1
    ShutdownResult shutting_down:b:1
    HandledResult handled:b:1
    OKResult ok:b:1
    Subscribed subscribed:b:1
    VFSPathParams path:s:1
    VFSEntry name:s:1 path:s:2 is_dir:b:3 size:i64:4 mode:s:5 mod_time:s:6
    VFSDir entries:*m:VFSEntry:1
    VolumeList volumes:*m:VolumeInfo:1
    VFSReadResult path:s:1 size:i64:2 truncated:b:3 is_binary:b:4 text:s:5 writable:b:6
    VFSWriteParams path:s:1 text:s:2
    SQLTablesParams db_path:s:1
    SQLColumnInfo name:s:1 type:s:2 not_null:b:3 primary_key:b:4
    SQLTableInfo name:s:1 kind:s:2 columns:*m:SQLColumnInfo:3
    SQLTableList tables:*m:SQLTableInfo:1
    SQLQueryParams db_path:s:1 sql:s:2 limit:i32:3
    StringRow cells:*s:1
    SQLQueryResult columns:*s:1 rows:*m:StringRow:2 row_count:i32:3 truncated:b:4 elapsed_ms:i64:5
    FocusStatusResult active:b:1 ends_at:s:2 remaining_sec:i64:3 blocked_hosts:*s:4 allowed_hosts:*s:5 host_note:s:6 sync_note:s:7 changed:*s:8 rejected:*s:9 hosts_in_sync:?b:10
    FocusHostsResult path:s:1 content:s:2 in_sync:b:3 names:*s:4 cleared:s:5 firewall:*s:6 firewall_exempt:*s:7 ends_at:s:8
    FocusActionParams action:s:1 hosts:*s:2 spec:s:3
    SettingsItemDTO namespace:s:1 key:s:2 value:s:3 updated:s:4
    SettingsList items:*m:SettingsItemDTO:1
    NamespaceList namespaces:*s:1
    NamespaceQuery namespace:s:1
    SettingsMutateParams namespace:s:1 key:s:2 value:s:3
    TelemetrySnapshot uptime_ms:i64:1 gomaxprocs:i32:2 goroutines:u64:3 proc_count:i32:4 heap_bytes:u64:5 total_bytes:u64:6 gc_cycles:u64:7 user_cpu_seconds:f64:8 focus_active:b:9 goshare_pending:i32:10 goshare_peers:i32:11
    TelemetryQuery interval_ms:i32:1
    UIEvent event:s:1 page:s:2
    UITargetParams target:s:1
    UITargetResult target:s:1 fields:map:2
    GoShareFileDTO name:s:1 size:i64:2 mime:s:3
    GoSharePeerDTO id:s:1 pub_key:s:2 name:s:3 os:s:4 addr:s:5 port:i32:6 transport:s:7 tailscale_dns:s:8 on_tailnet:b:9 same_user:b:10 online:b:11 trusted:b:12 last_seen:s:13
    GoShareTrustedDTO id:s:1 name:s:2 pub_key:s:3 tailscale_node:s:4 added_at:s:5
    GoShareTransferDTO id:s:1 direction:s:2 peer_id:s:3 peer_name:s:4 peer_os:s:5 peer_addr:s:6 transport:s:7 files:*m:GoShareFileDTO:8 saved_paths:*s:9 total_bytes:i64:10 done_bytes:i64:11 state:s:12 error:s:13 created_at:s:14 updated_at:s:15 trusted:b:16
    GoShareStatusResult id:s:1 pub_key:s:2 name:s:3 os:s:4 listen_addr:s:5 listen_port:i32:6 http_port:i32:7 inbox:s:8 inbox_host_path:s:9 auto_trust_tailscale:b:10 tailscale_running:b:11 tailscale_ip:s:12 tailscale_dns:s:13 transports:*s:14 peers:*m:GoSharePeerDTO:15 trusted:*m:GoShareTrustedDTO:16 transfers:*m:GoShareTransferDTO:17 pending_count:i32:18
    GoShareSendParams target:s:1 paths:*s:2
    GoShareRespondParams transfer_id:s:1 accept:b:2 trust:b:3
    GoShareUntrustParams id:s:1
    GoShareConfigParams device_name:s:1 inbox:s:2 auto_trust_tailscale:?b:3
    GoShareEventDTO kind:s:1 transfer:m:GoShareTransferDTO:2 peer:m:GoSharePeerDTO:3
    UIViewParams view:s:1 format:s:2 interval_ms:i32:3
    UIPatch op:s:1 id:s:2 prop:s:3 value:s:4 markup:s:5
    UIViewFrame version:u64:1 full:b:2 markup:s:3 patches:*m:UIPatch:4 error:s:5
    UIInputParams view:s:1 id:s:2 event:s:3 value:s:4
    UIInputResult note:s:1
    // SCHEMA-END
    """

    /// List RPCs used to return a JSON array. The protobuf root is a wrapper.
    private static let unwrap = [
        "ProcList": "procs",
        "GoroutineList": "goroutines",
        "VolumeList": "volumes",
        "VFSDir": "entries",
        "SQLTableList": "tables",
        "NamespaceList": "namespaces",
        "SettingsList": "items",
    ]

    static func encodeRequest(method: String, params: Data) -> Data {
        var w = Buf()
        w.string(1, method, skipEmpty: false)
        if !params.isEmpty { w.delimited(2, params) }
        return w.data
    }

    static func encodeParams(method: String, json: Data) throws -> Data {
        guard let obj = (try? JSONSerialization.jsonObject(with: json)) as? [String: Any], !obj.isEmpty else {
            return Data()
        }
        guard let name = methodTable[method]?.params else {
            throw Failure(message: "hostipc: \(method) takes no parameters")
        }
        return try encodeObject(name, obj)
    }

    static func encodeResize(cols: Int, rows: Int) -> Data {
        var w = Buf()
        w.int32(1, Int64(cols), force: false)
        w.int32(2, Int64(rows), force: false)
        return w.data
    }

    struct DecodedResponse {
        var ok = false
        var error = ""
        var resultJSON = Data()
    }

    static func decodeResponse(method: String, payload: Data) -> DecodedResponse {
        var out = DecodedResponse()
        let header: Header
        do { header = try readHeader(payload) }
        catch {
            out.error = "invalid response"
            return out
        }
        out.ok = header.ok
        out.error = header.error
        guard header.ok, let name = methodTable[method]?.result else { return out }
        guard let json = messageJSON(name, header.result, top: true) else {
            out.ok = false
            out.error = "invalid result"
            return out
        }
        out.resultJSON = json
        return out
    }

    /// One FrameData message as JSON. nil when the bytes are not that message.
    static func messageJSON(_ name: String, _ payload: Data, top: Bool) -> Data? {
        guard let v = try? readMessage(name, [UInt8](payload), top: top) else { return nil }
        return jsonData(v)
    }

    static func dataMessage(_ method: String) -> String? { methodTable[method]?.data }

    // MARK: Schema

    private enum Kind { case bool, int32, int64, uint64, double, string, bytes, message, stringMap }

    private struct Field {
        var name: String
        var number: Int
        var kind: Kind
        var repeated: Bool
        var optional: Bool
        var message: String
    }

    private struct Msg { var fields: [Field] }

    private static let messages: [String: Msg] = parseSchema()
    private static let methodTable: [String: Method] = parseMethods()

    private static func parseMethods() -> [String: Method] {
        var t: [String: Method] = [:]
        for raw in methodLines.split(separator: "\n") {
            let line = String(raw).trimmingCharacters(in: .whitespaces)
            if line.isEmpty || line.hasPrefix("//") { continue }
            let p = line.components(separatedBy: "|")
            guard p.count == 4 else { continue }
            func opt(_ s: String) -> String? { s.isEmpty ? nil : s }
            t[p[0]] = Method(params: opt(p[1]), result: opt(p[2]), data: opt(p[3]))
        }
        return t
    }

    private static func parseSchema() -> [String: Msg] {
        var t: [String: Msg] = [:]
        for raw in schemaLines.split(separator: "\n") {
            let line = String(raw).trimmingCharacters(in: .whitespaces)
            if line.isEmpty || line.hasPrefix("//") { continue }
            let parts = line.split(separator: " ").map(String.init)
            guard let name = parts.first else { continue }
            t[name] = Msg(fields: parts.dropFirst().map(parseField))
        }
        return t
    }

    private static func parseField(_ tok: String) -> Field {
        let bits = tok.components(separatedBy: ":")
        // name : type-pieces : number. A message type is m:Msg, so the number is last.
        let name = bits[0]
        let number = Int(bits.last ?? "") ?? 0
        var type = bits.dropFirst().dropLast().joined(separator: ":")
        var repeated = false
        var optional = false
        if type.hasPrefix("*") { repeated = true; type.removeFirst() }
        if type.hasPrefix("?") { optional = true; type.removeFirst() }
        var kind = Kind.string
        var message = ""
        switch type {
        case "b": kind = .bool
        case "i32": kind = .int32
        case "i64": kind = .int64
        case "u64": kind = .uint64
        case "f64": kind = .double
        case "s": kind = .string
        case "y": kind = .bytes
        case "map": kind = .stringMap
        default:
            if type.hasPrefix("m:") {
                kind = .message
                message = String(type.dropFirst(2))
            }
        }
        return Field(name: name, number: number, kind: kind, repeated: repeated, optional: optional, message: message)
    }

    // MARK: Encode

    private static func encodeObject(_ name: String, _ obj: [String: Any]) throws -> Data {
        guard let msg = messages[name] else { throw Failure(message: "hostipc: unknown message \(name)") }
        var w = Buf()
        try w.write(msg, obj)
        return w.data
    }

    private struct Buf {
        var data = Data()

        mutating func varint(_ v: UInt64) {
            var x = v
            while x > 0x7f {
                data.append(UInt8(x & 0x7f) | 0x80)
                x >>= 7
            }
            data.append(UInt8(x))
        }

        mutating func tag(_ field: Int, _ wire: UInt8) { varint(UInt64(field << 3) | UInt64(wire)) }

        mutating func delimited(_ field: Int, _ payload: Data) {
            tag(field, 2)
            varint(UInt64(payload.count))
            data.append(payload)
        }

        mutating func string(_ field: Int, _ s: String, skipEmpty: Bool) {
            if skipEmpty && s.isEmpty { return }
            delimited(field, Data(s.utf8))
        }

        mutating func int32(_ field: Int, _ n: Int64, force: Bool) {
            if !force && n == 0 { return }
            tag(field, 0)
            varint(UInt64(bitPattern: Int64(Int32(truncatingIfNeeded: n))))
        }

        mutating func int64(_ field: Int, _ n: Int64, force: Bool) {
            if !force && n == 0 { return }
            tag(field, 0)
            varint(UInt64(bitPattern: n))
        }

        mutating func uint64(_ field: Int, _ n: UInt64, force: Bool) {
            if !force && n == 0 { return }
            tag(field, 0)
            varint(n)
        }

        mutating func bool(_ field: Int, _ v: Bool, force: Bool) {
            if !force && !v { return }
            tag(field, 0)
            varint(v ? 1 : 0)
        }

        mutating func double(_ field: Int, _ v: Double, force: Bool) {
            if !force && v == 0 { return }
            tag(field, 1)
            var bits = v.bitPattern.littleEndian
            withUnsafeBytes(of: &bits) { data.append(contentsOf: $0) }
        }

        mutating func write(_ msg: Msg, _ obj: [String: Any]) throws {
            for f in msg.fields {
                guard let raw = obj[f.name], !(raw is NSNull) else { continue }
                try writeField(f, raw)
            }
        }

        mutating func writeField(_ f: Field, _ raw: Any) throws {
            if f.kind == .stringMap {
                guard let dict = raw as? [String: Any] else { return }
                for (k, v) in dict {
                    var e = Buf()
                    e.string(1, k, skipEmpty: false)
                    e.string(2, Proto.str(v), skipEmpty: true)
                    delimited(f.number, e.data)
                }
                return
            }
            if f.repeated {
                guard let arr = raw as? [Any] else { return }
                if arr.isEmpty { return }
                if f.kind == .message {
                    for el in arr {
                        let nested: Data
                        if f.message == "StringRow", let cells = el as? [Any] {
                            var row = Buf()
                            for c in cells { row.string(1, Proto.str(c), skipEmpty: false) }
                            nested = row.data
                        } else if let o = el as? [String: Any] {
                            nested = try Proto.encodeObject(f.message, o)
                        } else {
                            continue
                        }
                        delimited(f.number, nested)
                    }
                    return
                }
                if f.kind == .string {
                    for el in arr { string(f.number, Proto.str(el), skipEmpty: false) }
                    return
                }
                var packed = Buf()
                for el in arr { packed.appendPacked(f.kind, el) }
                delimited(f.number, packed.data)
                return
            }
            let force = f.optional
            switch f.kind {
            case .bool: bool(f.number, Proto.boolean(raw), force: force)
            case .int32: int32(f.number, Proto.i64(raw), force: force)
            case .int64: int64(f.number, Proto.i64(raw), force: force)
            case .uint64: uint64(f.number, Proto.u64(raw), force: force)
            case .double: double(f.number, Proto.f64(raw), force: force)
            case .string: string(f.number, Proto.str(raw), skipEmpty: !force)
            case .bytes: break
            case .message:
                if let o = raw as? [String: Any] {
                    delimited(f.number, try Proto.encodeObject(f.message, o))
                }
            case .stringMap: break
            }
        }

        mutating func appendPacked(_ kind: Kind, _ raw: Any) {
            switch kind {
            case .bool: varint(Proto.boolean(raw) ? 1 : 0)
            case .int32: varint(UInt64(bitPattern: Int64(Int32(truncatingIfNeeded: Proto.i64(raw)))))
            case .int64: varint(UInt64(bitPattern: Proto.i64(raw)))
            case .uint64: varint(Proto.u64(raw))
            case .double:
                var bits = Proto.f64(raw).bitPattern.littleEndian
                withUnsafeBytes(of: &bits) { data.append(contentsOf: $0) }
            default: break
            }
        }
    }

    private static func boolean(_ v: Any) -> Bool {
        if let n = v as? NSNumber { return n.boolValue }
        if let b = v as? Bool { return b }
        if let s = v as? String { return s == "true" || s == "1" }
        return false
    }

    private static func i64(_ v: Any) -> Int64 {
        if let n = v as? NSNumber { return n.int64Value }
        if let s = v as? String { return Int64(s) ?? 0 }
        return 0
    }

    private static func u64(_ v: Any) -> UInt64 {
        if let n = v as? NSNumber { return n.uint64Value }
        if let s = v as? String { return UInt64(s) ?? 0 }
        return 0
    }

    private static func f64(_ v: Any) -> Double {
        if let n = v as? NSNumber { return n.doubleValue }
        if let s = v as? String { return Double(s) ?? 0 }
        return 0
    }

    private static func str(_ v: Any) -> String {
        if let s = v as? String { return s }
        if let n = v as? NSNumber { return n.stringValue }
        return ""
    }

    // MARK: Decode

    private enum J {
        case bool(Bool), i64(Int64), u64(UInt64), f64(Double), str(String)
        case arr([J]), obj([(String, J)])

        var items: [J] {
            if case .arr(let a) = self { return a }
            return []
        }
        var pairs: [(String, J)] {
            if case .obj(let p) = self { return p }
            return []
        }
    }

    private struct Header { var ok = false; var result = Data(); var error = "" }

    private static func readHeader(_ payload: Data) throws -> Header {
        var r = R([UInt8](payload))
        var h = Header()
        while !r.done {
            let (num, wire) = try r.tag()
            switch (num, wire) {
            case (1, 0): h.ok = try r.varint() != 0
            case (2, 2): h.result = Data(try r.blob())
            case (3, 2): h.error = String(decoding: try r.blob(), as: UTF8.self)
            default: try r.skip(wire)
            }
        }
        return h
    }

    private static func readMessage(_ name: String, _ bytes: [UInt8], top: Bool) throws -> J {
        guard let msg = messages[name] else { throw Failure(message: "hostipc: unknown message \(name)") }
        var r = R(bytes)
        var seen: [Int: J] = [:]
        let byNum = Dictionary(uniqueKeysWithValues: msg.fields.map { ($0.number, $0) })
        while !r.done {
            let (num, wire) = try r.tag()
            guard let f = byNum[num] else { try r.skip(wire); continue }
            if f.kind == .stringMap && wire == 2 {
                let entry = try readMapEntry(try r.blob())
                var pairs = seen[num]?.pairs ?? []
                pairs.append(entry)
                seen[num] = .obj(pairs)
                continue
            }
            if f.repeated && f.kind != .string && f.kind != .message && wire == 2 {
                var packed = R(try r.blob())
                var items = seen[num]?.items ?? []
                while !packed.done { items.append(try packed.scalar(f.kind, wire: f.kind == .double ? 1 : 0)) }
                seen[num] = .arr(items)
                continue
            }
            if f.repeated {
                var items = seen[num]?.items ?? []
                if f.kind == .message && wire == 2 {
                    items.append(try readMessage(f.message, try r.blob(), top: false))
                } else {
                    items.append(try r.scalar(f.kind, wire: wire))
                }
                seen[num] = .arr(items)
                continue
            }
            if f.kind == .message && wire == 2 {
                seen[num] = try readMessage(f.message, try r.blob(), top: false)
            } else {
                seen[num] = try r.scalar(f.kind, wire: wire)
            }
        }
        if name == "StringRow" {
            return seen[1] ?? .arr([])
        }
        if top, let field = unwrap[name] {
            if let f = msg.fields.first(where: { $0.name == field }) { return seen[f.number] ?? .arr([]) }
            return .arr([])
        }
        var pairs: [(String, J)] = []
        for f in msg.fields {
            if f.kind == .stringMap {
                pairs.append((f.name, seen[f.number] ?? .obj([])))
                continue
            }
            if f.repeated {
                pairs.append((f.name, seen[f.number] ?? .arr([])))
                continue
            }
            if f.kind == .message {
                if let v = seen[f.number] { pairs.append((f.name, v)) }
                continue
            }
            if f.optional {
                if let v = seen[f.number] { pairs.append((f.name, v)) }
                continue
            }
            pairs.append((f.name, seen[f.number] ?? zero(f.kind)))
        }
        return .obj(pairs)
    }

    private static func readMapEntry(_ bytes: [UInt8]) throws -> (String, J) {
        var r = R(bytes)
        var key = ""
        var val = ""
        while !r.done {
            let (num, wire) = try r.tag()
            switch (num, wire) {
            case (1, 2): key = String(decoding: try r.blob(), as: UTF8.self)
            case (2, 2): val = String(decoding: try r.blob(), as: UTF8.self)
            default: try r.skip(wire)
            }
        }
        return (key, .str(val))
    }

    private static func zero(_ k: Kind) -> J {
        switch k {
        case .bool: return .bool(false)
        case .int32, .int64: return .i64(0)
        case .uint64: return .u64(0)
        case .double: return .f64(0)
        case .string, .bytes: return .str("")
        case .message: return .obj([])
        case .stringMap: return .obj([])
        }
    }

    private struct R {
        var b: [UInt8]
        var i = 0
        init(_ b: [UInt8]) { self.b = b }
        var done: Bool { i >= b.count }

        mutating func varint() throws -> UInt64 {
            var shift: UInt64 = 0
            var n: UInt64 = 0
            for _ in 0..<10 {
                guard i < b.count else { throw Failure(message: "hostipc: truncated varint") }
                let byte = b[i]
                i += 1
                n |= UInt64(byte & 0x7f) << shift
                if byte & 0x80 == 0 { return n }
                shift += 7
            }
            throw Failure(message: "hostipc: varint too long")
        }

        mutating func tag() throws -> (Int, UInt8) {
            let t = try varint()
            return (Int(t >> 3), UInt8(t & 7))
        }

        mutating func blob() throws -> [UInt8] {
            let n = Int(try varint())
            guard n >= 0, i + n <= b.count else { throw Failure(message: "hostipc: truncated") }
            let s = Array(b[i..<i + n])
            i += n
            return s
        }

        mutating func skip(_ wire: UInt8) throws {
            switch wire {
            case 0: _ = try varint()
            case 1: guard i + 8 <= b.count else { throw Failure(message: "hostipc: truncated") }; i += 8
            case 2: _ = try blob()
            case 5: guard i + 4 <= b.count else { throw Failure(message: "hostipc: truncated") }; i += 4
            default: throw Failure(message: "hostipc: bad wire type \(wire)")
            }
        }

        mutating func scalar(_ kind: Kind, wire: UInt8) throws -> J {
            switch kind {
            case .bool: return .bool(try varint() != 0)
            case .int32: return .i64(Int64(Int32(truncatingIfNeeded: try varint())))
            case .int64: return .i64(Int64(bitPattern: try varint()))
            case .uint64: return .u64(try varint())
            case .double:
                guard wire == 1, i + 8 <= b.count else { throw Failure(message: "hostipc: bad double") }
                let bits = b[i..<i + 8].enumerated().reduce(UInt64(0)) { $0 | UInt64($1.element) << (UInt64($1.offset) * 8) }
                i += 8
                return .f64(Double(bitPattern: bits))
            case .string:
                return .str(String(decoding: try blob(), as: UTF8.self))
            default:
                throw Failure(message: "hostipc: unexpected scalar")
            }
        }
    }

    private static func jsonData(_ v: J) -> Data {
        var s = ""
        writeJSON(&s, v)
        return Data(s.utf8)
    }

    private static func writeJSON(_ s: inout String, _ v: J) {
        switch v {
        case .bool(let b): s += b ? "true" : "false"
        case .i64(let n): s += String(n)
        case .u64(let n): s += String(n)
        case .f64(let d):
            if d.isNaN || d.isInfinite { s += "0" }
            else { s += String(d) }
        case .str(let t):
            s += "\""
            for ch in t.unicodeScalars {
                switch ch.value {
                case 0x22: s += "\\\""
                case 0x5c: s += "\\\\"
                case 0x08: s += "\\b"
                case 0x0c: s += "\\f"
                case 0x0a: s += "\\n"
                case 0x0d: s += "\\r"
                case 0x09: s += "\\t"
                case ..<0x20: s += String(format: "\\u%04x", ch.value)
                default: s.unicodeScalars.append(ch)
                }
            }
            s += "\""
        case .arr(let a):
            s += "["
            for (i, el) in a.enumerated() {
                if i > 0 { s += "," }
                writeJSON(&s, el)
            }
            s += "]"
        case .obj(let pairs):
            s += "{"
            for (i, p) in pairs.enumerated() {
                if i > 0 { s += "," }
                writeJSON(&s, .str(p.0))
                s += ":"
                writeJSON(&s, p.1)
            }
            s += "}"
        }
    }
}


