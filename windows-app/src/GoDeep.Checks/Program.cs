using System.IO;
using GoDeep.UI.Bootstrap;
using GoDeep.UI.Focus;
using GoDeep.UI.Ipc;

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

        Console.WriteLine("=== Live Focus IPC checks ===");
        await RunLiveIpcChecksAsync();

        Console.WriteLine($"\nSummary: {_passed} passed, {_failed} failed");
        return _failed == 0 ? 0 : 1;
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
            }
        }
        catch (Exception ex)
        {
            Check("Live IPC check", false, ex.Message);
        }
    }
}
