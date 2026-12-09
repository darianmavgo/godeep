import Foundation

/// The wire format of pkg/hostipc (godeep/pkg/hostipc/protocol.go), the
/// protocol GoDeepUI.exe and godeep-ui also speak. One frame:
/// `[uint32 BE payload length][uint32 BE stream id][uint8 kind][payload]`.
public enum FrameKind: UInt8, Sendable {
    case request = 1   // protobuf RequestHeader (client -> server)
    case response = 2  // protobuf ResponseHeader (server -> client)
    case data = 3      // raw bytes, or one protobuf message (ui.listen, telemetry)
    case resize = 4    // protobuf ResizePayload for tty streams
    case cancel = 5    // cancel the stream's context
    case close = 6     // end of a stream's data, either way
}

public struct Frame: Sendable, Equatable {
    public static let headerLength = 9
    public static let maxPayload = 16 << 20

    public var streamID: UInt32
    public var kind: FrameKind
    public var payload: Data

    public init(streamID: UInt32, kind: FrameKind, payload: Data = Data()) {
        self.streamID = streamID
        self.kind = kind
        self.payload = payload
    }

    public func encoded() -> Data {
        var out = Data(capacity: Frame.headerLength + payload.count)
        let n = UInt32(payload.count)
        out.append(contentsOf: [UInt8(n >> 24), UInt8(n >> 16 & 0xff), UInt8(n >> 8 & 0xff), UInt8(n & 0xff)])
        out.append(contentsOf: [UInt8(streamID >> 24), UInt8(streamID >> 16 & 0xff), UInt8(streamID >> 8 & 0xff), UInt8(streamID & 0xff)])
        out.append(kind.rawValue)
        out.append(payload)
        return out
    }
}

public enum FrameError: Error, Equatable, CustomStringConvertible {
    case tooLarge(Int)

    public var description: String {
        switch self {
        case .tooLarge(let n): return "hostipc: frame length \(n) exceeds max \(Frame.maxPayload)"
        }
    }
}

/// Accumulates bytes off the socket and hands back whole frames.
public struct FrameDecoder: Sendable {
    private var buffer = Data()

    public init() {}

    public mutating func append(_ bytes: Data) { buffer.append(bytes) }

    /// The next complete frame, nil if the buffer doesn't hold one yet.
    /// Throws on a frame no real server sends; the connection is then unusable.
    public mutating func next() throws -> Frame? {
        while let f = try nextAny() {
            if let kind = FrameKind(rawValue: f.kind) {
                return Frame(streamID: f.id, kind: kind, payload: f.payload)
            }
            // A kind from a newer server: skip it, as Go's ServeConn does.
        }
        return nil
    }

    private mutating func nextAny() throws -> (id: UInt32, kind: UInt8, payload: Data)? {
        guard buffer.count >= Frame.headerLength else { return nil }
        let b = buffer.startIndex
        func u32(_ at: Int) -> UInt32 {
            buffer[b + at..<b + at + 4].reduce(UInt32(0)) { $0 << 8 | UInt32($1) }
        }
        let length = Int(u32(0))
        guard length <= Frame.maxPayload else { throw FrameError.tooLarge(length) }
        guard buffer.count >= Frame.headerLength + length else { return nil }
        let id = u32(4)
        let rawKind = buffer[b + 8]
        let payload = Data(buffer[b + Frame.headerLength..<b + Frame.headerLength + length])
        buffer.removeFirst(Frame.headerLength + length)
        return (id, rawKind, payload)
    }
}
