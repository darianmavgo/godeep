using System.IO;
using System.Text;
using System.Text.Json;
using GoDeep.UI;
using GoDeep.UI.Bootstrap;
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

        var remoteUri = GoDeepPipeClient.ParseRemoteEndpoint("tcp://127.0.0.1:5643");
        Check("GoDeepPipeClient.ParseRemoteEndpoint parses tcp://HOST:PORT",
            remoteUri is not null && remoteUri.Host == "127.0.0.1" && remoteUri.Port == 5643);
        Check("GoDeepPipeClient.ParseRemoteEndpoint returns null for empty",
            GoDeepPipeClient.ParseRemoteEndpoint(null) is null && GoDeepPipeClient.ParseRemoteEndpoint("  ") is null);

        Check("TextTable.StripAnsi strips CSI colors and private modes",
            TextTable.StripAnsi("\x1B[1;38:2:255:0:0mhi\x1B[?25h\x1B[0m") == "hi");
        Check("TextTable.StripAnsi strips OSC with BEL and ST terminators",
            TextTable.StripAnsi("\x1B]0;title\x07ok\x1B]8;;https://example.com\x1B\\link\x1B]8;;\x1B\\") == "oklink");
        Check("ShellSession.FindIncompleteAnsiTail detects split CSI/OSC",
            ShellSession.FindIncompleteAnsiTail("hello\x1B[32") == 5
            && ShellSession.FindIncompleteAnsiTail("hello\x1B]0;ti") == 5
            && ShellSession.FindIncompleteAnsiTail("hello\x1B[32m") == -1);

        var structured = KernelLog.ParseStructured("[   42.100] netd: dhcp lease acquired", 3);
        Check("KernelLog.ParseStructured returns typed KernelLogRow",
            structured.Seq == 3 && structured.TimeSeconds == "42.100" && structured.Subsystem == "netd" && structured.Message == "dhcp lease acquired");

        var allRows = KernelLog.ParseAll("[ 1.0] boot: start\n\n[ 2.5] vfs: mounted ram:\n");
        Check("KernelLog.ParseAll skips blank lines and assigns sequential seq",
            allRows.Count == 2 && allRows[0].Seq == 1 && allRows[1].Seq == 2 && allRows[1].Subsystem == "vfs");

        var uiTarget = new UITargetResult
        {
            Target = "windows_amd64",
            Fields = new Dictionary<string, string> { ["banquet_bar"] = "hub:Overview, procs:Processes, shell" },
        };
        var banquet = uiTarget.BanquetItems();
        Check("UITargetResult.BanquetItems parses id:label and bare entries",
            banquet.Count == 3
            && banquet[0] == new BanquetBarItem("hub", "Overview")
            && banquet[1] == new BanquetBarItem("procs", "Processes")
            && banquet[2] == new BanquetBarItem("shell", "shell"));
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

                // godeep checks and applies the hosts file and firewall
                // itself (apps/focus rootplan.go): this only asks for it.
                var hf = await client.CallAsync<FocusHostsResult>("focus.hosts");
                Check("focus.hosts names the Windows hosts file",
                    hf.Path.EndsWith(@"drivers\etc\hosts", StringComparison.OrdinalIgnoreCase), $"got {hf.Path}");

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
