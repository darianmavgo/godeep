import Foundation
import GoDeepKit
#if canImport(GoDeepCore)
import GoDeepCore
#endif

/// Manages the in-process Go kernel (`GoDeepCore.xcframework`) and opens
/// `HostIPCClient` connections over an in-process `AF_UNIX` `socketpair`.
@MainActor
final class EmbeddedEngine {
    static let shared = EmbeddedEngine()
    private var started = false

    private init() {}

    /// Sandbox directory backing `GODEEPDATA:` (`Application Support/GoDeep/User Data`).
    static var userDataDir: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory())
        return base.appendingPathComponent("GoDeep/User Data", isDirectory: true)
    }

    /// Sandbox directory backing `host:` (`Documents`, shared with the iOS Files app).
    static var documentsDir: URL {
        FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("Documents", isDirectory: true)
    }

    var kernelVersion: String? {
        #if canImport(GoDeepCore)
        guard let ptr = GoDeepVersion() else { return nil }
        defer { GoDeepFreeString(ptr) }
        return String(cString: ptr)
        #else
        return nil
        #endif
    }

    func ensureStarted() throws {
        if started { return }
        #if canImport(GoDeepCore)
        let fm = FileManager.default
        let dataURL = Self.userDataDir
        let docsURL = Self.documentsDir
        try fm.createDirectory(at: dataURL, withIntermediateDirectories: true)
        try fm.createDirectory(at: docsURL, withIntermediateDirectories: true)

        let errMsg: String? = dataURL.path.withCString { dPtr in
            docsURL.path.withCString { hPtr in
                guard let errPtr = GoDeepStart(
                    UnsafeMutablePointer(mutating: dPtr),
                    UnsafeMutablePointer(mutating: hPtr)
                ) else {
                    return nil
                }
                defer { GoDeepFreeString(errPtr) }
                return String(cString: errPtr)
            }
        }
        if let errMsg {
            throw IPCError.connect("embedded kernel failed to start: \(errMsg)")
        }
        started = true
        #else
        throw IPCError.connect("GoDeepCore.xcframework is not linked. Build it on macOS with `make ios-xcframework` (or `ios-app/bin/build`).")
        #endif
    }

    func connect() throws -> HostIPCClient {
        try ensureStarted()
        #if canImport(GoDeepCore)
        let fd = GoDeepConnect()
        guard fd >= 0 else {
            throw IPCError.connect("GoDeepConnect returned invalid descriptor (\(fd))")
        }
        return try HostIPCClient.attach(fd: fd, label: "in-process")
        #else
        throw IPCError.connect("GoDeepCore.xcframework is not linked.")
        #endif
    }

    func stop() {
        guard started else { return }
        #if canImport(GoDeepCore)
        _ = GoDeepStop()
        #endif
        started = false
    }
}
