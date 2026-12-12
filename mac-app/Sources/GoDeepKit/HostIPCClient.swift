import Foundation

/// One server reply on a stream. `resultJSON` is the result message as JSON
/// (list wrappers already unwrapped) so the caller decodes it into its DTO.
public struct IPCResponse: Sendable {
    public let ok: Bool
    public let error: String
    public let resultJSON: Data

    public init(ok: Bool, error: String = "", resultJSON: Data = Data()) {
        self.ok = ok
        self.error = error
        self.resultJSON = resultJSON
    }

    /// Parses a protobuf ResponseHeader. `method` selects the result message.
    public init(method: String, payload: Data) {
        let d = Proto.decodeResponse(method: method, payload: payload)
        ok = d.ok
        error = d.error
        resultJSON = d.resultJSON
    }

    /// `result`, decoded as T.
    public func decode<T: Decodable>(_: T.Type) throws -> T {
        if !ok { throw IPCError.remote(error.isEmpty ? "call failed" : error) }
        let data = resultJSON.isEmpty ? Data("{}".utf8) : resultJSON
        return try JSONDecoder().decode(T.self, from: data)
    }
}

public enum IPCError: Error, LocalizedError, Equatable {
    case remote(String)
    case disconnected
    case connect(String)

    public var errorDescription: String? {
        switch self {
        case .remote(let s): return s
        case .disconnected: return "godeep closed the connection"
        case .connect(let s): return s
        }
    }
}

public enum StreamEvent: Sendable {
    case response(IPCResponse)
    case data(Data)
    case closed
}

/// Empty params: the request carries the method and no parameter message.
public struct NoParams: Encodable, Sendable { public init() {} }

/// A client-opened stream: `events` yields the server's responses, data and
/// close in the order they arrive. It finishes when the stream is cancelled,
/// the connection drops, or (for calls like exec.run) once both a close and
/// a response have arrived.
public final class IPCStream: @unchecked Sendable {
    public let id: UInt32
    public let method: String
    public let events: AsyncStream<StreamEvent>
    fileprivate let continuation: AsyncStream<StreamEvent>.Continuation
    fileprivate var sawResponse = false
    fileprivate var sawClose = false
    private weak var client: HostIPCClient?

    fileprivate init(id: UInt32, method: String, client: HostIPCClient) {
        self.id = id
        self.method = method
        self.client = client
        (events, continuation) = AsyncStream.makeStream(of: StreamEvent.self, bufferingPolicy: .unbounded)
    }

    public func write(_ data: Data) { client?.send(Frame(streamID: id, kind: .data, payload: data)) }
    public func write(_ text: String) { write(Data(text.utf8)) }

    public func resize(cols: Int, rows: Int) {
        client?.send(Frame(streamID: id, kind: .resize, payload: Proto.encodeResize(cols: cols, rows: rows)))
    }

    /// Half-close: no more input from this side.
    public func closeInput() { client?.send(Frame(streamID: id, kind: .close)) }

    /// Ask godeep to cancel the call's context; the stream ends here at once.
    public func cancel() {
        client?.send(Frame(streamID: id, kind: .cancel))
        client?.forget(id)
        continuation.finish()
    }
}

/// The client half of pkg/hostipc over a Unix stream socket. A reader thread
/// owns the receiving side; sends are serialized by a lock, one frame per
/// write so frames never interleave.
public final class HostIPCClient: @unchecked Sendable {
    private let fd: Int32
    private let lock = NSLock()
    private let writeLock = NSLock()
    private var streams: [UInt32: IPCStream] = [:]
    private var nextID: UInt32 = 1
    private var closed = false
    private var disconnectHandlers: [@Sendable () -> Void] = []

    public let socketPath: String

    /// Connects to the socket at path. Fails fast when nothing listens there.
    public static func connect(path: String) throws -> HostIPCClient {
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw IPCError.connect("socket: \(String(cString: strerror(errno)))") }
        var one: Int32 = 1
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        let cap = MemoryLayout.size(ofValue: addr.sun_path)
        guard bytes.count < cap else {
            Darwin.close(fd)
            throw IPCError.connect("socket path too long (\(bytes.count) bytes): \(path)")
        }
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            raw.copyBytes(from: bytes)
            raw[bytes.count] = 0
        }
        addr.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard rc == 0 else {
            let msg = String(cString: strerror(errno))
            Darwin.close(fd)
            throw IPCError.connect("connect \(path): \(msg)")
        }
        let c = HostIPCClient(fd: fd, path: path)
        c.startReader()
        return c
    }

    /// Wraps an already-connected socket descriptor (such as one end of an
    /// in-process AF_UNIX socketpair on iOS) and starts its reader thread.
    public static func attach(fd: Int32, label: String = "in-process") throws -> HostIPCClient {
        guard fd >= 0 else { throw IPCError.connect("invalid socket fd (\(fd))") }
        var one: Int32 = 1
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
        let c = HostIPCClient(fd: fd, path: label)
        c.startReader()
        return c
    }

    /// Connects to a remote hostipc TCP endpoint (e.g. a tunneled or LAN godeep).
    public static func connect(host: String, port: UInt16) throws -> HostIPCClient {
        var hints = addrinfo()
        hints.ai_family = AF_UNSPEC
        hints.ai_socktype = SOCK_STREAM
        hints.ai_protocol = IPPROTO_TCP
        var res: UnsafeMutablePointer<addrinfo>?
        let rc = getaddrinfo(host, String(port), &hints, &res)
        guard rc == 0, let head = res else {
            throw IPCError.connect("resolve \(host):\(port): \(String(cString: gai_strerror(rc)))")
        }
        defer { freeaddrinfo(head) }
        var lastError = "no addresses"
        var cur: UnsafeMutablePointer<addrinfo>? = head
        while let info = cur {
            let fd = socket(info.pointee.ai_family, info.pointee.ai_socktype, info.pointee.ai_protocol)
            if fd >= 0 {
                var one: Int32 = 1
                setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
                if Darwin.connect(fd, info.pointee.ai_addr, info.pointee.ai_addrlen) == 0 {
                    let c = HostIPCClient(fd: fd, path: "tcp://\(host):\(port)")
                    c.startReader()
                    return c
                }
                lastError = String(cString: strerror(errno))
                Darwin.close(fd)
            } else {
                lastError = String(cString: strerror(errno))
            }
            cur = info.pointee.ai_next
        }
        throw IPCError.connect("connect \(host):\(port): \(lastError)")
    }

    private init(fd: Int32, path: String) {
        self.fd = fd
        self.socketPath = path
    }

    deinit { close() }

    public var isConnected: Bool { lock.withLock { !closed } }

    /// Runs once when the connection ends, from the reader thread (or at
    /// once, if it already has).
    public func onDisconnect(_ fn: @escaping @Sendable () -> Void) {
        let now = lock.withLock { () -> Bool in
            if closed { return true }
            disconnectHandlers.append(fn)
            return false
        }
        if now { fn() }
    }

    public func close() {
        lock.lock()
        if closed { lock.unlock(); return }
        closed = true
        lock.unlock()
        // shutdown wakes the reader's read(); it then closes the descriptor.
        Darwin.shutdown(fd, SHUT_RDWR)
    }

    // MARK: Calls

    /// Opens a stream for method. Its first response (or, for exec.run, the
    /// last event) says how the call went.
    public func open<P: Encodable>(_ method: String, _ params: P) throws -> IPCStream {
        let payload = try Self.requestPayload(method, params)
        let st: IPCStream = try lock.withLock {
            if closed { throw IPCError.disconnected }
            let id = nextID
            nextID &+= 2  // odd ids, as the Go and Qt clients use
            let st = IPCStream(id: id, method: method, client: self)
            streams[id] = st
            return st
        }
        send(Frame(streamID: st.id, kind: .request, payload: payload))
        return st
    }

    public func open(_ method: String) throws -> IPCStream { try open(method, NoParams()) }

    /// A unary call: the first response, decoded as R.
    public func call<P: Encodable, R: Decodable>(_ method: String, _ params: P, as: R.Type) async throws -> R {
        try await callRaw(method, params).decode(R.self)
    }

    public func call<R: Decodable>(_ method: String, as: R.Type) async throws -> R {
        try await call(method, NoParams(), as: R.self)
    }

    /// A unary call that only needs to succeed.
    public func call<P: Encodable>(_ method: String, _ params: P) async throws {
        let r = try await callRaw(method, params)
        if !r.ok { throw IPCError.remote(r.error) }
    }

    public func callRaw<P: Encodable>(_ method: String, _ params: P) async throws -> IPCResponse {
        let st = try open(method, params)
        defer { forget(st.id) }
        return try await withTaskCancellationHandler {
            for await ev in st.events {
                if case .response(let r) = ev { return r }
            }
            throw IPCError.disconnected
        } onCancel: {
            st.cancel()
        }
    }

    // MARK: Plumbing

    public static func requestPayload<P: Encodable>(_ method: String, _ params: P) throws -> Data {
        let body: Data
        if params is NoParams {
            body = Data()
        } else {
            body = try Proto.encodeParams(method: method, json: JSONEncoder().encode(params))
        }
        return Proto.encodeRequest(method: method, params: body)
    }

    func send(_ f: Frame) {
        let bytes = f.encoded()
        writeLock.lock()
        defer { writeLock.unlock() }
        bytes.withUnsafeBytes { raw in
            var off = 0
            while off < raw.count {
                let n = Darwin.write(fd, raw.baseAddress! + off, raw.count - off)
                if n <= 0 {
                    if n < 0 && errno == EINTR { continue }
                    return  // the reader sees the broken connection
                }
                off += n
            }
        }
    }

    func forget(_ id: UInt32) {
        _ = lock.withLock { streams.removeValue(forKey: id) }
    }

    private func startReader() {
        let t = Thread { [self] in readLoop() }
        t.name = "hostipc-reader"
        t.qualityOfService = .userInitiated
        t.start()
    }

    private func readLoop() {
        var dec = FrameDecoder()
        var buf = [UInt8](repeating: 0, count: 64 << 10)
        loop: while true {
            let n = buf.withUnsafeMutableBytes { Darwin.read(fd, $0.baseAddress!, $0.count) }
            if n < 0 && errno == EINTR { continue }
            if n <= 0 { break }
            dec.append(Data(buf[0..<n]))
            do {
                while let f = try dec.next() { dispatch(f) }
            } catch {
                break loop
            }
        }
        Darwin.close(fd)
        let (all, handlers) = lock.withLock { () -> ([IPCStream], [@Sendable () -> Void]) in
            closed = true
            let s = Array(streams.values)
            streams.removeAll()
            let h = disconnectHandlers
            disconnectHandlers.removeAll()
            return (s, h)
        }
        for st in all { st.continuation.finish() }
        for h in handlers { h() }
    }

    private func dispatch(_ f: Frame) {
        guard let st = lock.withLock({ streams[f.streamID] }) else { return }
        switch f.kind {
        case .response:
            st.sawResponse = true
            st.continuation.yield(.response(IPCResponse(method: st.method, payload: f.payload)))
            if st.sawClose { finish(st) }
        case .data:
            st.continuation.yield(.data(f.payload))
        case .close:
            st.sawClose = true
            st.continuation.yield(.closed)
            if st.sawResponse { finish(st) }
        default:
            break
        }
    }

    private func finish(_ st: IPCStream) {
        forget(st.id)
        st.continuation.finish()
    }
}

extension AsyncStream where Element == StreamEvent {
    /// One protobuf FrameData message per element (ui.listen, telemetry.subscribe).
    public func protobuf<T: Decodable & Sendable>(_: T.Type, message: String) -> AsyncStream<T> {
        AsyncStream<T> { cont in
            let task = Task {
                for await ev in self {
                    guard case .data(let d) = ev else { continue }
                    guard let json = Proto.messageJSON(message, d, top: true),
                          let value = try? JSONDecoder().decode(T.self, from: json) else { continue }
                    cont.yield(value)
                }
                cont.finish()
            }
            cont.onTermination = { _ in task.cancel() }
        }
    }

    /// Data chunks split into lines. For raw text (dmesg), not protobuf events.
    public func lines() -> AsyncStream<String> {
        AsyncStream<String> { cont in
            let task = Task {
                var pending = Data()
                for await ev in self {
                    guard case .data(let d) = ev else { continue }
                    pending.append(d)
                    while let nl = pending.firstIndex(of: 0x0a) {
                        let line = String(decoding: pending[pending.startIndex..<nl], as: UTF8.self)
                        pending.removeSubrange(pending.startIndex...nl)
                        cont.yield(line)
                    }
                }
                if !pending.isEmpty { cont.yield(String(decoding: pending, as: UTF8.self)) }
                cont.finish()
            }
            cont.onTermination = { _ in task.cancel() }
        }
    }
}
