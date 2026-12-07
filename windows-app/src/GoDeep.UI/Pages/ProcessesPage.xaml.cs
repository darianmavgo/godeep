using System.Windows;
using System.Windows.Controls;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class ProcessesPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private static readonly string[] Cols =
    [
        "numeric_pid", "ppid", "name", "state", "uptime", "goroutines", "goroutine_states", "killable", "pid"
    ];

    public event Action? AddressChanged;

    public ProcessesPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Processes";
        Grid.AutoRefreshSeconds = 2;
        Grid.OnRefresh = LoadAsync;
        Grid.OnActivateRow = row =>
        {
            if (row.Length > 0 && int.TryParse(row[0], out int pid) && pid >= 0)
            {
                _app.OpenGoroutinesForPid(pid);
            }
        };
        Grid.OnDeleteRows = rows => _ = KillRowsAsync(rows);
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        var btnKill = new Button
        {
            Content = "Kill Selected",
            Style = (Style)FindResource("DangerButton"),
            Padding = new Thickness(9, 3, 9, 3),
        };
        btnKill.Click += async (_, _) => await KillRowsAsync(Grid.SelectedRows);
        Grid.AddToolbarElement(btnKill);
        Grid.Note = "Double-click opens goroutines · Del kills";
    }

    public string GetAddress() => GoDeepAddress.PageUrl("procs", Grid.CurrentSort, Grid.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        Grid.StartAutoRefresh();
        await LoadAsync();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() => Grid.StopAutoRefresh();

    private async Task LoadAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var procs = await c.CallAsync<List<ProcInfo>>("proc.list") ?? [];
            sw.Stop();
            var rows = procs.Select(p => new[]
            {
                p.NumericPid.ToString(),
                p.Ppid,
                p.Name,
                p.State,
                p.Uptime,
                p.Goroutines.ToString(),
                p.GoroutineStates,
                p.Killable ? "true" : "false",
                p.Pid,
            }).ToList();
            Grid.SetSource(Cols, rows, sw.ElapsedMilliseconds);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private async Task KillRowsAsync(IReadOnlyList<string[]> rows)
    {
        var c = _app.Client;
        if (c is null) return;

        var killable = rows.Where(r =>
            r.Length >= 8 && r[7] == "true" && int.TryParse(r[0], out int pid) && pid > 1).ToList();

        if (killable.Count == 0)
        {
            Grid.SetError("Select a killable user process (kernel and hostipc processes are protected).");
            return;
        }

        string summary = string.Join("\n", killable.Select(r => $"{r[2]} (pid {r[0]})"));
        var res = MessageBox.Show(
            $"Kill {killable.Count} process{(killable.Count == 1 ? "" : "es")}?\n\n{summary}",
            "Confirm Process Kill",
            MessageBoxButton.YesNo,
            MessageBoxImage.Warning);

        if (res != MessageBoxResult.Yes) return;

        foreach (var r in killable)
        {
            if (int.TryParse(r[0], out int pid))
            {
                try
                {
                    await c.CallVoidAsync("proc.kill", new KillParams { Pid = pid });
                }
                catch (Exception ex)
                {
                    Grid.SetError($"Kill PID {pid} failed: {ex.Message}");
                }
            }
        }
        await LoadAsync();
    }
}
