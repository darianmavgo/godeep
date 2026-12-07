using System.Collections;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text.Json;
using System.Text.Json.Serialization;
using GoDeep.UI.Ipc;

namespace GoDeep.UI.Focus;

public sealed class HostsAdminException(string message, bool cancelled = false) : Exception(message)
{
    public bool Cancelled { get; } = cancelled;
}

public sealed class FocusApplyPlan
{
    [JsonPropertyName("hosts_path")]
    public string HostsPath { get; set; } = "";

    [JsonPropertyName("hosts_content")]
    public string HostsContent { get; set; } = "";

    [JsonPropertyName("hosts_cleared")]
    public string HostsCleared { get; set; } = "";

    [JsonPropertyName("write_hosts")]
    public bool WriteHosts { get; set; }

    [JsonPropertyName("firewall_addrs")]
    public List<string> FirewallAddrs { get; set; } = [];

    [JsonPropertyName("blocking")]
    public bool Blocking { get; set; }

    [JsonPropertyName("ends_at_utc")]
    public string? EndsAtUtc { get; set; }
}

public sealed class FocusApplyOutput
{
    [JsonPropertyName("ok")]
    public bool Ok { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }

    [JsonPropertyName("rule_count")]
    public int RuleCount { get; set; }

    [JsonPropertyName("firewall_enabled")]
    public bool FirewallEnabled { get; set; }
}

public readonly record struct AppliedResult(
    int Names,
    int Addrs,
    IReadOnlyList<string> Exempt,
    int RuleCount,
    bool FirewallEnabled);

/// <summary>
/// Applies or clears a system-wide focus block on Windows 11 through a single
/// UAC Administrator prompt: writes C:\Windows\System32\drivers\etc\hosts in place,
/// installs/removes Windows Defender Firewall outbound rules, closes existing TCP
/// connections to blocked IPv4 targets, flushes DNS, and registers a SYSTEM-owned
/// Scheduled Task to undo both automatically when the timer expires.
/// </summary>
public static class HostsAdmin
{
    private const int ErrorCancelled = 1223;
    private const int NetFwActionBlock = 0;
    private const int NetFwRuleDirOut = 2;
    private const int NetFwProfile2All = 0x7FFFFFFF;
    private const int NetFwIpProtocolAny = 256;

    private const int TaskCreateOrUpdate = 6;
    private const int TaskLogonServiceAccount = 5;
    private const int TaskRunLevelHighest = 1;
    private const int TaskTriggerTime = 1;
    private const int TaskActionExec = 0;

    [DllImport("dnsapi.dll", EntryPoint = "DnsFlushResolverCache")]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool DnsFlushResolverCache();

    [DllImport("iphlpapi.dll", SetLastError = true)]
    private static extern uint GetTcpTable(nint pTcpTable, ref uint pdwSize, [MarshalAs(UnmanagedType.Bool)] bool bOrder);

    [DllImport("iphlpapi.dll", SetLastError = true)]
    private static extern uint SetTcpEntry(ref MibTcpRow pTcpRow);

    [StructLayout(LayoutKind.Sequential)]
    private struct MibTcpRow
    {
        public uint State;
        public uint LocalAddr;
        public uint LocalPort;
        public uint RemoteAddr;
        public uint RemotePort;
    }

    public static async Task<AppliedResult> ApplyAsync(FocusHostsResult hf, DateTimeOffset? endsAt)
    {
        string expectedHosts = Path.GetFullPath(HostsFile.Path);
        string proposedHosts = string.IsNullOrWhiteSpace(hf.Path) ? "" : Path.GetFullPath(hf.Path);
        if (!string.Equals(proposedHosts, expectedHosts, StringComparison.OrdinalIgnoreCase))
        {
            throw new HostsAdminException($"GoDeep refused to write {hf.Path} instead of {HostsFile.Path}.");
        }

        string current = File.Exists(HostsFile.Path)
            ? await File.ReadAllTextAsync(HostsFile.Path, HostsFile.Utf8NoBom)
            : "";
        bool writeHosts = !string.Equals(current, hf.Content, StringComparison.Ordinal);
        if (writeHosts)
        {
            string? why = HostsFile.Refusal(current, hf.Content);
            if (why is not null)
            {
                throw new HostsAdminException($"GoDeep refused to apply the block: {why}.");
            }
        }
        string cleared = hf.Cleared ?? current;
        string? clearWhy = HostsFile.Refusal(hf.Content, cleared);
        if (clearWhy is not null)
        {
            throw new HostsAdminException($"GoDeep refused end-of-block hosts file: {clearWhy}.");
        }

        List<string> addrs;
        try
        {
            addrs = FocusFirewall.Check(hf.Firewall ?? []);
        }
        catch (FocusFirewallException ex)
        {
            throw new HostsAdminException($"GoDeep refused bad firewall address list ({ex.Message}).");
        }

        var names = hf.Names ?? [];
        bool blocking = names.Count > 0 || addrs.Count > 0;
        DateTimeOffset endUtc = DateTimeOffset.UtcNow;
        if (blocking)
        {
            if (endsAt is null || endsAt.Value <= DateTimeOffset.UtcNow)
            {
                throw new HostsAdminException("GoDeep refused to apply the block: the block has already ended.");
            }
            endUtc = endsAt.Value.ToUniversalTime();
        }

        string tempDir = Path.Combine(Path.GetTempPath(), $"godeep-focus-{Guid.NewGuid():N}");
        Directory.CreateDirectory(tempDir);
        try
        {
            string planPath = Path.Combine(tempDir, "plan.json");
            string resultPath = Path.Combine(tempDir, "result.json");

            var plan = new FocusApplyPlan
            {
                HostsPath = HostsFile.Path,
                HostsContent = hf.Content,
                HostsCleared = cleared,
                WriteHosts = writeHosts,
                FirewallAddrs = addrs,
                Blocking = blocking,
                EndsAtUtc = blocking ? endUtc.ToString("O") : null,
            };
            await File.WriteAllBytesAsync(planPath, JsonSerializer.SerializeToUtf8Bytes(plan));

            string exePath = Environment.ProcessPath
                ?? throw new HostsAdminException("Unable to locate GoDeepUI.exe for elevation.");

            var psi = new ProcessStartInfo
            {
                FileName = exePath,
                Arguments = $"--apply-focus \"{planPath}\" \"{resultPath}\"",
                UseShellExecute = true,
                Verb = "runas",
                WindowStyle = ProcessWindowStyle.Hidden,
            };

            Process proc;
            try
            {
                proc = Process.Start(psi)
                    ?? throw new HostsAdminException("Couldn't launch elevated GoDeep helper.");
            }
            catch (Win32Exception ex) when (ex.NativeErrorCode == ErrorCancelled)
            {
                throw new HostsAdminException(
                    "Not applied to the rest of Windows: Administrator permission was cancelled.",
                    cancelled: true);
            }

            using (proc)
            {
                await proc.WaitForExitAsync();
            }

            if (!File.Exists(resultPath))
            {
                throw new HostsAdminException($"Elevated helper exited ({proc.ExitCode}) without a result.");
            }

            FocusApplyOutput? output = JsonSerializer.Deserialize<FocusApplyOutput>(
                await File.ReadAllBytesAsync(resultPath));
            if (output is null || !output.Ok)
            {
                throw new HostsAdminException(output?.Error ?? "Elevated helper failed.");
            }

            if (writeHosts)
            {
                string after = File.Exists(HostsFile.Path)
                    ? await File.ReadAllTextAsync(HostsFile.Path, HostsFile.Utf8NoBom)
                    : "";
                if (!string.Equals(after, hf.Content, StringComparison.Ordinal))
                {
                    throw new HostsAdminException($"{HostsFile.Path} doesn't hold the new text after writing.");
                }
            }

            if (blocking && addrs.Count > 0 && output.RuleCount == 0)
            {
                throw new HostsAdminException("Windows Defender Firewall did not accept the Focus block rules.");
            }

            return new AppliedResult(
                Names: names.Count,
                Addrs: addrs.Count,
                Exempt: hf.FirewallExempt ?? [],
                RuleCount: output.RuleCount,
                FirewallEnabled: output.FirewallEnabled);
        }
        finally
        {
            try
            {
                Directory.Delete(tempDir, recursive: true);
            }
            catch
            {
                // Best-effort temp cleanup.
            }
        }
    }

    /// <summary>
    /// Runs inside the UAC-elevated <c>GoDeepUI.exe --apply-focus plan.json result.json</c> process.
    /// Re-validates everything from scratch so the elevated helper never trusts an unvalidated plan.
    /// </summary>
    public static int RunElevatedHelper(string planPath, string resultPath)
    {
        FocusApplyOutput output;
        int exitCode;
        try
        {
            byte[] planBytes = File.ReadAllBytes(planPath);
            FocusApplyPlan plan = JsonSerializer.Deserialize<FocusApplyPlan>(planBytes)
                ?? throw new InvalidOperationException("Empty focus plan.");

            string expectedHosts = Path.GetFullPath(HostsFile.Path);
            string planHosts = Path.GetFullPath(plan.HostsPath);
            if (!string.Equals(planHosts, expectedHosts, StringComparison.OrdinalIgnoreCase))
            {
                throw new InvalidOperationException($"Refusing to write {plan.HostsPath}.");
            }

            string current = File.Exists(HostsFile.Path)
                ? File.ReadAllText(HostsFile.Path, HostsFile.Utf8NoBom)
                : "";
            if (plan.WriteHosts)
            {
                string? why = HostsFile.Refusal(current, plan.HostsContent);
                if (why is not null)
                {
                    throw new InvalidOperationException(why);
                }
            }
            string? clearWhy = HostsFile.Refusal(plan.HostsContent, plan.HostsCleared);
            if (clearWhy is not null)
            {
                throw new InvalidOperationException($"end-of-block hosts file: {clearWhy}");
            }

            List<string> checkedAddrs = FocusFirewall.Check(plan.FirewallAddrs);

            string stateDir = FocusFirewall.StateDir;
            EnsureLockedStateDir(stateDir);

            if (plan.WriteHosts)
            {
                WriteHostsInPlace(HostsFile.Path, HostsFile.Utf8NoBom.GetBytes(plan.HostsContent));
            }

            RemoveAllFocusFirewallRules();
            DeleteScheduledTask(FocusFirewall.TaskName);

            string appliedPath = Path.Combine(stateDir, "hosts.applied");
            string clearedPath = Path.Combine(stateDir, "hosts.cleared");
            string endScriptPath = Path.Combine(stateDir, "end.ps1");

            if (plan.Blocking)
            {
                AddFocusFirewallRules(checkedAddrs);
                KillExistingTcpConnections(checkedAddrs);

                byte[] appliedBytes = File.Exists(HostsFile.Path)
                    ? File.ReadAllBytes(HostsFile.Path)
                    : [];
                File.WriteAllBytes(appliedPath, appliedBytes);
                File.WriteAllBytes(clearedPath, HostsFile.Utf8NoBom.GetBytes(plan.HostsCleared));
                File.WriteAllText(endScriptPath, FocusFirewall.BuildEndScript(stateDir), HostsFile.Utf8NoBom);

                DateTimeOffset endUtc = DateTimeOffset.UtcNow.AddMinutes(1);
                if (!string.IsNullOrWhiteSpace(plan.EndsAtUtc)
                    && DateTimeOffset.TryParse(plan.EndsAtUtc, out var parsedEnd))
                {
                    endUtc = parsedEnd.ToUniversalTime();
                }
                RegisterEndTask(FocusFirewall.TaskName, endScriptPath, endUtc);
            }
            else
            {
                TryDeleteFile(appliedPath);
                TryDeleteFile(clearedPath);
                TryDeleteFile(endScriptPath);
            }

            FlushSystemDns();
            FirewallStatus fw = FocusFirewall.QueryStatus();
            output = new FocusApplyOutput
            {
                Ok = true,
                RuleCount = fw.RuleCount,
                FirewallEnabled = fw.Enabled,
            };
            exitCode = 0;
        }
        catch (Exception ex)
        {
            output = new FocusApplyOutput
            {
                Ok = false,
                Error = ex.Message,
            };
            exitCode = 1;
        }

        try
        {
            File.WriteAllBytes(resultPath, JsonSerializer.SerializeToUtf8Bytes(output));
        }
        catch
        {
            // Ignore write errors if resultPath's directory vanished.
        }
        return exitCode;
    }

    private static void EnsureLockedStateDir(string stateDir)
    {
        var dirInfo = Directory.CreateDirectory(stateDir);
        var sec = new DirectorySecurity();
        sec.SetAccessRuleProtection(isProtected: true, preserveInheritance: false);
        var systemSid = new SecurityIdentifier(WellKnownSidType.LocalSystemSid, null);
        var adminsSid = new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null);
        const InheritanceFlags inherit = InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit;
        sec.AddAccessRule(new FileSystemAccessRule(systemSid, FileSystemRights.FullControl, inherit, PropagationFlags.None, AccessControlType.Allow));
        sec.AddAccessRule(new FileSystemAccessRule(adminsSid, FileSystemRights.FullControl, inherit, PropagationFlags.None, AccessControlType.Allow));
        dirInfo.SetAccessControl(sec);
    }

    private static void WriteHostsInPlace(string path, byte[] bytes)
    {
        string? dir = Path.GetDirectoryName(path);
        if (!string.IsNullOrWhiteSpace(dir))
        {
            Directory.CreateDirectory(dir);
        }
        if (File.Exists(path))
        {
            FileAttributes attrs = File.GetAttributes(path);
            if ((attrs & FileAttributes.ReadOnly) != 0)
            {
                File.SetAttributes(path, attrs & ~FileAttributes.ReadOnly);
            }
        }
        File.WriteAllBytes(path, bytes);
    }

    private static void RemoveAllFocusFirewallRules()
    {
        Type? fwType = Type.GetTypeFromProgID("HNetCfg.FwPolicy2")
            ?? throw new InvalidOperationException("HNetCfg.FwPolicy2 COM class is unavailable.");
        dynamic fw = Activator.CreateInstance(fwType)!;
        try
        {
            var toRemove = new List<string>();
            foreach (dynamic rule in (IEnumerable)fw.Rules)
            {
                try
                {
                    string? group = rule.Grouping as string;
                    string? name = rule.Name as string;
                    bool isOurs = string.Equals(group, FocusFirewall.RuleGroup, StringComparison.Ordinal)
                        || (name is not null && name.StartsWith(FocusFirewall.RuleNamePrefix, StringComparison.OrdinalIgnoreCase));
                    if (isOurs && !string.IsNullOrEmpty(name))
                    {
                        toRemove.Add(name);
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
            foreach (string name in toRemove)
            {
                fw.Rules.Remove(name);
            }
        }
        finally
        {
            if (Marshal.IsComObject(fw))
            {
                Marshal.ReleaseComObject(fw);
            }
        }
    }

    private static void AddFocusFirewallRules(List<string> checkedAddrs)
    {
        if (checkedAddrs.Count == 0)
        {
            return;
        }
        Type? fwType = Type.GetTypeFromProgID("HNetCfg.FwPolicy2")
            ?? throw new InvalidOperationException("HNetCfg.FwPolicy2 COM class is unavailable.");
        Type? ruleType = Type.GetTypeFromProgID("HNetCfg.FWRule")
            ?? throw new InvalidOperationException("HNetCfg.FWRule COM class is unavailable.");

        dynamic fw = Activator.CreateInstance(fwType)!;
        try
        {
            var chunks = FocusFirewall.ChunkByFamily(checkedAddrs);
            for (int i = 0; i < chunks.Count; i++)
            {
                var (family, addrs) = chunks[i];
                dynamic rule = Activator.CreateInstance(ruleType)!;
                try
                {
                    rule.Name = chunks.Count == 1
                        ? $"{FocusFirewall.RuleNamePrefix} ({family})"
                        : $"{FocusFirewall.RuleNamePrefix} ({family} #{i + 1})";
                    rule.Description = "GoDeep Focus distraction blocker outbound rule (auto-removed when block ends)";
                    rule.Grouping = FocusFirewall.RuleGroup;
                    rule.Direction = NetFwRuleDirOut;
                    rule.Action = NetFwActionBlock;
                    rule.Profiles = NetFwProfile2All;
                    rule.Protocol = NetFwIpProtocolAny;
                    rule.RemoteAddresses = string.Join(",", addrs);
                    rule.Enabled = true;
                    fw.Rules.Add(rule);
                }
                finally
                {
                    if (Marshal.IsComObject(rule))
                    {
                        Marshal.ReleaseComObject(rule);
                    }
                }
            }
        }
        finally
        {
            if (Marshal.IsComObject(fw))
            {
                Marshal.ReleaseComObject(fw);
            }
        }
    }

    private static void DeleteScheduledTask(string taskName)
    {
        try
        {
            Type? tsType = Type.GetTypeFromProgID("Schedule.Service");
            if (tsType is null)
            {
                return;
            }
            dynamic ts = Activator.CreateInstance(tsType)!;
            try
            {
                ts.Connect();
                dynamic folder = ts.GetFolder(@"\");
                try
                {
                    folder.DeleteTask(taskName, 0);
                }
                catch
                {
                    // Ignore when task does not exist.
                }
                finally
                {
                    if (Marshal.IsComObject(folder))
                    {
                        Marshal.ReleaseComObject(folder);
                    }
                }
            }
            finally
            {
                if (Marshal.IsComObject(ts))
                {
                    Marshal.ReleaseComObject(ts);
                }
            }
        }
        catch
        {
            // Ignore cleanup errors.
        }
    }

    private static void RegisterEndTask(string taskName, string endScriptPath, DateTimeOffset endsAtUtc)
    {
        DateTimeOffset minTrigger = DateTimeOffset.UtcNow.AddSeconds(2);
        DateTimeOffset triggerAt = endsAtUtc > minTrigger ? endsAtUtc : minTrigger;

        Type? tsType = Type.GetTypeFromProgID("Schedule.Service")
            ?? throw new InvalidOperationException("Schedule.Service COM class is unavailable.");
        dynamic ts = Activator.CreateInstance(tsType)!;
        try
        {
            ts.Connect();
            dynamic td = ts.NewTask(0);
            try
            {
                td.RegistrationInfo.Description = "Automatically ends GoDeep Focus block (removes firewall rules and restores hosts)";

                td.Principal.UserId = "SYSTEM";
                td.Principal.LogonType = TaskLogonServiceAccount;
                td.Principal.RunLevel = TaskRunLevelHighest;

                td.Settings.Enabled = true;
                td.Settings.Hidden = true;
                td.Settings.StartWhenAvailable = true;
                td.Settings.DisallowStartIfOnBatteries = false;
                td.Settings.StopIfGoingOnBatteries = false;
                td.Settings.ExecutionTimeLimit = "PT5M";

                dynamic trigger = td.Triggers.Create(TaskTriggerTime);
                trigger.StartBoundary = triggerAt.UtcDateTime.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'");
                trigger.Enabled = true;

                string psExe = Path.Combine(Environment.SystemDirectory, "WindowsPowerShell", "v1.0", "powershell.exe");
                dynamic action = td.Actions.Create(TaskActionExec);
                action.Path = psExe;
                action.Arguments = $"-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File \"{endScriptPath}\"";

                dynamic rootFolder = ts.GetFolder(@"\");
                try
                {
                    rootFolder.RegisterTaskDefinition(
                        taskName,
                        td,
                        TaskCreateOrUpdate,
                        "SYSTEM",
                        null,
                        TaskLogonServiceAccount,
                        null);
                }
                finally
                {
                    if (Marshal.IsComObject(rootFolder))
                    {
                        Marshal.ReleaseComObject(rootFolder);
                    }
                }
            }
            finally
            {
                if (Marshal.IsComObject(td))
                {
                    Marshal.ReleaseComObject(td);
                }
            }
        }
        finally
        {
            if (Marshal.IsComObject(ts))
            {
                Marshal.ReleaseComObject(ts);
            }
        }
    }

    private static void KillExistingTcpConnections(List<string> checkedAddrs)
    {
        var v4Targets = new HashSet<uint>();
        foreach (string s in checkedAddrs)
        {
            if (!s.Contains(':') && IPAddress.TryParse(s, out var ip) && ip.AddressFamily == AddressFamily.InterNetwork)
            {
                byte[] b = ip.GetAddressBytes();
                uint raw = BitConverter.ToUInt32(b, 0);
                v4Targets.Add(raw);
            }
        }
        if (v4Targets.Count == 0)
        {
            return;
        }

        try
        {
            uint size = 0;
            _ = GetTcpTable(0, ref size, false);
            if (size == 0)
            {
                return;
            }
            nint buf = Marshal.AllocHGlobal((int)size);
            try
            {
                if (GetTcpTable(buf, ref size, false) != 0)
                {
                    return;
                }
                int count = Marshal.ReadInt32(buf);
                int rowSize = Marshal.SizeOf<MibTcpRow>();
                nint rowPtr = buf + sizeof(int);
                for (int i = 0; i < count; i++)
                {
                    var row = Marshal.PtrToStructure<MibTcpRow>(rowPtr + i * rowSize);
                    if (v4Targets.Contains(row.RemoteAddr))
                    {
                        row.State = 12; // MIB_TCP_STATE_DELETE_TCB
                        _ = SetTcpEntry(ref row);
                    }
                }
            }
            finally
            {
                Marshal.FreeHGlobal(buf);
            }
        }
        catch
        {
            // Best-effort connection termination; firewall blocks further packets anyway.
        }
    }

    private static void FlushSystemDns()
    {
        try
        {
            _ = DnsFlushResolverCache();
        }
        catch
        {
            // Ignore P/Invoke failure.
        }
        try
        {
            string? sysRoot = Environment.GetEnvironmentVariable("SystemRoot");
            if (string.IsNullOrWhiteSpace(sysRoot))
            {
                sysRoot = @"C:\Windows";
            }
            string ipconfig = Path.Combine(sysRoot, "System32", "ipconfig.exe");
            using var p = Process.Start(new ProcessStartInfo
            {
                FileName = ipconfig,
                Arguments = "/flushdns",
                UseShellExecute = false,
                CreateNoWindow = true,
            });
            p?.WaitForExit(3000);
        }
        catch
        {
            // Ignore ipconfig failure.
        }
    }

    private static void TryDeleteFile(string path)
    {
        try
        {
            if (File.Exists(path))
            {
                File.Delete(path);
            }
        }
        catch
        {
            // Ignore cleanup failure.
        }
    }
}
