using System.Globalization;
using System.Windows.Controls;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class TelemetryPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private static readonly string[] Cols =
    [
        "time", "uptime_ms", "procs", "goroutines", "goroutines_delta",
        "heap_bytes", "heap_delta", "total_bytes", "gc_cycles", "gc_delta", "cpu_s", "focus"
    ];

    public event Action? AddressChanged;

    public TelemetryPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Telemetry (1 s samples)";
        Grid.AutoRefreshSeconds = 1;
        Grid.OnRefresh = () => { Reload(); return Task.CompletedTask; };
        Grid.ApplyIntent(new GridIntent(Sort: new SortSpec("time", Descending: true)));
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        _app.TelemetryUpdated += () =>
        {
            if (IsVisible) Reload();
        };
    }

    public string GetAddress() => GoDeepAddress.PageUrl("telemetry", Grid.CurrentSort, Grid.FilterText);

    public Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        Reload();
        Grid.StartAutoRefresh();
        AddressChanged?.Invoke();
        return Task.CompletedTask;
    }

    public void OnNavigatedFrom() => Grid.StopAutoRefresh();

    private void Reload()
    {
        TelemetrySnapshot? prev = null;
        var rows = new List<string[]>(_app.TelemetryHistory.Count);
        foreach (var (d, s) in _app.TelemetryHistory)
        {
            long dHeap = prev is not null ? (long)s.HeapBytes - (long)prev.HeapBytes : 0;
            long dG = prev is not null ? (long)s.Goroutines - (long)prev.Goroutines : 0;
            long dGc = prev is not null ? (long)s.GcCycles - (long)prev.GcCycles : 0;
            double cpu = prev is not null ? s.UserCpuSeconds - prev.UserCpuSeconds : 0;

            rows.Add([
                d.ToString("HH:mm:ss"),
                s.UptimeMs.ToString(),
                s.ProcCount.ToString(),
                s.Goroutines.ToString(),
                dG.ToString(),
                s.HeapBytes.ToString(),
                dHeap.ToString(),
                s.TotalBytes.ToString(),
                s.GcCycles.ToString(),
                dGc.ToString(),
                string.Create(CultureInfo.InvariantCulture, $"{cpu:F3}"),
                s.FocusActive ? "true" : "false",
            ]);
            prev = s;
        }
        Grid.SetSource(Cols, rows);
    }
}
