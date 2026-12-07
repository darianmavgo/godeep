import Foundation

// The DTOs of pkg/hostipc/protocol.go, field for field (snake_case JSON).
// Every field the Go side may omit is optional or defaulted.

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

public struct UIEvent: Codable, Sendable, Equatable {
    public var event: String
    public var page: String?
    public init(event: String, page: String? = nil) { self.event = event; self.page = page }
}
