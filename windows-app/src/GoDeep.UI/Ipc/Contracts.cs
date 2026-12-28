using System.Text.Json;
using System.Text.Json.Serialization;

namespace GoDeep.UI.Ipc;

public enum FrameKind : byte
{
    Request = 1,
    Response = 2,
    Data = 3,
    Resize = 4,
    Cancel = 5,
    Close = 6,
}

public sealed class RequestHeader
{
    [JsonPropertyName("method")]
    public string Method { get; set; } = "";

    [JsonPropertyName("params")]
    [JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)]
    public JsonElement? Params { get; set; }
}

public sealed class ResponseHeader
{
    [JsonPropertyName("ok")]
    public bool Ok { get; set; }

    [JsonPropertyName("result")]
    public JsonElement? Result { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }
}

public sealed class ResizePayload
{
    [JsonPropertyName("cols")]
    public int Cols { get; set; }

    [JsonPropertyName("rows")]
    public int Rows { get; set; }
}

public sealed class PingResult
{
    [JsonPropertyName("version")]
    public string Version { get; set; } = "";

    [JsonPropertyName("goos")]
    public string Goos { get; set; } = "";

    [JsonPropertyName("goarch")]
    public string Goarch { get; set; } = "";

    [JsonPropertyName("go_version")]
    public string GoVersion { get; set; } = "";

    [JsonPropertyName("gomaxprocs")]
    public int Gomaxprocs { get; set; }

    [JsonPropertyName("host_pid")]
    public int HostPid { get; set; }

    [JsonPropertyName("boot_unix_ms")]
    public long BootUnixMs { get; set; }

    [JsonPropertyName("uptime_ms")]
    public long UptimeMs { get; set; }

    [JsonPropertyName("ui_connected")]
    public bool UiConnected { get; set; }
}

public sealed class CommandItem
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("usage")]
    public string Usage { get; set; } = "";

    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("category")]
    public string Category { get; set; } = "";

    [JsonIgnore]
    public string Summary => Usage.Length > 110 ? Usage[..107] + "..." : Usage;
}

public sealed class FeatureInfo
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("state")]
    public string State { get; set; } = "";

    [JsonPropertyName("help")]
    public string Help { get; set; } = "";
}

public sealed class VolumeInfo
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("type")]
    public string Type { get; set; } = "";

    [JsonPropertyName("label")]
    public string Label { get; set; } = "";

    [JsonPropertyName("writable")]
    public bool Writable { get; set; }

    [JsonIgnore]
    public string ModeBadge => Writable ? "RW" : "RO";

    [JsonIgnore]
    public string DisplayTitle => $"{Name}: ({Type}, {ModeBadge})";
}

public sealed class PortInfo
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("type")]
    public string Type { get; set; } = "";

    [JsonPropertyName("calls")]
    public long Calls { get; set; }

    [JsonPropertyName("servers")]
    public int Servers { get; set; }
}

public sealed class DeviceInfo
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("compatible")]
    public string Compatible { get; set; } = "";

    [JsonPropertyName("state")]
    public string State { get; set; } = "";

    [JsonPropertyName("pid")]
    public int Pid { get; set; }

    [JsonPropertyName("restarts")]
    public int Restarts { get; set; }
}

public sealed class CatalogResult
{
    private List<CommandItem> _commands = [];
    private List<FeatureInfo> _features = [];
    private List<VolumeInfo> _volumes = [];
    private List<PortInfo> _ports = [];
    private List<DeviceInfo> _devices = [];

    [JsonPropertyName("version")]
    public string Version { get; set; } = "";

    [JsonPropertyName("board")]
    public string Board { get; set; } = "";

    [JsonPropertyName("commands")]
    public List<CommandItem> Commands { get => _commands; set => _commands = value ?? []; }

    [JsonPropertyName("features")]
    public List<FeatureInfo> Features { get => _features; set => _features = value ?? []; }

    [JsonPropertyName("volumes")]
    public List<VolumeInfo> Volumes { get => _volumes; set => _volumes = value ?? []; }

    [JsonPropertyName("ports")]
    public List<PortInfo> Ports { get => _ports; set => _ports = value ?? []; }

    [JsonPropertyName("devices")]
    public List<DeviceInfo> Devices { get => _devices; set => _devices = value ?? []; }
}

public sealed class ExecParams
{
    [JsonPropertyName("cmd")]
    public string Cmd { get; set; } = "";

    [JsonPropertyName("cwd")]
    public string? Cwd { get; set; }
}

public sealed class ExecResult
{
    [JsonPropertyName("exit_code")]
    public int ExitCode { get; set; }

    [JsonPropertyName("duration_ms")]
    public long DurationMs { get; set; }

    [JsonPropertyName("error_text")]
    public string? ErrorText { get; set; }
}

public sealed class TtyOpenParams
{
    [JsonPropertyName("cols")]
    public int Cols { get; set; } = 120;

    [JsonPropertyName("rows")]
    public int Rows { get; set; } = 36;

    [JsonPropertyName("cwd")]
    public string? Cwd { get; set; }

    [JsonPropertyName("echo")]
    public bool Echo { get; set; }
}

public sealed class TtyOpenResult
{
    [JsonPropertyName("pid")]
    public int Pid { get; set; }
}

public sealed class CompleteParams
{
    [JsonPropertyName("line")]
    public string Line { get; set; } = "";

    [JsonPropertyName("cwd")]
    public string? Cwd { get; set; }
}

public sealed class CompleteResult
{
    [JsonPropertyName("start")]
    public int Start { get; set; }

    [JsonPropertyName("candidates")]
    public List<string>? Candidates { get; set; }
}

public sealed class ProcInfo
{
    [JsonPropertyName("pid")]
    public string Pid { get; set; } = "";

    [JsonPropertyName("numeric_pid")]
    public int NumericPid { get; set; }

    [JsonPropertyName("ppid")]
    public string Ppid { get; set; } = "";

    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("state")]
    public string State { get; set; } = "";

    [JsonPropertyName("uptime")]
    public string Uptime { get; set; } = "";

    [JsonPropertyName("goroutines")]
    public int Goroutines { get; set; }

    [JsonPropertyName("goroutine_states")]
    public string GoroutineStates { get; set; } = "";

    [JsonPropertyName("killable")]
    public bool Killable { get; set; }
}

public sealed class GoroutineInfo
{
    [JsonPropertyName("gid")]
    public int Gid { get; set; }

    [JsonPropertyName("pid")]
    public int Pid { get; set; }

    [JsonPropertyName("proc")]
    public string Proc { get; set; } = "";

    [JsonPropertyName("state")]
    public string State { get; set; } = "";

    [JsonPropertyName("waiting")]
    public string Waiting { get; set; } = "";

    [JsonPropertyName("function")]
    public string Function { get; set; } = "";

    [JsonPropertyName("locked")]
    public bool Locked { get; set; }
}

public sealed class KillParams
{
    [JsonPropertyName("pid")]
    public int Pid { get; set; }
}

public sealed class VfsPathParams
{
    [JsonPropertyName("path")]
    public string Path { get; set; } = "";
}

public sealed class VfsEntry
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("path")]
    public string Path { get; set; } = "";

    [JsonPropertyName("is_dir")]
    public bool IsDir { get; set; }

    [JsonPropertyName("size")]
    public long Size { get; set; }

    [JsonPropertyName("mode")]
    public string Mode { get; set; } = "";

    [JsonPropertyName("mod_time")]
    public string ModTime { get; set; } = "";

    [JsonIgnore]
    public string IconGlyph => IsDir ? "[DIR]" : "FILE";

    [JsonIgnore]
    public string SizeText => IsDir ? "—" : FormatBytes(Size);

    private static string FormatBytes(long b) => b switch
    {
        >= 1024 * 1024 => $"{b / (1024.0 * 1024.0):F1} MB",
        >= 1024 => $"{b / 1024.0:F1} KB",
        _ => $"{b} B"
    };
}

public sealed class VfsReadResult
{
    [JsonPropertyName("path")]
    public string Path { get; set; } = "";

    [JsonPropertyName("size")]
    public long Size { get; set; }

    [JsonPropertyName("truncated")]
    public bool Truncated { get; set; }

    [JsonPropertyName("is_binary")]
    public bool IsBinary { get; set; }

    [JsonPropertyName("text")]
    public string Text { get; set; } = "";

    [JsonPropertyName("writable")]
    public bool Writable { get; set; }
}

public sealed class VfsWriteParams
{
    [JsonPropertyName("path")]
    public string Path { get; set; } = "";

    [JsonPropertyName("text")]
    public string Text { get; set; } = "";
}

public sealed class SqlTablesParams
{
    [JsonPropertyName("db_path")]
    public string DbPath { get; set; } = "";
}

public sealed class SqlColumnInfo
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("type")]
    public string Type { get; set; } = "";

    [JsonPropertyName("not_null")]
    public bool NotNull { get; set; }

    [JsonPropertyName("primary_key")]
    public bool PrimaryKey { get; set; }
}

public sealed class SqlTableInfo
{
    private List<SqlColumnInfo> _columns = [];

    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("columns")]
    public List<SqlColumnInfo> Columns { get => _columns; set => _columns = value ?? []; }

    [JsonIgnore]
    public string Subtitle => $"{Kind.ToUpperInvariant()} · {Columns.Count} cols";
}

public sealed class SqlQueryParams
{
    [JsonPropertyName("db_path")]
    public string DbPath { get; set; } = "";

    [JsonPropertyName("sql")]
    public string Sql { get; set; } = "";

    [JsonPropertyName("limit")]
    public int Limit { get; set; } = 300;
}

public sealed class SqlQueryResult
{
    [JsonPropertyName("columns")]
    public List<string>? Columns { get; set; }

    [JsonPropertyName("rows")]
    public List<List<string>>? Rows { get; set; }

    [JsonPropertyName("row_count")]
    public int RowCount { get; set; }

    [JsonPropertyName("truncated")]
    public bool Truncated { get; set; }

    [JsonPropertyName("elapsed_ms")]
    public long ElapsedMs { get; set; }
}

public sealed class FocusStatusResult
{
    [JsonPropertyName("active")]
    public bool Active { get; set; }

    [JsonPropertyName("ends_at")]
    public string? EndsAt { get; set; }

    [JsonPropertyName("remaining_sec")]
    public long RemainingSec { get; set; }

    [JsonPropertyName("blocked_hosts")]
    public List<string>? BlockedHosts { get; set; }

    [JsonPropertyName("allowed_hosts")]
    public List<string>? AllowedHosts { get; set; }

    [JsonPropertyName("host_note")]
    public string? HostNote { get; set; }

    [JsonPropertyName("sync_note")]
    public string? SyncNote { get; set; }

    /// <summary>After block/unblock/allow/unallow: the sites changed, as stored.</summary>
    [JsonPropertyName("changed")]
    public List<string>? Changed { get; set; }

    /// <summary>The sites refused, each "site: reason".</summary>
    [JsonPropertyName("rejected")]
    public List<string>? Rejected { get; set; }

    /// <summary>Hosted only: whether the system hosts file already matches the policy.</summary>
    [JsonPropertyName("hosts_in_sync")]
    public bool? HostsInSync { get; set; }
}

public sealed class FocusHostsResult
{
    [JsonPropertyName("path")]
    public string Path { get; set; } = "";

    [JsonPropertyName("content")]
    public string Content { get; set; } = "";

    [JsonPropertyName("in_sync")]
    public bool InSync { get; set; }

    [JsonPropertyName("names")]
    public List<string>? Names { get; set; }

    [JsonPropertyName("cleared")]
    public string? Cleared { get; set; }

    [JsonPropertyName("firewall")]
    public List<string>? Firewall { get; set; }

    [JsonPropertyName("firewall_exempt")]
    public List<string>? FirewallExempt { get; set; }

    [JsonPropertyName("ends_at")]
    public string? EndsAt { get; set; }
}

/// <summary>ui.target: one target's column of godeep.db's ui_targets (pkg/uitarget).</summary>
public sealed class UITargetParams
{
    [JsonPropertyName("target")]
    public string? Target { get; set; }
}

public sealed class UITargetResult
{
    [JsonPropertyName("target")]
    public string Target { get; set; } = "";

    [JsonPropertyName("fields")]
    public Dictionary<string, string>? Fields { get; set; }

    /// <summary>A comma-separated field as a list (focus_presets, pages).</summary>
    public List<string> List(string key) =>
        Fields is not null && Fields.TryGetValue(key, out var v)
            ? v.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries).ToList()
            : [];

    /// <summary>This process's column: windows_amd64 or windows_arm64.</summary>
    public static string Current =>
        "windows_" + (System.Runtime.InteropServices.RuntimeInformation.OSArchitecture == System.Runtime.InteropServices.Architecture.Arm64 ? "arm64" : "amd64");

    /// <summary>Parses banquet_bar (or falls back to pages) into structured BanquetBarItem entries.</summary>
    public IReadOnlyList<BanquetBarItem> BanquetItems()
    {
        var raw = List("banquet_bar");
        if (raw.Count == 0)
        {
            raw = List("pages");
        }
        var items = new List<BanquetBarItem>(raw.Count);
        foreach (string entry in raw)
        {
            int sep = entry.IndexOf(':');
            if (sep > 0 && sep + 1 < entry.Length)
            {
                items.Add(new BanquetBarItem(entry[..sep].Trim(), entry[(sep + 1)..].Trim()));
            }
            else
            {
                string id = entry.Trim();
                if (!string.IsNullOrEmpty(id))
                {
                    items.Add(new BanquetBarItem(id, id));
                }
            }
        }
        return items;
    }
}

public sealed record BanquetBarItem(string Id, string Label);

public sealed class FocusActionParams
{
    [JsonPropertyName("action")]
    public string Action { get; set; } = "";

    [JsonPropertyName("hosts")]
    public List<string>? Hosts { get; set; }

    [JsonPropertyName("spec")]
    public string? Spec { get; set; }
}

public sealed class SettingsItemDto
{
    [JsonPropertyName("namespace")]
    public string Namespace { get; set; } = "";

    [JsonPropertyName("key")]
    public string Key { get; set; } = "";

    [JsonPropertyName("value")]
    public string Value { get; set; } = "";

    [JsonPropertyName("updated")]
    public string Updated { get; set; } = "";
}

public sealed class SettingsMutateParams
{
    [JsonPropertyName("namespace")]
    public string Namespace { get; set; } = "";

    [JsonPropertyName("key")]
    public string Key { get; set; } = "";

    [JsonPropertyName("value")]
    public string? Value { get; set; }
}

public sealed class TelemetrySnapshot
{
    [JsonPropertyName("uptime_ms")]
    public long UptimeMs { get; set; }

    [JsonPropertyName("gomaxprocs")]
    public int Gomaxprocs { get; set; }

    [JsonPropertyName("goroutines")]
    public ulong Goroutines { get; set; }

    [JsonPropertyName("proc_count")]
    public int ProcCount { get; set; }

    [JsonPropertyName("heap_bytes")]
    public ulong HeapBytes { get; set; }

    [JsonPropertyName("total_bytes")]
    public ulong TotalBytes { get; set; }

    [JsonPropertyName("gc_cycles")]
    public ulong GcCycles { get; set; }

    [JsonPropertyName("user_cpu_seconds")]
    public double UserCpuSeconds { get; set; }

    [JsonPropertyName("focus_active")]
    public bool FocusActive { get; set; }

    [JsonPropertyName("goshare_pending")]
    public int GoSharePending { get; set; }

    [JsonPropertyName("goshare_peers")]
    public int GoSharePeers { get; set; }
}

public sealed class UiEvent
{
    [JsonPropertyName("event")]
    public string Event { get; set; } = "";

    [JsonPropertyName("page")]
    public string? Page { get; set; }
}

// --- GoShare (over GoOutside) DTOs ---

public sealed class GoShareFileDto
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("size")]
    public long Size { get; set; }

    [JsonPropertyName("mime")]
    public string? Mime { get; set; }
}

public sealed class GoSharePeerDto
{
    [JsonPropertyName("id")]
    public string Id { get; set; } = "";

    [JsonPropertyName("pub_key")]
    public string? PubKey { get; set; }

    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("os")]
    public string Os { get; set; } = "";

    [JsonPropertyName("addr")]
    public string Addr { get; set; } = "";

    [JsonPropertyName("port")]
    public int Port { get; set; }

    [JsonPropertyName("transport")]
    public string Transport { get; set; } = "";

    [JsonPropertyName("tailscale_dns")]
    public string? TailscaleDns { get; set; }

    [JsonPropertyName("on_tailnet")]
    public bool OnTailnet { get; set; }

    [JsonPropertyName("same_user")]
    public bool SameUser { get; set; }

    [JsonPropertyName("online")]
    public bool Online { get; set; }

    [JsonPropertyName("trusted")]
    public bool Trusted { get; set; }

    [JsonPropertyName("last_seen")]
    public string LastSeen { get; set; } = "";
}

public sealed class GoShareTrustedDto
{
    [JsonPropertyName("id")]
    public string Id { get; set; } = "";

    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("pub_key")]
    public string PubKey { get; set; } = "";

    [JsonPropertyName("tailscale_node")]
    public string? TailscaleNode { get; set; }

    [JsonPropertyName("added_at")]
    public string AddedAt { get; set; } = "";
}

public sealed class GoShareTransferDto
{
    private List<GoShareFileDto> _files = [];
    private List<string> _savedPaths = [];

    [JsonPropertyName("id")]
    public string Id { get; set; } = "";

    [JsonPropertyName("direction")]
    public string Direction { get; set; } = "";

    [JsonPropertyName("peer_id")]
    public string PeerId { get; set; } = "";

    [JsonPropertyName("peer_name")]
    public string PeerName { get; set; } = "";

    [JsonPropertyName("peer_os")]
    public string? PeerOs { get; set; }

    [JsonPropertyName("peer_addr")]
    public string? PeerAddr { get; set; }

    [JsonPropertyName("transport")]
    public string? Transport { get; set; }

    [JsonPropertyName("files")]
    public List<GoShareFileDto> Files { get => _files; set => _files = value ?? []; }

    [JsonPropertyName("saved_paths")]
    public List<string> SavedPaths { get => _savedPaths; set => _savedPaths = value ?? []; }

    [JsonPropertyName("total_bytes")]
    public long TotalBytes { get; set; }

    [JsonPropertyName("done_bytes")]
    public long DoneBytes { get; set; }

    [JsonPropertyName("state")]
    public string State { get; set; } = "";

    [JsonPropertyName("error")]
    public string? Error { get; set; }

    [JsonPropertyName("created_at")]
    public string CreatedAt { get; set; } = "";

    [JsonPropertyName("updated_at")]
    public string UpdatedAt { get; set; } = "";

    [JsonPropertyName("trusted")]
    public bool Trusted { get; set; }
}

public sealed class GoShareStatusResult
{
    private List<string> _transports = [];
    private List<GoSharePeerDto> _peers = [];
    private List<GoShareTrustedDto> _trusted = [];
    private List<GoShareTransferDto> _transfers = [];

    [JsonPropertyName("id")]
    public string Id { get; set; } = "";

    [JsonPropertyName("pub_key")]
    public string PubKey { get; set; } = "";

    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("os")]
    public string Os { get; set; } = "";

    [JsonPropertyName("listen_addr")]
    public string ListenAddr { get; set; } = "";

    [JsonPropertyName("listen_port")]
    public int ListenPort { get; set; }

    [JsonPropertyName("http_port")]
    public int HttpPort { get; set; }

    [JsonPropertyName("inbox")]
    public string Inbox { get; set; } = "";

    [JsonPropertyName("inbox_host_path")]
    public string? InboxHostPath { get; set; }

    [JsonPropertyName("auto_trust_tailscale")]
    public bool AutoTrustTailscale { get; set; }

    [JsonPropertyName("tailscale_running")]
    public bool TailscaleRunning { get; set; }

    [JsonPropertyName("tailscale_ip")]
    public string? TailscaleIp { get; set; }

    [JsonPropertyName("tailscale_dns")]
    public string? TailscaleDns { get; set; }

    [JsonPropertyName("transports")]
    public List<string> Transports { get => _transports; set => _transports = value ?? []; }

    [JsonPropertyName("peers")]
    public List<GoSharePeerDto> Peers { get => _peers; set => _peers = value ?? []; }

    [JsonPropertyName("trusted")]
    public List<GoShareTrustedDto> Trusted { get => _trusted; set => _trusted = value ?? []; }

    [JsonPropertyName("transfers")]
    public List<GoShareTransferDto> Transfers { get => _transfers; set => _transfers = value ?? []; }

    [JsonPropertyName("pending_count")]
    public int PendingCount { get; set; }
}

public sealed class GoShareSendParams
{
    [JsonPropertyName("target")]
    public string Target { get; set; } = "";

    [JsonPropertyName("paths")]
    public List<string> Paths { get; set; } = [];
}

public sealed class GoShareRespondParams
{
    [JsonPropertyName("transfer_id")]
    public string TransferId { get; set; } = "";

    [JsonPropertyName("accept")]
    public bool Accept { get; set; }

    [JsonPropertyName("trust")]
    public bool Trust { get; set; }
}

public sealed class GoShareUntrustParams
{
    [JsonPropertyName("id")]
    public string Id { get; set; } = "";
}

public sealed class GoShareConfigParams
{
    [JsonPropertyName("device_name")]
    public string? DeviceName { get; set; }

    [JsonPropertyName("inbox")]
    public string? Inbox { get; set; }

    [JsonPropertyName("auto_trust_tailscale")]
    public bool? AutoTrustTailscale { get; set; }
}

public sealed class GoShareEventDto
{
    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("transfer")]
    public GoShareTransferDto? Transfer { get; set; }

    [JsonPropertyName("peer")]
    public GoSharePeerDto? Peer { get; set; }
}

public sealed class GoSharePingResult
{
    [JsonPropertyName("reachable")]
    public bool Reachable { get; set; }

    [JsonPropertyName("peer")]
    public string Peer { get; set; } = "";

    [JsonPropertyName("addr")]
    public string? Addr { get; set; }

    [JsonPropertyName("transport")]
    public string? Transport { get; set; }

    [JsonPropertyName("rtt_ms")]
    public double RttMs { get; set; }

    [JsonPropertyName("os")]
    public string? Os { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }
}

// ui.view / ui.input (pkg/uiview): godeep's views, sent as XAML.
public sealed class UIPatch
{
    [JsonPropertyName("op")]
    public string Op { get; set; } = "";

    [JsonPropertyName("id")]
    public string Id { get; set; } = "";

    [JsonPropertyName("prop")]
    public string? Prop { get; set; }

    [JsonPropertyName("value")]
    public string? Value { get; set; }

    [JsonPropertyName("markup")]
    public string? Markup { get; set; }
}

public sealed class UIViewFrame
{
    [JsonPropertyName("version")]
    public ulong Version { get; set; }

    [JsonPropertyName("full")]
    public bool Full { get; set; }

    [JsonPropertyName("markup")]
    public string? Markup { get; set; }

    [JsonPropertyName("patches")]
    public List<UIPatch>? Patches { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }
}

public sealed class UIInputResult
{
    [JsonPropertyName("note")]
    public string? Note { get; set; }
}
