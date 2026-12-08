using System.ComponentModel;
using System.Globalization;
using System.IO;
using System.Net;
using System.Runtime.CompilerServices;
using System.Text;
using System.Text.Json;
using System.Windows;
using GoDeep.UI.Bootstrap;
using GoDeep.UI.Focus;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI;

public enum PageId
{
    Hub,
    Telemetry,
    Logs,
    Procs,
    Goroutines,
    Run,
    Shell,
    Commands,
    Sql,
    Settings,
    Targets,
    Files,
    GoShare,
    Devices,
    Ports,
    Volumes,
    Features,
    Focus,
}

public sealed record PageMeta(PageId Id, string Key, string Title, string Glyph, string Section);

public sealed record PageSection(string Title, IReadOnlyList<PageMeta> Pages);

public static class PageCatalog
{
    public static readonly IReadOnlyList<PageSection> Sections =
    [
        new("godeep",
        [
            new(PageId.Hub, "hub", "Overview", "\uE9D9", "godeep"),
            new(PageId.Telemetry, "telemetry", "Telemetry", "\uE9D2", "godeep"),
            new(PageId.Logs, "logs", "Kernel Log", "\uE8A5", "godeep"),
        ]),
        new("Processes",
        [
            new(PageId.Procs, "procs", "Processes", "\uE950", "Processes"),
            new(PageId.Goroutines, "goroutines", "Goroutines", "\uE945", "Processes"),
        ]),
        new("Run",
        [
            new(PageId.Run, "run", "Command → Table", "\uE8FD", "Run"),
            new(PageId.Shell, "shell", "Shell", "\uE756", "Run"),
            new(PageId.Commands, "commands", "Commands", "\uE8FD", "Run"),
        ]),
        new("Data",
        [
            new(PageId.Sql, "sql", "SQL", "\uE968", "Data"),
            new(PageId.Settings, "settings", "Settings", "\uE713", "Data"),
            new(PageId.Targets, "targets", "Native UI Targets", "\uE80A", "Data"),
            new(PageId.Files, "files", "Files", "\uE8B7", "Data"),
            new(PageId.GoShare, "goshare", "GoShare", "\uE898", "Data"),
        ]),
        new("System",
        [
            new(PageId.Devices, "devices", "Devices", "\uE964", "System"),
            new(PageId.Ports, "ports", "IPC Ports", "\uE8AB", "System"),
            new(PageId.Volumes, "volumes", "Volumes", "\uEDA2", "System"),
            new(PageId.Features, "features", "Features", "\uE9E9", "System"),
            new(PageId.Focus, "focus", "Focus", "\uE708", "System"),
        ]),
    ];

    public static readonly IReadOnlyList<PageMeta> AllPages =
        Sections.SelectMany(s => s.Pages).ToList();

    public static readonly IReadOnlyList<string> AllKeys =
        AllPages.Select(p => p.Key).ToList();

    private static readonly Dictionary<string, PageMeta> ByKey =
        AllPages.ToDictionary(p => p.Key, StringComparer.OrdinalIgnoreCase);

    public static PageMeta Meta(PageId id) => AllPages.First(p => p.Id == id);

    public static bool TryParsePage(string? name, out PageId id)
    {
        id = PageId.Hub;
        if (string.IsNullOrWhiteSpace(name))
        {
            return false;
        }
        string n = name.Trim().ToLowerInvariant();
        if (ByKey.TryGetValue(n, out var meta))
        {
            id = meta.Id;
            return true;
        }
        switch (n)
        {
            case "processes":
            case "ps":
                id = PageId.Procs;
                return true;
            case "log":
            case "dmesg":
                id = PageId.Logs;
                return true;
            case "db":
            case "database":
                id = PageId.Sql;
                return true;
            case "target":
            case "ui_targets":
                id = PageId.Targets;
                return true;
            case "share":
            case "airdrop":
            case "drop":
                id = PageId.GoShare;
                return true;
            default:
                return false;
        }
    }
}

public enum ConnectionStatus
{
    Connecting,
    Connected,
    Failed,
}

public interface IGoDeepPage
{
    Task OnNavigatedToAsync();
    void OnNavigatedFrom();
    string GetAddress();
    event Action? AddressChanged;
}

/// <summary>
/// Shared application state, daemon connection, live telemetry &amp; dmesg streams,
/// Banquet address navigation, and Windows Focus UAC apply flow.
/// Mirrors mac-app's AppModel.swift.
/// </summary>
public sealed class AppModel : INotifyPropertyChanged, IAsyncDisposable
{
    private const int MaxTelemetrySamples = 3600;
    private const int MaxDmesgRows = 20000;

    private IpcStreamHandle? _telemetryStream;
    private IpcStreamHandle? _dmesgStream;
    private IpcStreamHandle? _uiListenStream;
    private IpcStreamHandle? _goShareStream;

    private ConnectionStatus _connection = ConnectionStatus.Connecting;
    private string _connectionMessage = "Connecting to godeep…";
    private PageId _currentPage = PageId.Hub;
    private bool _systemInSync = true;
    private bool? _lastFocusActive;
    private bool _applyingSystemHosts;
    private bool _dmesgLive;

    public GoDeepPipeClient? Client { get; private set; }
    public PingResult? Ping { get; private set; }
    public CatalogResult? Catalog { get; private set; }
    public UITargetResult? Target { get; private set; }
    public TelemetrySnapshot? Telemetry { get; private set; }
    public List<(DateTime Time, TelemetrySnapshot Snap)> TelemetryHistory { get; } = [];
    public List<string[]> DmesgRows { get; } = [];
    public FocusStatusResult? FocusStatus { get; private set; }
    public DateTimeOffset? FocusEndUtc { get; private set; }
    public IReadOnlyList<string> PlannedFirewallAddrs { get; private set; } = [];
    public GoShareStatusResult? GoShareStatus { get; private set; }

    public string? PendingCommand { get; set; }
    public string? PendingSql { get; set; }
    public string SqlDbPath { get; set; } = "";
    public string? SqlTable { get; set; }
    public string? GoroutineFilter { get; set; }
    public string FilesPath { get; set; } = "GODEEPDATA:";
    public GridIntent? PendingGridIntent { get; set; }

    public ConnectionStatus Connection
    {
        get => _connection;
        private set { _connection = value; OnPropertyChanged(); }
    }

    public string ConnectionMessage
    {
        get => _connectionMessage;
        private set { _connectionMessage = value; OnPropertyChanged(); }
    }

    public PageId CurrentPage
    {
        get => _currentPage;
        set
        {
            if (_currentPage != value)
            {
                _currentPage = value;
                OnPropertyChanged();
                PageChanged?.Invoke(value);
            }
        }
    }

    public bool SystemInSync
    {
        get => _systemInSync;
        private set { _systemInSync = value; OnPropertyChanged(); }
    }

    public bool DmesgLive
    {
        get => _dmesgLive;
        private set { _dmesgLive = value; OnPropertyChanged(); }
    }

    public event Action<PageId>? PageChanged;
    public event Action? ConnectionChanged;
    public event Action? TelemetryUpdated;
    public event Action? DmesgUpdated;
    public event Action? CatalogUpdated;
    public event Action? FocusUpdated;
    public event Action? GoShareUpdated;
    public event Action<PageId?>? ActivateWindowRequested;
    public event Action? AddressRefreshRequested;
    public event PropertyChangedEventHandler? PropertyChanged;

    public async Task ConnectAsync()
    {
        await TeardownStreamsAsync();
        if (Client is not null)
        {
            await Client.DisposeAsync();
            Client = null;
        }

        Connection = ConnectionStatus.Connecting;
        ConnectionMessage = "Connecting to godeep…";
        ConnectionChanged?.Invoke();

        try
        {
            var (client, _) = await DaemonLauncher.EnsureDaemonAndConnectAsync(msg =>
                Dispatch(() =>
                {
                    ConnectionMessage = msg;
                    ConnectionChanged?.Invoke();
                }));

            Client = client;
            Client.Disconnected += () => Dispatch(() =>
            {
                if (!ReferenceEquals(Client, client)) return;
                Client = null;
                DmesgLive = false;
                Connection = ConnectionStatus.Failed;
                ConnectionMessage = "godeep stopped (the daemon exited or was quit).";
                ConnectionChanged?.Invoke();
            });

            Ping = await client.CallAsync<PingResult>("daemon.ping");
            Catalog = await client.CallAsync<CatalogResult>("catalog.get");

            Connection = ConnectionStatus.Connected;
            ConnectionMessage = $"godeep {Ping?.Version ?? ""} · pid {Ping?.HostPid ?? 0}";
            ConnectionChanged?.Invoke();
            CatalogUpdated?.Invoke();

            await RefreshTargetAsync();
            await RefreshFocusSyncStateAsync();
            await RefreshGoShareStatusAsync();
            StartStreams(client);
        }
        catch (Exception ex)
        {
            Connection = ConnectionStatus.Failed;
            ConnectionMessage = ex.Message;
            ConnectionChanged?.Invoke();
        }
    }

    public Task ReconnectAsync() => ConnectAsync();

    public async Task ShutdownDaemonAsync()
    {
        try
        {
            // A remote godeep keeps running: there daemon.shutdown would power
            // the machine off (the service refuses it over ssh anyway).
            if (Client is not null && Client.IsConnected && !GoDeepPipeClient.IsRemote)
            {
                await Client.CallVoidAsync("daemon.shutdown");
            }
        }
        catch
        {
            // Ignore shutdown errors as daemon closes pipe.
        }
    }

    private void StartStreams(GoDeepPipeClient client)
    {
        StartUiActivationStream(client);
        StartTelemetryStream(client);
        StartDmesgStream(client);
        StartGoShareStream(client);
    }

    private void StartGoShareStream(GoDeepPipeClient client)
    {
        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await client.OpenStreamAsync("goshare.subscribe");
                _goShareStream = stream;
                _ = await stream.ResponseTask;
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    foreach (string line in Encoding.UTF8.GetString(chunk).Split('\n', StringSplitOptions.RemoveEmptyEntries))
                    {
                        _ = line;
                        await RefreshGoShareStatusAsync();
                    }
                }
            }
            catch
            {
                // Closed on teardown.
            }
        });
    }

    public async Task RefreshGoShareStatusAsync()
    {
        if (Client is null) return;
        try
        {
            var gs = await Client.CallAsync<GoShareStatusResult>("goshare.status");
            Dispatch(() =>
            {
                GoShareStatus = gs;
                GoShareUpdated?.Invoke();
            });
        }
        catch
        {
            // Ignore when daemon has no GoShare (e.g. NoNet).
        }
    }

    private void StartUiActivationStream(GoDeepPipeClient client)
    {
        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await client.OpenStreamAsync("ui.listen");
                _uiListenStream = stream;
                _ = await stream.ResponseTask;
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    foreach (string line in Encoding.UTF8.GetString(chunk).Split('\n', StringSplitOptions.RemoveEmptyEntries))
                    {
                        var ev = JsonSerializer.Deserialize<UiEvent>(line);
                        if (ev is null) continue;
                        PageId? page = PageCatalog.TryParsePage(ev.Page, out var parsed) ? parsed : null;
                        Dispatch(() => ActivateWindowRequested?.Invoke(page));
                    }
                }
            }
            catch
            {
                // Closed on teardown.
            }
        });
    }

    private void StartTelemetryStream(GoDeepPipeClient client)
    {
        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await client.OpenStreamAsync("telemetry.subscribe", new { interval_ms = 1000 });
                _telemetryStream = stream;
                _ = await stream.ResponseTask;
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    foreach (string line in Encoding.UTF8.GetString(chunk).Split('\n', StringSplitOptions.RemoveEmptyEntries))
                    {
                        var snap = JsonSerializer.Deserialize<TelemetrySnapshot>(line);
                        if (snap is null) continue;
                        Dispatch(() =>
                        {
                            Telemetry = snap;
                            TelemetryHistory.Add((DateTime.Now, snap));
                            if (TelemetryHistory.Count > MaxTelemetrySamples)
                            {
                                TelemetryHistory.RemoveRange(0, TelemetryHistory.Count - MaxTelemetrySamples);
                            }

                            bool activeChanged = _lastFocusActive != snap.FocusActive;
                            if (activeChanged)
                            {
                                _lastFocusActive = snap.FocusActive;
                                _ = RefreshFocusSyncStateAsync();
                            }
                            TelemetryUpdated?.Invoke();
                        });
                    }
                }
            }
            catch
            {
                // Closed on teardown.
            }
        });
    }

    private void StartDmesgStream(GoDeepPipeClient client)
    {
        Dispatch(() =>
        {
            DmesgRows.Clear();
            DmesgLive = true;
            DmesgUpdated?.Invoke();
        });

        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await client.OpenStreamAsync("dmesg.subscribe");
                _dmesgStream = stream;
                _ = await stream.ResponseTask;
                var pending = new StringBuilder();
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    pending.Append(Encoding.UTF8.GetString(chunk));
                    string text = pending.ToString();
                    int lastNl = text.LastIndexOf('\n');
                    if (lastNl < 0)
                    {
                        continue;
                    }
                    string complete = text[..lastNl];
                    pending.Clear();
                    if (lastNl + 1 < text.Length)
                    {
                        pending.Append(text[(lastNl + 1)..]);
                    }
                    string[] lines = complete.Split('\n');
                    Dispatch(() =>
                    {
                        foreach (string raw in lines)
                        {
                            string l = raw.TrimEnd('\r');
                            if (string.IsNullOrWhiteSpace(l)) continue;
                            DmesgRows.Add(KernelLog.ParseRow(l, DmesgRows.Count + 1));
                        }
                        if (DmesgRows.Count > MaxDmesgRows)
                        {
                            DmesgRows.RemoveRange(0, DmesgRows.Count - MaxDmesgRows);
                        }
                        DmesgUpdated?.Invoke();
                    });
                }
            }
            catch
            {
                // Closed on teardown.
            }
            finally
            {
                Dispatch(() =>
                {
                    DmesgLive = false;
                    DmesgUpdated?.Invoke();
                });
            }
        });
    }

    public async Task RefreshCatalogAsync()
    {
        if (Client is null) return;
        try
        {
            Catalog = await Client.CallAsync<CatalogResult>("catalog.get");
            Ping = await Client.CallAsync<PingResult>("daemon.ping");
            CatalogUpdated?.Invoke();
        }
        catch
        {
            // Ignore transient refresh failure.
        }
    }

    public async Task RefreshTargetAsync()
    {
        if (Client is null) return;
        try
        {
            Target = await Client.CallAsync<UITargetResult>("ui.target", new UITargetParams { Target = UITargetResult.Current });
        }
        catch
        {
            // Older daemon without ui.target.
        }
    }

    public string? GoToAddress(string raw)
    {
        AddressTarget target;
        try
        {
            target = GoDeepAddress.Resolve(raw, PageCatalog.AllKeys);
        }
        catch (Exception ex)
        {
            return ex.Message;
        }

        switch (target)
        {
            case AddressTarget.PageTarget p:
                if (!PageCatalog.TryParsePage(p.PageId, out var pid))
                {
                    return $"no page {p.PageId}";
                }
                PendingGridIntent = p.Intent;
                if (CurrentPage == pid)
                {
                    PageChanged?.Invoke(pid);
                }
                else
                {
                    CurrentPage = pid;
                }
                break;

            case AddressTarget.DatabaseTarget db:
                SqlDbPath = db.DbPath;
                SqlTable = db.Table;
                PendingSql = db.Intent.Sql;
                PendingGridIntent = db.Intent;
                if (CurrentPage == PageId.Sql)
                {
                    PageChanged?.Invoke(PageId.Sql);
                }
                else
                {
                    CurrentPage = PageId.Sql;
                }
                break;

            case AddressTarget.FolderTarget f:
                FilesPath = f.VfsPath;
                if (CurrentPage == PageId.Files)
                {
                    PageChanged?.Invoke(PageId.Files);
                }
                else
                {
                    CurrentPage = PageId.Files;
                }
                break;
        }

        AddressRefreshRequested?.Invoke();
        return null;
    }

    public void RunCommandInTable(string cmd)
    {
        PendingCommand = cmd;
        if (CurrentPage == PageId.Run)
        {
            PageChanged?.Invoke(PageId.Run);
        }
        else
        {
            CurrentPage = PageId.Run;
        }
    }

    public void OpenGoroutinesForPid(int pid)
    {
        GoroutineFilter = $"pid={pid}";
        CurrentPage = PageId.Goroutines;
    }

    public void OpenVolumeInFiles(string volumeName)
    {
        FilesPath = volumeName.EndsWith(':') ? volumeName : volumeName + ":";
        CurrentPage = PageId.Files;
    }

    public void OpenDbInSql(string dbPath)
    {
        SqlDbPath = dbPath;
        SqlTable = null;
        PendingSql = null;
        if (CurrentPage == PageId.Sql)
        {
            PageChanged?.Invoke(PageId.Sql);
        }
        else
        {
            CurrentPage = PageId.Sql;
        }
    }

    public string? PageCountBadge(PageId id) => id switch
    {
        PageId.Commands => Catalog?.Commands?.Count.ToString(),
        PageId.Devices => Catalog?.Devices?.Count.ToString(),
        PageId.Ports => Catalog?.Ports?.Count.ToString(),
        PageId.Volumes => Catalog?.Volumes?.Count.ToString(),
        PageId.Features => Catalog?.Features?.Count.ToString(),
        PageId.Procs => Telemetry?.ProcCount.ToString(),
        PageId.Goroutines => Telemetry?.Goroutines.ToString(),
        PageId.GoShare => (GoShareStatus?.PendingCount ?? Telemetry?.GoSharePending ?? 0) > 0
            ? $"{GoShareStatus?.PendingCount ?? Telemetry?.GoSharePending ?? 0}!"
            : ((GoShareStatus?.Peers.Count ?? Telemetry?.GoSharePeers ?? 0) > 0
                ? (GoShareStatus?.Peers.Count ?? Telemetry?.GoSharePeers ?? 0).ToString()
                : null),
        PageId.Focus => !SystemInSync ? "Admin" : (FocusStatus?.Active == true ? "ON" : null),
        _ => null,
    };

    // ==================== FOCUS SYNC & WINDOWS UAC ====================

    private static string FocusAppliedStampPath =>
        Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "GoDeep", "focus-applied.txt");

    private static string ReadAppliedStamp()
    {
        try
        {
            return File.Exists(FocusAppliedStampPath) ? File.ReadAllText(FocusAppliedStampPath).Trim() : "";
        }
        catch
        {
            return "";
        }
    }

    private static void WriteAppliedStamp(string stamp)
    {
        try
        {
            string? dir = Path.GetDirectoryName(FocusAppliedStampPath);
            if (!string.IsNullOrWhiteSpace(dir))
            {
                Directory.CreateDirectory(dir);
            }
            File.WriteAllText(FocusAppliedStampPath, stamp);
        }
        catch
        {
            // Best-effort local stamp persistence.
        }
    }

    public static string ComputeAppliedStamp(FocusStatusResult fs)
    {
        string endsAt = fs.EndsAt ?? "";
        string blocked = string.Join(",", (fs.BlockedHosts ?? []).OrderBy(s => s, StringComparer.Ordinal));
        string allowed = string.Join(",", (fs.AllowedHosts ?? []).OrderBy(s => s, StringComparer.Ordinal));
        return $"{endsAt}|{blocked}|{allowed}";
    }

    public static bool CheckSystemInSync(FocusStatusResult fs, IReadOnlyList<string>? plannedFirewall = null)
    {
        if (fs.HostsInSync == false)
        {
            return false;
        }
        FirewallStatus fw = FocusFirewall.QueryStatus();
        if (!fs.Active)
        {
            return fw.RuleCount == 0;
        }
        bool needsFirewall = (fs.BlockedHosts ?? []).Any(h =>
            IPAddress.TryParse(h, out _) || !FocusFirewall.FirewallExempt(h));
        if (!needsFirewall)
        {
            return true;
        }
        if (fw.RuleCount == 0
            || !string.Equals(ReadAppliedStamp(), ComputeAppliedStamp(fs), StringComparison.Ordinal))
        {
            return false;
        }
        if (plannedFirewall is { Count: > 0 })
        {
            foreach (string raw in plannedFirewall)
            {
                string? ip = FocusFirewall.PublicAddress(raw);
                if (ip is not null && !fw.BlockedAddrs.Contains(ip))
                {
                    return false;
                }
            }
        }
        return true;
    }

    public void UpdateFocusStatusSnapshot(FocusStatusResult fs, IReadOnlyList<string>? plannedFirewall = null)
    {
        FocusStatus = fs;
        _lastFocusActive = fs.Active;
        FocusEndUtc = fs.Active
            ? DateTimeOffset.UtcNow.AddSeconds(Math.Max(0, fs.RemainingSec))
            : null;
        if (!fs.Active)
        {
            PlannedFirewallAddrs = [];
        }
        else if (plannedFirewall is not null)
        {
            PlannedFirewallAddrs = plannedFirewall;
        }
        SystemInSync = CheckSystemInSync(fs, PlannedFirewallAddrs);
        FocusUpdated?.Invoke();
    }

    public async Task RefreshFocusSyncStateAsync()
    {
        if (Client is null) return;
        try
        {
            var fs = await Client.CallAsync<FocusStatusResult>("focus.status");
            IReadOnlyList<string>? planned = null;
            if (fs.Active)
            {
                try
                {
                    var hf = await Client.CallAsync<FocusHostsResult>("focus.hosts");
                    planned = hf.Firewall ?? [];
                }
                catch
                {
                    // Keep previously known planned addresses on transient errors.
                }
            }
            UpdateFocusStatusSnapshot(fs, planned);
        }
        catch
        {
            // Ignore transient IPC errors.
        }
    }

    public async Task<(string Message, bool Ok)?> ApplySystemHostsAsync()
    {
        if (Client is null || _applyingSystemHosts) return null;
        _applyingSystemHosts = true;
        try
        {
            var hf = await Client.CallAsync<FocusHostsResult>("focus.hosts");
            var st = await Client.CallAsync<FocusStatusResult>("focus.status");
            IReadOnlyList<string> planned = hf.Firewall ?? [];
            if (CheckSystemInSync(st, planned))
            {
                UpdateFocusStatusSnapshot(st, planned);
                return null;
            }
            if (!string.Equals(Path.GetFullPath(hf.Path), Path.GetFullPath(HostsFile.Path), StringComparison.OrdinalIgnoreCase))
            {
                return ($"godeep asked to write {hf.Path}, not {HostsFile.Path}", false);
            }

            DateTimeOffset? endsAt = null;
            if (!string.IsNullOrWhiteSpace(hf.EndsAt)
                && DateTimeOffset.TryParse(hf.EndsAt, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var parsedEnd))
            {
                endsAt = parsedEnd;
            }
            else if (st.Active)
            {
                endsAt = DateTimeOffset.UtcNow.AddSeconds(Math.Max(1, st.RemainingSec));
            }

            AppliedResult applied = await HostsAdmin.ApplyAsync(hf, st.Active ? endsAt : null);
            WriteAppliedStamp(st.Active ? ComputeAppliedStamp(st) : "");
            await RefreshFocusSyncStateAsync();

            if (!st.Active || (applied.Names == 0 && applied.Addrs == 0))
            {
                return ("Block ended for the whole PC: hosts cleared and Windows Firewall rules removed", true);
            }

            string msg = $"Blocked in all Windows apps: {applied.Addrs} addresses in Windows Firewall ({applied.RuleCount} rules), {applied.Names} names in hosts";
            var exemptShown = applied.Exempt.Where(e => !e.StartsWith("www.", StringComparison.OrdinalIgnoreCase)).ToList();
            if (exemptShown.Count > 0)
            {
                msg += $" · {string.Join(", ", exemptShown)} hosts-only (shares Google's servers)";
            }
            if (!applied.FirewallEnabled)
            {
                msg += " (warning: Windows Defender Firewall is disabled on the active network profile)";
            }
            return (msg, true);
        }
        catch (Exception ex)
        {
            await RefreshFocusSyncStateAsync();
            return (ex.Message, false);
        }
        finally
        {
            _applyingSystemHosts = false;
        }
    }

    private async Task TeardownStreamsAsync()
    {
        if (_telemetryStream is not null) { await _telemetryStream.DisposeAsync(); _telemetryStream = null; }
        if (_dmesgStream is not null) { await _dmesgStream.DisposeAsync(); _dmesgStream = null; }
        if (_uiListenStream is not null) { await _uiListenStream.DisposeAsync(); _uiListenStream = null; }
        if (_goShareStream is not null) { await _goShareStream.DisposeAsync(); _goShareStream = null; }
    }

    public async ValueTask DisposeAsync()
    {
        await TeardownStreamsAsync();
        if (Client is not null)
        {
            await Client.DisposeAsync();
            Client = null;
        }
    }

    private static void Dispatch(Action fn)
    {
        var d = Application.Current?.Dispatcher;
        if (d is null || d.CheckAccess())
        {
            fn();
        }
        else
        {
            d.BeginInvoke(fn);
        }
    }

    private void OnPropertyChanged([CallerMemberName] string? prop = null) =>
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(prop));
}
