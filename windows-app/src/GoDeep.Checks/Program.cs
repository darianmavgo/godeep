using System.IO;
using System.Text;
using System.Text.Json;
using GoDeep.UI;
using GoDeep.UI.Bootstrap;
using GoDeep.UI.Focus;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.Checks;

internal static class Program
{
    private static int _passed;
    private static int _failed;

    private static void Check(string name, bool ok, string? detail = null)
    {
        if (ok)
        {
            _passed++;
            Console.WriteLine($"  PASS  {name}");
        }
        else
        {
            _failed++;
            Console.WriteLine($"  FAIL  {name}{(string.IsNullOrEmpty(detail) ? "" : $": {detail}")}");
        }
    }

    private static async Task<int> Main()
    {
        Console.WriteLine("=== HostsFile checks ===");
        RunHostsFileChecks();

        Console.WriteLine("=== FocusFirewall checks ===");
        RunFirewallChecks();

        Console.WriteLine("=== Mac-aligned UI & Model checks ===");
        RunModelAndUiChecks();

        Console.WriteLine("=== Live Focus IPC checks ===");
        await RunLiveIpcChecksAsync();

        Console.WriteLine($"\nSummary: {_passed} passed, {_failed} failed");
        return _failed == 0 ? 0 : 1;
    }

    private static void RunModelAndUiChecks()
    {
        Check("PageCatalog has 5 sections", PageCatalog.Sections.Count == 5);
        Check("PageCatalog has 19 pages", PageCatalog.AllPages.Count == 19);
        Check("PageCatalog.TryParsePage handles Mac aliases",
            PageCatalog.TryParsePage("processes", out var p1) && p1 == PageId.Procs
            && PageCatalog.TryParsePage("dmesg", out var p2) && p2 == PageId.Logs
            && PageCatalog.TryParsePage("database", out var p3) && p3 == PageId.Sql
            && PageCatalog.TryParsePage("ui_targets", out var p4) && p4 == PageId.Targets
            && PageCatalog.TryParsePage("goshare", out var p5) && p5 == PageId.GoShare
            && PageCatalog.TryParsePage("share", out var p6) && p6 == PageId.GoShare);

        var krow = KernelLog.ParseRow("[   12.345] \x1b[32msshd: listening on :22\x1b[0m", 7);
        Check("KernelLog.ParseRow parses seq/time/subsystem/message",
            krow[0] == "7" && krow[1] == "12.345" && krow[2] == "sshd" && krow[3] == "listening on :22");

        Check("CellFormat.ByteSize formats B and MB",
            CellFormat.ByteSize(512) == "512 B" && CellFormat.ByteSize(2 * 1024 * 1024) == "2.0 MB");
        Check("CellFormat.Duration formats ms, s, and m",
            CellFormat.Duration(420) == "420 ms" && CellFormat.Duration(3500) == "3.50 s" && CellFormat.Duration(185_000) == "3m 5s");

        var tJson = TextTable.Parse("[{\"name\":\"initd\",\"pid\":1},{\"name\":\"sh\",\"pid\":2}]");
        Check("TextTable.Parse parses JSON array",
            tJson.Shape == TableShape.Json && tJson.Columns.Count == 2 && tJson.Rows.Count == 2 && tJson.Rows[0][0] == "initd");

        var tJsonl = TextTable.Parse("{\"a\":1}\n{\"a\":2}");
        Check("TextTable.Parse parses JSONL",
            tJsonl.Shape == TableShape.Json && tJsonl.Rows.Count == 2 && tJsonl.Rows[1][0] == "2");

        var tTsv = TextTable.Parse("name\tstate\ninitd\trunning\nsh\tsleep");
        Check("TextTable.Parse parses TSV",
            tTsv.Shape == TableShape.Tsv && tTsv.Columns.SequenceEqual(["name", "state"]) && tTsv.Rows.Count == 2);

        var tCsv = TextTable.Parse("name,note\n\"alpha,1\",ok\nbeta,done");
        Check("TextTable.Parse parses CSV",
            tCsv.Shape == TableShape.Csv && tCsv.Rows.Count == 2 && tCsv.Rows[0][0] == "alpha,1");

        var tKv = TextTable.Parse("version: 0.1\nboard: hosted");
        Check("TextTable.Parse parses key/value",
            tKv.Shape == TableShape.KeyValue && tKv.Rows.Count == 2 && tKv.Rows[1][1] == "hosted");

        var tAligned = TextTable.Parse("PID  PPID  NAME\n1    0     initd\n2    1     hostipc");
        Check("TextTable.Parse parses aligned columns",
            tAligned.Shape == TableShape.Columns && tAligned.Columns.SequenceEqual(["PID", "PPID", "NAME"]) && tAligned.Rows.Count == 2 && tAligned.Rows[1][2] == "hostipc");

        var aHub = GoDeepAddress.Resolve("kernel.db", PageCatalog.AllKeys);
        Check("GoDeepAddress resolves kernel.db to hub",
            aHub is AddressTarget.PageTarget ptHub && ptHub.PageId == "hub");

        var aProcs = GoDeepAddress.Resolve("kernel.db/procs/-goroutines?where=goroutines>3", PageCatalog.AllKeys);
        Check("GoDeepAddress resolves page + sort + filter",
            aProcs is AddressTarget.PageTarget ptProcs
            && ptProcs.PageId == "procs"
            && ptProcs.Intent.Sort == new SortSpec("goroutines", true)
            && ptProcs.Intent.Filter == "goroutines>3");

        var aShort = GoDeepAddress.Resolve("goroutines/-gid", PageCatalog.AllKeys);
        Check("GoDeepAddress resolves bare page shorthand",
            aShort is AddressTarget.PageTarget ptShort
            && ptShort.PageId == "goroutines"
            && ptShort.Intent.Sort == new SortSpec("gid", true));

        var aDb = GoDeepAddress.Resolve("godeep.db/settings/-updated", PageCatalog.AllKeys);
        Check("GoDeepAddress resolves godeep.db table",
            aDb is AddressTarget.DatabaseTarget dbTarget
            && dbTarget.DbPath == ""
            && dbTarget.Table == "settings"
            && dbTarget.Intent.Sort == new SortSpec("updated", true));

        var aSlice = GoDeepAddress.Resolve("godeep.db/settings/-updated[0:25]", PageCatalog.AllKeys);
        Check("GoDeepAddress composes SQL for slice",
            aSlice is AddressTarget.DatabaseTarget dbSlice
            && dbSlice.Intent.Sql is not null
            && dbSlice.Intent.Sql.Contains("LIMIT 25", StringComparison.Ordinal));

        var aFolder = GoDeepAddress.Resolve("GODEEPDATA/godeep/", PageCatalog.AllKeys);
        Check("GoDeepAddress resolves folder URL",
            aFolder is AddressTarget.FolderTarget ft && ft.VfsPath == "GODEEPDATA:godeep/");

        Check("GoDeepAddress.PageUrl formats round-trip",
            GoDeepAddress.PageUrl("procs", new SortSpec("goroutines", true), "init") == "kernel.db/procs/-goroutines?where=init");

        var catNull = JsonSerializer.Deserialize<CatalogResult>(
            "{\"commands\":null,\"features\":null,\"volumes\":null,\"ports\":null,\"devices\":null}")!;
        Check("CatalogResult null JSON slices deserialize to empty lists",
            catNull.Commands is not null && catNull.Commands.Count == 0
            && catNull.Features is not null && catNull.Features.Count == 0
            && catNull.Volumes is not null && catNull.Volumes.Count == 0
            && catNull.Ports is not null && catNull.Ports.Count == 0
            && catNull.Devices is not null && catNull.Devices.Count == 0);

        var tblNull = JsonSerializer.Deserialize<SqlTableInfo>("{\"name\":\"x\",\"kind\":\"table\",\"columns\":null}")!;
        Check("SqlTableInfo null columns deserialize to empty list",
            tblNull.Columns is not null && tblNull.Columns.Count == 0);
    }

    private static void RunHostsFileChecks()
    {
        const string baseHosts = "127.0.0.1 localhost\r\n::1 localhost\r\n";
        const string added = baseHosts +
            "\r\n# godeep-focus begin\r\n# kept by godeep focus until the block ends\r\n0.0.0.0 x.com\r\n:: x.com\r\n# godeep-focus end\r\n";

        Check("HostsFile.Refusal clean add", HostsFile.Refusal(baseHosts, added) is null);
        Check("HostsFile.Refusal clean clear", HostsFile.Refusal(added, baseHosts) is null);

        const string macStyle = baseHosts +
            "\n# godeep-focus begin\n127.0.0.1 x.com\n::1 x.com\n# godeep-focus end\n";
        Check("HostsFile.Refusal accepts loopback sinkhole replacement", HostsFile.Refusal(macStyle, added) is null);

        var names = HostsFile.BlockedNames(added);
        Check("HostsFile.BlockedNames extracts x.com", names.Count == 1 && names[0] == "x.com");

        const string outsideEdit = "127.0.0.1 localhost\r\n8.8.8.8 evil.com\r\n# godeep-focus begin\r\n0.0.0.0 x.com\r\n# godeep-focus end\r\n";
        Check("HostsFile.Refusal rejects edits outside section", HostsFile.Refusal(baseHosts, outsideEdit) is not null);

        const string unclosed = baseHosts + "\r\n# godeep-focus begin\r\n0.0.0.0 x.com\r\n";
        Check("HostsFile.Refusal rejects unclosed section", HostsFile.Refusal(baseHosts, unclosed) is not null);

        const string duplicate = baseHosts +
            "\r\n# godeep-focus begin\r\n0.0.0.0 x.com\r\n# godeep-focus end\r\n# godeep-focus begin\r\n0.0.0.0 y.com\r\n# godeep-focus end\r\n";
        Check("HostsFile.Refusal rejects duplicate section", HostsFile.Refusal(baseHosts, duplicate) is not null);

        const string badIp = baseHosts + "\r\n# godeep-focus begin\r\n1.2.3.4 x.com\r\n# godeep-focus end\r\n";
        Check("HostsFile.Refusal rejects non-sinkhole IP", HostsFile.Refusal(baseHosts, badIp) is not null);

        const string protLocal = baseHosts + "\r\n# godeep-focus begin\r\n0.0.0.0 localhost\r\n# godeep-focus end\r\n";
        Check("HostsFile.Refusal rejects localhost", HostsFile.Refusal(baseHosts, protLocal) is not null);

        const string protBcast = baseHosts + "\r\n# godeep-focus begin\r\n0.0.0.0 broadcasthost\r\n# godeep-focus end\r\n";
        Check("HostsFile.Refusal rejects broadcasthost", HostsFile.Refusal(baseHosts, protBcast) is not null);

        const string badHost = baseHosts + "\r\n# godeep-focus begin\r\n0.0.0.0 x.com;evil\r\n# godeep-focus end\r\n";
        Check("HostsFile.Refusal rejects bad hostname", HostsFile.Refusal(baseHosts, badHost) is not null);
    }

    private static void RunFirewallChecks()
    {
        Check("PublicAddress accepts IPv4", FocusFirewall.PublicAddress("172.66.0.227") == "172.66.0.227");
        Check("PublicAddress accepts IPv6", FocusFirewall.PublicAddress("2606:4700:0000:0000:0000:0000:6810:0001") == "2606:4700::6810:1");
        Check("PublicAddress unmaps IPv4-mapped IPv6", FocusFirewall.PublicAddress("::ffff:172.66.0.227") == "172.66.0.227");

        foreach (string bad in new[]
        {
            "127.0.0.1", "::1", "0.0.0.0", "::",
            "10.0.0.1", "172.16.0.1", "192.168.1.1", "100.64.0.1", "100.118.30.16",
            "169.254.1.1", "fe80::1", "fe80::1%12",
            "224.0.0.1", "255.255.255.255", "ff02::1", "fc00::1", "fec0:0:0:ffff::1",
            "1234", "example.com", "1.2.3.4/24", "",
        })
        {
            Check($"PublicAddress rejects {bad}", FocusFirewall.PublicAddress(bad) is null);
        }

        var checkedList = FocusFirewall.Check(["2606:4700::6810:1", "172.66.0.227", "::ffff:172.66.0.227"]);
        Check("FocusFirewall.Check deduplicates & sorts",
            checkedList.Count == 2 && checkedList[0] == "172.66.0.227" && checkedList[1] == "2606:4700::6810:1");

        bool threwTooMany = false;
        try
        {
            var many = Enumerable.Range(1, FocusFirewall.MaxAddrs + 1).Select(i => $"198.51.{(i >> 8) & 255}.{i & 255}");
            _ = FocusFirewall.Check(many);
        }
        catch (FocusFirewallException)
        {
            threwTooMany = true;
        }
        Check($"FocusFirewall.Check rejects > {FocusFirewall.MaxAddrs}", threwTooMany);

        var big = Enumerable.Range(1, 300).Select(i => $"203.0.{(i >> 8) & 255}.{i & 255}").ToList();
        big.Add("2606:4700::1");
        var chunks = FocusFirewall.ChunkByFamily(big, 250);
        Check("ChunkByFamily splits IPv4 and IPv6 cleanly",
            chunks.Count == 3 && chunks[0].Family == "IPv4" && chunks[0].Addrs.Count == 250
            && chunks[1].Family == "IPv4" && chunks[1].Addrs.Count == 50
            && chunks[2].Family == "IPv6" && chunks[2].Addrs.Count == 1);

        Check("FirewallExempt matches youtube.com", FocusFirewall.FirewallExempt("WWW.YouTube.com."));
        Check("FirewallExempt excludes x.com", !FocusFirewall.FirewallExempt("x.com"));

        string script = FocusFirewall.BuildEndScript(FocusFirewall.StateDir);
        Check("BuildEndScript references HNetCfg.FwPolicy2 & Schedule.Service",
            script.Contains("HNetCfg.FwPolicy2", StringComparison.Ordinal)
            && script.Contains("Schedule.Service", StringComparison.Ordinal)
            && script.Contains(FocusFirewall.TaskName, StringComparison.Ordinal));

        FirewallStatus fw = FocusFirewall.QueryStatus();
        Check($"FocusFirewall.QueryStatus live COM succeeded (rules={fw.RuleCount}, enabled={fw.Enabled})", fw.RuleCount >= 0);

        var parsedFw = FocusFirewall.ParseRemoteAddresses("162.159.140.229/255.255.255.255,172.66.0.227/32,127.0.0.1/32,2606:4700::1/128,10.0.0.1-10.0.0.1,198.51.100.2-198.51.100.2");
        Check("FocusFirewall.ParseRemoteAddresses handles masks, CIDRs, and ranges",
            parsedFw.Contains("162.159.140.229")
            && parsedFw.Contains("172.66.0.227")
            && parsedFw.Contains("2606:4700::1")
            && parsedFw.Contains("198.51.100.2")
            && !parsedFw.Contains("127.0.0.1")
            && !parsedFw.Contains("10.0.0.1"));

        string? prevBinEnv = Environment.GetEnvironmentVariable("GODEEP_BIN");
        string tmpBin = Path.Combine(Path.GetTempPath(), $"godeep-env-test-{Guid.NewGuid():N}.exe");
        try
        {
            File.WriteAllText(tmpBin, "");
            Environment.SetEnvironmentVariable("GODEEP_BIN", tmpBin);
            Check("DaemonLauncher.LocateDaemonExecutable honors GODEEP_BIN",
                string.Equals(DaemonLauncher.LocateDaemonExecutable(), tmpBin, StringComparison.OrdinalIgnoreCase));
        }
        finally
        {
            Environment.SetEnvironmentVariable("GODEEP_BIN", prevBinEnv);
            try { File.Delete(tmpBin); } catch { }
        }
    }

    private static async Task RunLiveIpcChecksAsync()
    {
        try
        {
            var (client, _) = await DaemonLauncher.EnsureDaemonAndConnectAsync();
            await using (client)
            {
                var st = await client.CallAsync<FocusStatusResult>("focus.status");
                Check("focus.status RPC succeeded", st is not null);

                var hf = await client.CallAsync<FocusHostsResult>("focus.hosts");
                Check("focus.hosts path matches HostsFile.Path",
                    string.Equals(Path.GetFullPath(hf.Path), Path.GetFullPath(HostsFile.Path), StringComparison.OrdinalIgnoreCase),
                    $"got {hf.Path}");

                string curHosts = File.Exists(HostsFile.Path)
                    ? await File.ReadAllTextAsync(HostsFile.Path, HostsFile.Utf8NoBom)
                    : "";
                string? why = HostsFile.Refusal(curHosts, hf.Content);
                Check("HostsFile.Refusal accepts daemon's focus.hosts proposal", why is null, why);

                var checkedFw = FocusFirewall.Check(hf.Firewall ?? []);
                Check($"FocusFirewall.Check validates daemon firewall list ({checkedFw.Count} addrs)", true);

                var cat = await client.CallAsync<CatalogResult>("catalog.get");
                Check("catalog.get returns non-null lists",
                    cat is not null
                    && cat.Commands is not null
                    && cat.Features is not null
                    && cat.Volumes is not null
                    && cat.Ports is not null
                    && cat.Devices is not null);

                var procs = await client.CallAsync<List<ProcInfo>>("proc.list");
                Check($"proc.list RPC succeeded ({procs?.Count ?? 0} procs)", procs is not null);

                var tables = await client.CallAsync<List<SqlTableInfo>>("sql.tables", new SqlTablesParams { DbPath = "" });
                Check($"sql.tables RPC succeeded ({tables?.Count ?? 0} tables)", tables is not null);

                var fc = await client.CallAsync<SqlQueryResult>("sql.query", new SqlQueryParams
                {
                    DbPath = "",
                    Sql = "SELECT setting, windows_amd64, godeep_arm64 FROM focus_config WHERE setting = 'hosts_file'",
                    Limit = 10,
                });
                Check("focus_config view returns hosts_file for windows_amd64 and godeep_arm64",
                    fc.Columns is not null
                    && fc.Columns.Contains("windows_amd64")
                    && fc.Columns.Contains("godeep_arm64")
                    && fc.Rows is { Count: 1 }
                    && fc.Rows[0].Count == 3
                    && fc.Rows[0][0] == "hosts_file"
                    && fc.Rows[0][1].EndsWith(@"\hosts", StringComparison.OrdinalIgnoreCase)
                    && fc.Rows[0][2] == "");

                var sbt = await client.CallAsync<SqlQueryResult>("sql.query", new SqlQueryParams
                {
                    DbPath = "",
                    Sql = "SELECT os, arch, scope, ns, key FROM settings_by_target WHERE ns = 'focus.config' LIMIT 10",
                    Limit = 10,
                });
                Check("settings_by_target view returns os/arch/scope rows",
                    sbt.Columns is not null
                    && sbt.Columns.Take(3).SequenceEqual(["os", "arch", "scope"])
                    && sbt.Rows is { Count: > 0 });

                var ts = await client.CallAsync<SqlQueryResult>("sql.query", new SqlQueryParams
                {
                    DbPath = "",
                    Sql = "SELECT ns, key, godeep_arm64 FROM target_settings WHERE ns = 'focus.config' AND key = 'enforcement'",
                    Limit = 10,
                });
                Check("target_settings view includes godeep_arm64 enforcement=netstack",
                    ts.Rows is { Count: 1 }
                    && ts.Rows[0].Count == 3
                    && ts.Rows[0][2] == "netstack");

                var gs = await client.CallAsync<GoShareStatusResult>("goshare.status");
                Check("goshare.status RPC succeeded",
                    gs is not null
                    && !string.IsNullOrWhiteSpace(gs.Id)
                    && !string.IsNullOrWhiteSpace(gs.Inbox)
                    && gs.Peers is not null
                    && gs.Trusted is not null
                    && gs.Transfers is not null);

                Check("proc.list names a process",
                    procs is { Count: > 0 } && procs.Any(p => !string.IsNullOrWhiteSpace(p.Name)),
                    procs is null ? "null" : string.Join(",", procs.Select(p => p.Name)));

                await client.CallVoidAsync("vfs.write", new VfsWriteParams { Path = "ram:finish14.txt", Text = "from-windows" });
                var file = await client.CallAsync<VfsReadResult>("vfs.read", new VfsPathParams { Path = "ram:finish14.txt" });
                Check("vfs.read returns the written file", file.Text == "from-windows", file.Text);

                await using var shell = await client.OpenStreamAsync("tty.open", new TtyOpenParams { Cols = 80, Rows = 24, Echo = false });
                ResponseHeader opened = await shell.ResponseTask.WaitAsync(TimeSpan.FromSeconds(8));
                int shellPid = opened.Result?.Deserialize<TtyOpenResult>()?.Pid ?? 0;
                Check("tty.open returns a shell pid", opened.Ok && shellPid > 0, opened.Error);
                await shell.SendDataAsync(Encoding.UTF8.GetBytes("echo hello-windows-shell\n"));
                var transcript = new StringBuilder();
                using var readStop = new CancellationTokenSource(TimeSpan.FromSeconds(8));
                try
                {
                    await foreach (byte[] chunk in shell.ReadDataAsync(readStop.Token))
                    {
                        transcript.Append(Encoding.UTF8.GetString(chunk));
                        if (transcript.ToString().Contains("hello-windows-shell", StringComparison.Ordinal))
                        {
                            break;
                        }
                    }
                }
                catch (OperationCanceledException)
                {
                }
                Check("tty.open shell printed the command",
                    transcript.ToString().Contains("hello-windows-shell", StringComparison.Ordinal),
                    transcript.ToString());
            }
        }
        catch (Exception ex)
        {
            Check("Live IPC check", false, ex.Message);
        }
    }
}
