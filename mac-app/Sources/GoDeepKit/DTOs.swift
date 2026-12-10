import Foundation

// The DTOs of pkg/hostipc, field for field. Names match the protobuf
// schema (snake_case). HostIPCClient turns them into binary protobuf.

public struct PingResult: Codable, Sendable {
    public var version: String
    public var goos: String
    public var goarch: String
    public var go_version: String
    public var gomaxprocs: Int
    public var host_pid: Int
    public var boot_unix_ms: Int64
    public var uptime_ms: Int64
    public var ui_connected: Bool
}

public struct CommandItem: Codable, Sendable {
    public var name: String
    public var usage: String
    public var kind: String
    public var category: String
}

public struct FeatureInfo: Codable, Sendable {
    public var name: String
    public var state: String
    public var help: String
}

public struct VolumeInfo: Codable, Sendable {
    public var name: String
    public var type: String
    public var label: String
    public var writable: Bool
}

public struct PortInfo: Codable, Sendable {
    public var name: String
    public var type: String
    public var calls: Int64
    public var servers: Int
}

public struct DeviceInfo: Codable, Sendable {
    public var name: String
    public var compatible: String
    public var state: String
    public var pid: Int
    public var restarts: Int
}

public struct CatalogResult: Codable, Sendable {
    public var version: String
    public var board: String
    public var commands: [CommandItem]?
    public var features: [FeatureInfo]?
    public var volumes: [VolumeInfo]?
    public var ports: [PortInfo]?
    public var devices: [DeviceInfo]?
}

public struct ExecParams: Codable, Sendable {
    public var cmd: String
    public var cwd: String?
    public init(cmd: String, cwd: String? = nil) { self.cmd = cmd; self.cwd = cwd }
}

public struct ExecResult: Codable, Sendable {
    public var exit_code: Int
    public var duration_ms: Int64
    public var error_text: String?
}

public struct CompleteParams: Codable, Sendable {
    public var line: String
    public var cwd: String?
    public init(line: String, cwd: String? = nil) { self.line = line; self.cwd = cwd }
}

public struct CompleteResult: Codable, Sendable {
    public var start: Int
    public var candidates: [String]?
}

public struct ProcInfo: Codable, Sendable {
    public var pid: String
    public var numeric_pid: Int
    public var ppid: String
    public var name: String
    public var state: String
    public var uptime: String
    public var goroutines: Int
    public var goroutine_states: String
    public var killable: Bool
}

public struct GoroutineInfo: Codable, Sendable {
    public var gid: Int
    public var pid: Int
    public var proc: String
    public var state: String
    public var waiting: String
    public var function: String
    public var locked: Bool
}

public struct PIDParams: Codable, Sendable {
    public var pid: Int
    public init(pid: Int) { self.pid = pid }
}

public struct VFSPathParams: Codable, Sendable {
    public var path: String
    public init(path: String) { self.path = path }
}

public struct VFSEntry: Codable, Sendable {
    public var name: String
    public var path: String
    public var is_dir: Bool
    public var size: Int64
    public var mode: String
    public var mod_time: String
}

public struct VFSReadResult: Codable, Sendable {
    public var path: String
    public var size: Int64
    public var truncated: Bool
    public var is_binary: Bool
    public var text: String
    public var writable: Bool
}

public struct VFSWriteParams: Codable, Sendable {
    public var path: String
    public var text: String
    public init(path: String, text: String) { self.path = path; self.text = text }
}

public struct SQLTablesParams: Codable, Sendable {
    public var db_path: String
    public init(dbPath: String = "") { db_path = dbPath }
}

public struct SQLColumnInfo: Codable, Sendable {
    public var name: String
    public var type: String
    public var not_null: Bool
    public var primary_key: Bool
}

public struct SQLTableInfo: Codable, Sendable {
    public var name: String
    public var kind: String
    public var columns: [SQLColumnInfo]?
}

public struct SQLQueryParams: Codable, Sendable {
    public var db_path: String
    public var sql: String
    public var limit: Int?
    public init(dbPath: String = "", sql: String, limit: Int? = nil) {
        db_path = dbPath
        self.sql = sql
        self.limit = limit
    }
}

public struct SQLQueryResult: Codable, Sendable {
    public var columns: [String]?
    public var rows: [[String]]?
    public var row_count: Int
    public var truncated: Bool
    public var elapsed_ms: Int64
}

public struct FocusStatusResult: Codable, Sendable {
    public var active: Bool
    public var ends_at: String?
    public var remaining_sec: Int64
    public var blocked_hosts: [String]?
    public var allowed_hosts: [String]?
    public var host_note: String?
    public var sync_note: String?
    /// After block/unblock/allow/unallow: the sites changed, as stored,
    /// and the ones refused ("site: reason").
    public var changed: [String]?
    public var rejected: [String]?
    /// Hosted: whether /etc/hosts already matches the policy.
    public var hosts_in_sync: Bool?

    public init(active: Bool, ends_at: String? = nil, remaining_sec: Int64, blocked_hosts: [String]? = nil, allowed_hosts: [String]? = nil,
                host_note: String? = nil, sync_note: String? = nil, changed: [String]? = nil, rejected: [String]? = nil) {
        self.active = active; self.ends_at = ends_at; self.remaining_sec = remaining_sec
        self.blocked_hosts = blocked_hosts; self.allowed_hosts = allowed_hosts
        self.host_note = host_note; self.sync_note = sync_note; self.changed = changed; self.rejected = rejected
    }

    /// One line for the person who asked: "Blocked cnn.com, x.com · refused …".
    public func summary(verb: String) -> String {
        var parts: [String] = []
        if let c = changed, !c.isEmpty { parts.append("\(verb) \(c.joined(separator: ", "))") }
        if let r = rejected, !r.isEmpty { parts.append("refused \(r.joined(separator: "; "))") }
        if let n = sync_note, !n.isEmpty { parts.append(n) }
        return parts.joined(separator: " · ")
    }
}

/// focus.hosts: what /etc/hosts should hold (GoDeep.app writes it as an
/// administrator: Touch ID or the password).
public struct FocusHostsResult: Codable, Sendable {
    public var path: String
    public var content: String
    public var in_sync: Bool
    public var names: [String]?
    public var cleared: String?
    /// macOS: addresses pf refuses (FocusFirewall), the names left to the
    /// hosts file, and when the block ends (RFC 3339).
    public var firewall: [String]?
    public var firewall_exempt: [String]?
    public var ends_at: String?
}

public struct FocusActionParams: Codable, Sendable {
    public var action: String
    public var hosts: [String]?
    public var spec: String?
    public init(action: String, hosts: [String]? = nil, spec: String? = nil) {
        self.action = action
        self.hosts = hosts
        self.spec = spec
    }
}

/// ui.target: one target's column of godeep.db's ui_targets table
/// (pkg/uitarget): the fields this native app is handed.
public struct UITargetParams: Encodable, Sendable {
    public var target: String?
    public init(target: String? = nil) { self.target = target }
}

public struct UITargetResult: Codable, Sendable, Equatable {
    public var target: String
    public var fields: [String: String]
    public init(target: String, fields: [String: String]) { self.target = target; self.fields = fields }

    /// This target's column name, as Go spells GOOS_GOARCH.
    public static var current: String {
        #if os(iOS)
        #if arch(arm64)
        return "ios_arm64"
        #else
        return "ios_amd64"
        #endif
        #else
        #if arch(arm64)
        return "darwin_arm64"
        #else
        return "darwin_amd64"
        #endif
        #endif
    }

    /// tray_menu: "label=page,label=!action,…" in order.
    public var trayMenu: [(label: String, target: String)] {
        guard let s = fields["tray_menu"], !s.isEmpty else { return [] }
        return s.split(separator: ",").compactMap { item in
            let parts = item.split(separator: "=", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces) }
            guard parts.count == 2, !parts[0].isEmpty, !parts[1].isEmpty else { return nil }
            return (parts[0], parts[1])
        }
    }

    public func int(_ key: String) -> Int? { fields[key].flatMap { Int($0) } }

    /// A comma-separated field as a list (focus_presets, pages).
    public func list(_ key: String) -> [String] {
        (fields[key] ?? "").split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}

public struct SettingsItem: Codable, Sendable {
    public var namespace: String
    public var key: String
    public var value: String
    public var updated: String
    public init(namespace: String, key: String, value: String, updated: String) {
        self.namespace = namespace; self.key = key; self.value = value; self.updated = updated
    }
}

public struct NamespaceParams: Codable, Sendable {
    public var namespace: String
    public init(namespace: String) { self.namespace = namespace }
}

public struct SettingsMutateParams: Codable, Sendable {
    public var namespace: String
    public var key: String
    public var value: String?
    public init(namespace: String, key: String, value: String? = nil) {
        self.namespace = namespace
        self.key = key
        self.value = value
    }
}

public struct TelemetrySnapshot: Codable, Sendable {
    public var uptime_ms: Int64
    public var gomaxprocs: Int
    public var goroutines: UInt64
    public var proc_count: Int
    public var heap_bytes: UInt64
    public var total_bytes: UInt64
    public var gc_cycles: UInt64
    public var user_cpu_seconds: Double
    public var focus_active: Bool
}

public struct TelemetryParams: Codable, Sendable {
    public var interval_ms: Int
    public init(intervalMs: Int) { interval_ms = intervalMs }
}

public struct HandledResult: Codable, Sendable {
    public var handled: Bool
}

public struct UIEvent: Codable, Sendable, Equatable {
    public var event: String
    public var page: String?
    public init(event: String, page: String? = nil) { self.event = event; self.page = page }
}

// ui.view / ui.input (pkg/uiview): godeep's views, sent as SwiftUI code.
public struct UIViewParams: Codable, Sendable {
    public var view: String
    public var format: String
    public init(view: String, format: String = "swiftui") { self.view = view; self.format = format }
}

public struct UIPatch: Codable, Sendable, Equatable {
    public var op: String
    public var id: String
    public var prop: String?
    public var value: String?
    public var markup: String?
    public init(op: String, id: String, prop: String? = nil, value: String? = nil, markup: String? = nil) {
        self.op = op; self.id = id; self.prop = prop; self.value = value; self.markup = markup
    }
}

public struct UIViewFrame: Codable, Sendable {
    public var version: UInt64?
    public var full: Bool?
    public var markup: String?
    public var patches: [UIPatch]?
    public var error: String?
    public init(version: UInt64? = nil, full: Bool? = nil, markup: String? = nil, patches: [UIPatch]? = nil, error: String? = nil) {
        self.version = version; self.full = full; self.markup = markup; self.patches = patches; self.error = error
    }
}

public struct UIInputParams: Codable, Sendable {
    public var view: String
    public var id: String
    public var event: String
    public var value: String
    public init(view: String, id: String, event: String, value: String) {
        self.view = view; self.id = id; self.event = event; self.value = value
    }
}

public struct UIInputResult: Codable, Sendable {
    public var note: String?
}
