using System.Diagnostics;
using System.IO;
using GoDeep.UI.Ipc;

namespace GoDeep.UI.Bootstrap;

public static class DaemonLauncher
{
    public static async Task<(GoDeepPipeClient Client, bool StartedFreshDaemon)> EnsureDaemonAndConnectAsync(
        Action<string>? onProgress = null,
        CancellationToken ct = default)
    {
        // A godeep on another machine (GODEEP_CONTROL): connect, never start one.
        if (GoDeepPipeClient.RemoteEndpoint() is Uri remote)
        {
            onProgress?.Invoke($"Connecting to {remote.Host}:{remote.Port} (ssh tunnel)...");
            try
            {
                return (await GoDeepPipeClient.ConnectAsync(timeoutMs: 3000, ct).ConfigureAwait(false), false);
            }
            catch (Exception ex)
            {
                throw new InvalidOperationException(
                    $"Nothing answers on {remote.Host}:{remote.Port}. Start the tunnel first: ssh -i bin\\ssh\\id_ed25519 -N -L {remote.Host}:{remote.Port}:localhost:5643 root@MAC-IP ({ex.Message})", ex);
            }
        }

        // Fast path: godeep.exe is already running in the Windows System Tray.
        try
        {
            var existing = await GoDeepPipeClient.ConnectAsync(timeoutMs: 180, ct).ConfigureAwait(false);
            return (existing, false);
        }
        catch
        {
            // Not running yet; launch godeep.exe --tray in the background.
        }

        string daemonExe = LocateDaemonExecutable();
        onProgress?.Invoke($"Starting background daemon ({Path.GetFileName(daemonExe)} --tray)...");

        var psi = new ProcessStartInfo
        {
            FileName = daemonExe,
            Arguments = "--tray",
            WorkingDirectory = Path.GetDirectoryName(daemonExe) ?? AppContext.BaseDirectory,
            UseShellExecute = false,
            CreateNoWindow = true,
        };

        using var proc = Process.Start(psi)
            ?? throw new InvalidOperationException($"Failed to start {daemonExe} --tray.");

        // Poll Named Pipe until kernel.Boot + hostipc starts listening.
        var deadline = DateTime.UtcNow.AddSeconds(10);
        Exception? lastError = null;
        while (DateTime.UtcNow < deadline)
        {
            ct.ThrowIfCancellationRequested();
            try
            {
                var client = await GoDeepPipeClient.ConnectAsync(timeoutMs: 200, ct).ConfigureAwait(false);
                return (client, true);
            }
            catch (Exception ex)
            {
                lastError = ex;
                await Task.Delay(80, ct).ConfigureAwait(false);
            }
        }

        throw new TimeoutException(
            $"Timed out waiting for godeep.exe --tray to open Named Pipe \\\\.\\pipe\\{GoDeepPipeClient.GetPipeName()}: {lastError?.Message}");
    }

    public static string LocateDaemonExecutable()
    {
        string? envBin = Environment.GetEnvironmentVariable("GODEEP_BIN");
        if (!string.IsNullOrWhiteSpace(envBin) && File.Exists(envBin))
        {
            return envBin;
        }

        // IMPORTANT: In PublishSingleFile builds with native extraction, AppContext.BaseDirectory
        // points to %TEMP%\.net\... whereas Environment.ProcessPath points to the real GoDeepUI.exe!
        var searchRoots = new List<string>();
        if (!string.IsNullOrWhiteSpace(Environment.ProcessPath))
        {
            string? exeDir = Path.GetDirectoryName(Environment.ProcessPath);
            if (!string.IsNullOrWhiteSpace(exeDir))
            {
                searchRoots.Add(exeDir);
            }
        }
        if (!string.IsNullOrWhiteSpace(AppContext.BaseDirectory))
        {
            searchRoots.Add(AppContext.BaseDirectory);
        }

        foreach (string root in searchRoots.Distinct(StringComparer.OrdinalIgnoreCase))
        {
            // 1. Installed / published side-by-side in the same folder.
            string sideBySide = Path.Combine(root, "godeep.exe");
            if (File.Exists(sideBySide))
            {
                return sideBySide;
            }

            // 2. Developer run: walk up to repo root -> bin/windows-<arch>/godeep.exe.
            DirectoryInfo? dir = new DirectoryInfo(root);
            while (dir is not null)
            {
                foreach (string arch in new[] { "windows-amd64", "windows-arm64" })
                {
                    string candidate = Path.Combine(dir.FullName, "bin", arch, "godeep.exe");
                    if (File.Exists(candidate))
                    {
                        return candidate;
                    }
                }
                dir = dir.Parent;
            }
        }

        throw new FileNotFoundException(
            "Could not find godeep.exe next to GoDeepUI.exe or in bin/windows-*/godeep.exe. Run `go run ./cmd/godeep godev winapp` first.");
    }
}
