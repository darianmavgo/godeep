using System.Windows;
using GoDeep.UI.Ipc;

namespace GoDeep.UI;

public partial class App : Application
{
    private Mutex? _singleInstanceMutex;

    protected override async void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);

        string? requestedPage = ParseFlag(e.Args, "--page", "-page")?.ToLowerInvariant();
        string? requestedGo = ParseFlag(e.Args, "--go", "-go");

        bool hasCustomControl = !string.IsNullOrWhiteSpace(Environment.GetEnvironmentVariable("GODEEP_CONTROL"));
        if (!hasCustomControl)
        {
            _singleInstanceMutex = new Mutex(initiallyOwned: true, @"Local\GoDeepNativeUIWindow", out bool createdNew);
            if (!createdNew)
            {
                // Another GoDeepUI.exe window is already open: notify it via godeep.exe IPC to come to front.
                try
                {
                    await using var client = await GoDeepPipeClient.ConnectAsync(timeoutMs: 400);
                    await client.CallVoidAsync("ui.activate", new UiEvent
                    {
                        Event = string.IsNullOrWhiteSpace(requestedPage) ? "activate" : "open_page",
                        Page = requestedPage,
                    });
                }
                catch
                {
                    // Ignore if daemon was unreachable; exiting duplicate instance.
                }
                Shutdown(0);
                return;
            }
        }

        var win = new MainWindow(requestedPage, requestedGo);
        MainWindow = win;
        win.Show();
    }

    protected override void OnExit(ExitEventArgs e)
    {
        try
        {
            _singleInstanceMutex?.ReleaseMutex();
            _singleInstanceMutex?.Dispose();
        }
        catch
        {
            // Ignore mutex release on exit.
        }
        base.OnExit(e);
    }

    private static string? ParseFlag(string[] args, string longFlag, string shortFlag)
    {
        for (int i = 0; i < args.Length; i++)
        {
            if ((args[i] == longFlag || args[i] == shortFlag) && i + 1 < args.Length)
            {
                return args[i + 1].Trim();
            }
        }
        return null;
    }
}
