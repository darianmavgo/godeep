using System.Collections;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Runtime.InteropServices;

namespace GoDeep.UI.Focus;

public sealed class FocusFirewallException(string message) : Exception(message);

public readonly record struct FirewallStatus(int RuleCount, bool Enabled, IReadOnlySet<string> BlockedAddrs);

/// <summary>
/// Windows Defender Firewall half of a focus block, mirroring mac-app's
/// FocusFirewall.swift and apps/focus/firewall.go: validates public IPv4/IPv6
/// addresses, chunks them into outbound block rules, generates the SYSTEM
/// scheduled end-of-block cleanup script, and inspects live firewall status.
/// </summary>
public static class FocusFirewall
{
    public const string RuleGroup = "GoDeep Focus";
    public const string RuleNamePrefix = "GoDeep Focus Block";
    public const string TaskName = "GoDeepFocusEnd";
    public const int MaxAddrs = 4096;
    public const int ChunkSize = 250;

    public static string StateDir =>
        Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.CommonApplicationData), "GoDeep", "focus");

    private static readonly string[] ExemptDomains =
    [
        "google.com",
        "youtube.com",
        "youtu.be",
        "googlevideo.com",
        "ytimg.com",
        "gstatic.com",
        "googleapis.com",
        "gmail.com",
    ];

    /// <summary>
    /// Returns whether <paramref name="name"/> shares Google's front-end servers
    /// and is therefore kept out of the IP firewall (hosts-file-only, like SelfControl).
    /// </summary>
    public static bool FirewallExempt(string name)
    {
        string n = name.Trim().TrimEnd('.').ToLowerInvariant();
        if (string.IsNullOrEmpty(n))
        {
            return false;
        }
        foreach (string d in ExemptDomains)
        {
            if (n == d || n.EndsWith("." + d, StringComparison.Ordinal))
            {
                return true;
            }
        }
        return false;
    }

    /// <summary>
    /// Canonical form of a public IPv4 or IPv6 address, or null for anything
    /// else (names, CIDR, loopback, unspecified, private, CGNAT, link-local,
    /// site-local, multicast, broadcast, zone IDs, or bare integer notation).
    /// </summary>
    public static string? PublicAddress(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return null;
        }
        string s = raw.Trim();
        if (s.Contains('%'))
        {
            return null;
        }
        if (!s.Contains(':') && s.Count(c => c == '.') != 3)
        {
            // .NET IPAddress.TryParse accepts bare integers like "1234"; require dotted quad.
            return null;
        }
        if (!IPAddress.TryParse(s, out var ip))
        {
            return null;
        }
        if (ip.IsIPv4MappedToIPv6)
        {
            ip = ip.MapToIPv4();
        }

        if (ip.AddressFamily == AddressFamily.InterNetwork)
        {
            byte[] b = ip.GetAddressBytes();
            if (b[0] == 0 || b[0] == 10 || b[0] == 127)
            {
                return null;
            }
            if (b[0] == 169 && b[1] == 254)
            {
                return null;
            }
            if (b[0] == 172 && b[1] >= 16 && b[1] <= 31)
            {
                return null;
            }
            if (b[0] == 192 && b[1] == 168)
            {
                return null;
            }
            if (b[0] == 100 && b[1] >= 64 && b[1] <= 127)
            {
                return null; // CGNAT (Tailscale)
            }
            if (b[0] >= 224)
            {
                return null; // multicast, reserved, broadcast
            }
            return ip.ToString();
        }

        if (ip.AddressFamily == AddressFamily.InterNetworkV6)
        {
            if (IPAddress.IsLoopback(ip) || ip.Equals(IPAddress.IPv6None))
            {
                return null;
            }
            byte[] b = ip.GetAddressBytes();
            if (b[0] == 0xff)
            {
                return null; // multicast ff00::/8
            }
            if ((b[0] & 0xfe) == 0xfc)
            {
                return null; // ULA fc00::/7
            }
            if (b[0] == 0xfe && (b[1] & 0xc0) == 0x80)
            {
                return null; // link-local fe80::/10
            }
            if (b[0] == 0xfe && (b[1] & 0xc0) == 0xc0)
            {
                return null; // deprecated site-local fec0::/10
            }
            return ip.ToString();
        }

        return null;
    }

    /// <summary>Validates, canonicalizes, deduplicates, and sorts firewall addresses.</summary>
    public static List<string> Check(IEnumerable<string> addrs)
    {
        var set = new HashSet<string>(StringComparer.Ordinal);
        int count = 0;
        foreach (string a in addrs)
        {
            count++;
            if (count > MaxAddrs)
            {
                throw new FocusFirewallException($"too many addresses ({count} > {MaxAddrs})");
            }
            string? canon = PublicAddress(a)
                ?? throw new FocusFirewallException($"bad address: {a}");
            set.Add(canon);
        }
        var sorted = set.ToList();
        sorted.Sort(StringComparer.Ordinal);
        return sorted;
    }

    /// <summary>Splits IPv4 and IPv6 addresses into bounded chunks per firewall rule.</summary>
    public static List<(string Family, List<string> Addrs)> ChunkByFamily(IReadOnlyList<string> checkedAddrs, int maxPerRule = ChunkSize)
    {
        if (maxPerRule <= 0)
        {
            throw new ArgumentOutOfRangeException(nameof(maxPerRule));
        }
        var v4 = new List<string>();
        var v6 = new List<string>();
        foreach (string a in checkedAddrs)
        {
            if (a.Contains(':'))
            {
                v6.Add(a);
            }
            else
            {
                v4.Add(a);
            }
        }
        var chunks = new List<(string, List<string>)>();
        AddChunks("IPv4", v4, maxPerRule, chunks);
        AddChunks("IPv6", v6, maxPerRule, chunks);
        return chunks;
    }

    private static void AddChunks(string family, List<string> list, int maxPerRule, List<(string, List<string>)> dest)
    {
        for (int i = 0; i < list.Count; i += maxPerRule)
        {
            int len = Math.Min(maxPerRule, list.Count - i);
            dest.Add((family, list.GetRange(i, len)));
        }
    }

    /// <summary>
    /// Builds the SYSTEM-owned PowerShell script run by Windows Task Scheduler
    /// when a focus block ends: removes GoDeep Focus firewall rules, restores the
    /// hosts file only if it still matches what was written at block start, flushes
    /// DNS, removes state files, and deletes the scheduled task.
    /// </summary>
    public static string BuildEndScript(string stateDir)
    {
        string qState = PsQuote(stateDir);
        string qHosts = PsQuote(HostsFile.Path);
        string qGroup = PsQuote(RuleGroup);
        string qPrefix = PsQuote(RuleNamePrefix);
        string qTask = PsQuote(TaskName);

        return $$"""
            # godeep focus: ends the block (written by GoDeepUI as Administrator)
            $ErrorActionPreference = 'SilentlyContinue'
            $stateDir = {{qState}}
            $hostsPath = {{qHosts}}
            $appliedPath = Join-Path $stateDir 'hosts.applied'
            $clearedPath = Join-Path $stateDir 'hosts.cleared'
            $endScript = Join-Path $stateDir 'end.ps1'

            try {
                $fw = New-Object -ComObject HNetCfg.FwPolicy2
                $toRemove = @()
                foreach ($r in $fw.Rules) {
                    if ($r.Grouping -eq {{qGroup}} -or ($r.Name -and $r.Name.StartsWith({{qPrefix}}, [System.StringComparison]::OrdinalIgnoreCase))) {
                        $toRemove += $r.Name
                    }
                }
                foreach ($name in $toRemove) {
                    $fw.Rules.Remove($name)
                }
            } catch {}

            if ((Test-Path -LiteralPath $appliedPath) -and (Test-Path -LiteralPath $clearedPath)) {
                try {
                    $curBytes = [System.IO.File]::ReadAllBytes($hostsPath)
                    $appBytes = [System.IO.File]::ReadAllBytes($appliedPath)
                    if ([System.Linq.Enumerable]::SequenceEqual($curBytes, $appBytes)) {
                        $item = Get-Item -LiteralPath $hostsPath -Force
                        if ($item.IsReadOnly) { $item.IsReadOnly = $false }
                        $clrBytes = [System.IO.File]::ReadAllBytes($clearedPath)
                        [System.IO.File]::WriteAllBytes($hostsPath, $clrBytes)
                    }
                } catch {}
            }

            try {
                $ipcfg = Join-Path $env:SystemRoot 'System32\ipconfig.exe'
                if (Test-Path -LiteralPath $ipcfg) {
                    & $ipcfg /flushdns | Out-Null
                }
            } catch {}

            Remove-Item -LiteralPath $appliedPath, $clearedPath, $endScript -Force -ErrorAction SilentlyContinue

            try {
                $ts = New-Object -ComObject Schedule.Service
                $ts.Connect()
                $ts.GetFolder('\').DeleteTask({{qTask}}, 0)
            } catch {}

            """;
    }

    private static string PsQuote(string s) => "'" + s.Replace("'", "''", StringComparison.Ordinal) + "'";

    /// <summary>
    /// Non-admin read of Windows Defender Firewall via HNetCfg.FwPolicy2 COM to
    /// inspect active profile state and enabled GoDeep Focus rules.
    /// </summary>
    /// <summary>
    /// Parses Windows Defender Firewall's COM <c>RemoteAddresses</c> string
    /// (for example <c>162.159.140.229/255.255.255.255</c> or comma-separated
    /// host ranges) into canonical public IP strings.
    /// </summary>
    public static HashSet<string> ParseRemoteAddresses(string? raw)
    {
        var outSet = new HashSet<string>(StringComparer.Ordinal);
        if (string.IsNullOrWhiteSpace(raw))
        {
            return outSet;
        }
        foreach (string part in raw.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
        {
            int slash = part.IndexOf('/');
            if (slash > 0)
            {
                string mask = part[(slash + 1)..].Trim();
                if (mask is "255.255.255.255" or "32" or "128" or "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff")
                {
                    string? ip = PublicAddress(part[..slash]);
                    if (ip is not null) outSet.Add(ip);
                }
                continue;
            }
            int dash = part.IndexOf('-');
            if (dash > 0)
            {
                string? a = PublicAddress(part[..dash]);
                string? b = PublicAddress(part[(dash + 1)..]);
                if (a is not null && string.Equals(a, b, StringComparison.Ordinal))
                {
                    outSet.Add(a);
                }
                continue;
            }
            string? single = PublicAddress(part);
            if (single is not null)
            {
                outSet.Add(single);
            }
        }
        return outSet;
    }

    public static FirewallStatus QueryStatus()
    {
        var blocked = new HashSet<string>(StringComparer.Ordinal);
        try
        {
            Type? fwType = Type.GetTypeFromProgID("HNetCfg.FwPolicy2");
            if (fwType is null)
            {
                return new FirewallStatus(0, false, blocked);
            }
            dynamic fw = Activator.CreateInstance(fwType)!;
            try
            {
                int currentProfiles = (int)fw.CurrentProfileTypes;
                bool enabled = false;
                foreach (int prof in new[] { 1, 2, 4 })
                {
                    if ((currentProfiles & prof) != 0 && (bool)fw.FirewallEnabled(prof))
                    {
                        enabled = true;
                        break;
                    }
                }
                if (currentProfiles == 0)
                {
                    enabled = (bool)fw.FirewallEnabled(1) || (bool)fw.FirewallEnabled(2) || (bool)fw.FirewallEnabled(4);
                }

                int count = 0;
                foreach (dynamic rule in (IEnumerable)fw.Rules)
                {
                    try
                    {
                        string? group = rule.Grouping as string;
                        string? name = rule.Name as string;
                        bool isOurs = string.Equals(group, RuleGroup, StringComparison.Ordinal)
                            || (name is not null && name.StartsWith(RuleNamePrefix, StringComparison.OrdinalIgnoreCase));
                        if (isOurs && (bool)rule.Enabled)
                        {
                            count++;
                            foreach (string addr in ParseRemoteAddresses(rule.RemoteAddresses as string))
                            {
                                blocked.Add(addr);
                            }
                        }
                    }
                    finally
                    {
                        if (Marshal.IsComObject(rule))
                        {
                            Marshal.ReleaseComObject(rule);
                        }
                    }
                }
                return new FirewallStatus(count, enabled, blocked);
            }
            finally
            {
                if (Marshal.IsComObject(fw))
                {
                    Marshal.ReleaseComObject(fw);
                }
            }
        }
        catch
        {
            return new FirewallStatus(0, false, blocked);
        }
    }
}
