import Foundation

#if os(macOS)
/// Where `godeep --tray` listens, as board/hosted/control_unix.go and
/// peercred_darwin.go make it: `$TMPDIR/godeep/control.sock`, else
/// `/tmp/godeep-<uid>/control.sock`.
public enum ControlSocket {
    public static func directory(environment env: [String: String] = ProcessInfo.processInfo.environment) -> String {
        if let base = env["TMPDIR"], !base.isEmpty {
            return (base as NSString).appendingPathComponent("godeep")
        }
        return "/tmp/godeep-\(getuid())"
    }

    public static func path(environment env: [String: String] = ProcessInfo.processInfo.environment) -> String {
        if let remote = remotePath(environment: env) { return remote }
        return (directory(environment: env) as NSString).appendingPathComponent("control.sock")
    }

    /// $GODEEP_CONTROL_SOCKET: a godeep on another machine (native, or
    /// Parallels), through its sshd: `ssh -N -L PATH:localhost:5643
    /// root@HOST` (pkg/hostipc SSHForwardPort). The app then starts no
    /// daemon and never sends daemon.shutdown.
    public static func remotePath(environment env: [String: String] = ProcessInfo.processInfo.environment) -> String? {
        guard let p = env["GODEEP_CONTROL_SOCKET"], !p.isEmpty else { return nil }
        return p
    }
}

/// Connects to the user's godeep daemon, starting `godeep --tray` first if
/// nothing answers (the window's half of the Windows and Linux launchers).
public struct DaemonLauncher: Sendable {
    public var socketPath: String
    public var environment: [String: String]
    /// How long a freshly started daemon gets to open its socket.
    public var startTimeout: TimeInterval = 15

    public init(environment: [String: String] = ProcessInfo.processInfo.environment) {
        self.environment = environment
        self.socketPath = ControlSocket.path(environment: environment)
    }

    /// The godeep binary: $GODEEP_BIN, else the bundle's
    /// GoDeep.app/Contents/Helpers/godeep (not MacOS/: on a case-insensitive
    /// disk MacOS/godeep would be the app's own MacOS/GoDeep), else the
    /// repo's bin/darwin-<arch>/godeep when run from a checkout, else $PATH.
    public func daemonExecutable() -> String? {
        let fm = FileManager.default
        if let p = environment["GODEEP_BIN"], !p.isEmpty { return p }
        let exe = URL(fileURLWithPath: CommandLine.arguments[0]).resolvingSymlinksInPath()
        let helper = exe.deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("Helpers/godeep").path
        if fm.isExecutableFile(atPath: helper) { return helper }
        #if arch(arm64)
        let arch = "arm64"
        #else
        let arch = "amd64"
        #endif
        // mac-app/.build/<config>/GoDeep -> <repo>/bin/darwin-<arch>/godeep
        var dir = exe.deletingLastPathComponent()
        for _ in 0..<6 {
            let cand = dir.appendingPathComponent("bin/darwin-\(arch)/godeep").path
            if fm.isExecutableFile(atPath: cand) { return cand }
            dir = dir.deletingLastPathComponent()
        }
        for p in (environment["PATH"] ?? "/usr/local/bin:/opt/homebrew/bin").split(separator: ":") {
            let cand = "\(p)/godeep"
            if fm.isExecutableFile(atPath: cand) { return cand }
        }
        return nil
    }

    public enum Progress: Sendable { case connecting, starting(String), connected }

    /// A godeep on another machine ($GODEEP_CONTROL_SOCKET).
    public var remote: Bool { ControlSocket.remotePath(environment: environment) != nil }

    /// Connects, starting the daemon if needed. progress reports each step.
    public func connect(progress: @Sendable (Progress) -> Void = { _ in }) async throws -> HostIPCClient {
        progress(.connecting)
        if remote {
            do {
                let c = try HostIPCClient.connect(path: socketPath)
                progress(.connected)
                return c
            } catch {
                throw IPCError.connect("No tunnel at \(socketPath): run ssh -N -L \(socketPath):localhost:5643 root@HOST (\(error.localizedDescription))")
            }
        }
        if let c = try? HostIPCClient.connect(path: socketPath) {
            progress(.connected)
            return c
        }
        guard let exe = daemonExecutable() else {
            throw IPCError.connect("The godeep binary was not found beside GoDeep or in $PATH. Build it with `make hosted` in the godeep checkout, or set GODEEP_BIN.")
        }
        progress(.starting(exe))
        try spawn(exe)
        let deadline = Date().addingTimeInterval(startTimeout)
        var lastError = ""
        while Date() < deadline {
            try await Task.sleep(nanoseconds: 150_000_000)
            do {
                let c = try HostIPCClient.connect(path: socketPath)
                progress(.connected)
                return c
            } catch {
                lastError = error.localizedDescription
            }
        }
        throw IPCError.connect("godeep did not open \(socketPath) within \(Int(startTimeout)) s: \(lastError). Its log: \(logPath)")
    }

    public var logPath: String {
        ((socketPath as NSString).deletingLastPathComponent as NSString).appendingPathComponent("daemon.log")
    }

    /// Starts `godeep --tray` in its own session, so it outlives this app
    /// (as the Windows and Linux daemons outlive their windows). Its stderr
    /// goes to daemon.log beside the socket.
    func spawn(_ exe: String) throws {
        let dir = (socketPath as NSString).deletingLastPathComponent
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true,
                                                attributes: [.posixPermissions: 0o700])
        var env = environment
        // The host: volume. A GUI app's working directory is /, so give the
        // daemon the home folder instead.
        if env["GODEEP_HOST_DIR"] == nil { env["GODEEP_HOST_DIR"] = NSHomeDirectory() }

        var fa: posix_spawn_file_actions_t? = nil
        posix_spawn_file_actions_init(&fa)
        defer { posix_spawn_file_actions_destroy(&fa) }
        posix_spawn_file_actions_addopen(&fa, 0, "/dev/null", O_RDONLY, 0)
        posix_spawn_file_actions_addopen(&fa, 1, "/dev/null", O_WRONLY, 0)
        posix_spawn_file_actions_addopen(&fa, 2, logPath, O_WRONLY | O_CREAT | O_APPEND, 0o600)
        var attr: posix_spawnattr_t? = nil
        posix_spawnattr_init(&attr)
        defer { posix_spawnattr_destroy(&attr) }
        posix_spawnattr_setflags(&attr, Int16(POSIX_SPAWN_SETSID | POSIX_SPAWN_CLOEXEC_DEFAULT))

        let args = [exe, "--tray"]
        let envList = env.map { "\($0.key)=\($0.value)" }
        var cargs = args.map { strdup($0) } + [nil]
        var cenv = envList.map { strdup($0) } + [nil]
        defer {
            cargs.forEach { free($0) }
            cenv.forEach { free($0) }
        }
        var pid: pid_t = 0
        let rc = posix_spawn(&pid, exe, &fa, &attr, &cargs, &cenv)
        guard rc == 0 else {
            throw IPCError.connect("could not start \(exe): \(String(cString: strerror(rc)))")
        }
        // Reap it if it exits while we run, so no zombie stays behind.
        let p = pid
        Thread.detachNewThread { var st: Int32 = 0; waitpid(p, &st, 0) }
    }
}

/// One GoDeep window app per user, however it was started (Finder, `open`,
/// or the binary run directly, which skips Launch Services' own check): an
/// exclusive flock on ui.lock beside the control socket, held for the app's
/// life. The kernel drops it when the process exits, so a crash never
/// leaves it stuck. The daemon's daemon.lock works the same way.
public final class UIInstanceLock: @unchecked Sendable {
    private let fd: Int32

    /// The lock, or nil if another GoDeep app holds it.
    public static func acquire(directory: String = ControlSocket.directory()) -> UIInstanceLock? {
        try? FileManager.default.createDirectory(atPath: directory, withIntermediateDirectories: true,
                                                 attributes: [.posixPermissions: 0o700])
        let fd = open((directory as NSString).appendingPathComponent("ui.lock"), O_RDWR | O_CREAT | O_CLOEXEC, 0o600)
        guard fd >= 0 else { return nil }
        if flock(fd, LOCK_EX | LOCK_NB) != 0 {
            close(fd)
            return nil
        }
        return UIInstanceLock(fd: fd)
    }

    private init(fd: Int32) { self.fd = fd }

    deinit { close(fd) }  // releases the flock
}
#endif
