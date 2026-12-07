using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Shapes;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class OverviewPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private static readonly string[] VitalCols = ["field", "value"];
    private static readonly string[] TopCols = ["numeric_pid", "name", "state", "goroutines", "uptime", "goroutine_states"];

    public event Action? AddressChanged;

    public OverviewPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        GridVitals.Title = "Vitals";
        GridVitals.AutoRefreshSeconds = 1;
        GridVitals.OnRefresh = LoadVitalsAsync;

        GridTopProcs.Title = "Busiest processes";
        GridTopProcs.AutoRefreshSeconds = 2;
        GridTopProcs.OnRefresh = LoadTopProcsAsync;
        GridTopProcs.ApplyIntent(new GridIntent(Sort: new SortSpec("goroutines", Descending: true)));
        GridTopProcs.OnActivateRow = row =>
        {
            if (row.Length > 0 && int.TryParse(row[0], out int pid) && pid >= 0)
            {
                _app.OpenGoroutinesForPid(pid);
            }
        };

        _app.TelemetryUpdated += OnTelemetryUpdated;
    }

    public string GetAddress() => GoDeepAddress.KernelDataset;

    public async Task OnNavigatedToAsync()
    {
        UpdateTiles();
        GridVitals.StartAutoRefresh();
        GridTopProcs.StartAutoRefresh();
        await Task.WhenAll(LoadVitalsAsync(), LoadTopProcsAsync());
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom()
    {
        GridVitals.StopAutoRefresh();
        GridTopProcs.StopAutoRefresh();
    }

    private void OnTelemetryUpdated()
    {
        if (!IsVisible) return;
        UpdateTiles();
    }

    private void UpdateTiles()
    {
        var t = _app.Telemetry;
        if (t is not null)
        {
            ValUptime.Text = CellFormat.Duration(t.UptimeMs);
            ValProcs.Text = t.ProcCount.ToString();
            ValGoroutines.Text = t.Goroutines.ToString();
            ValHeap.Text = CellFormat.ByteSize((long)t.HeapBytes);
            ValGc.Text = t.GcCycles.ToString();
            ValCores.Text = t.Gomaxprocs.ToString();
        }

        var hist = _app.TelemetryHistory.TakeLast(60).ToList();
        DrawSpark(SparkUptime, hist.Select(h => (double)h.Snap.UptimeMs));
        DrawSpark(SparkProcs, hist.Select(h => (double)h.Snap.ProcCount));
        DrawSpark(SparkGoroutines, hist.Select(h => (double)h.Snap.Goroutines));
        DrawSpark(SparkHeap, hist.Select(h => (double)h.Snap.HeapBytes));
        DrawSpark(SparkGc, hist.Select(h => (double)h.Snap.GcCycles));
        DrawSpark(SparkCores, hist.Select(h => (double)h.Snap.Gomaxprocs));
    }

    private static void DrawSpark(Polyline line, IEnumerable<double> values)
    {
        var pts = values.ToList();
        if (pts.Count < 2)
        {
            line.Points = [];
            return;
        }
        double lo = pts.Min();
        double hi = pts.Max();
        const double w = 120.0;
        const double h = 18.0;

        var col = new PointCollection(pts.Count);
        for (int i = 0; i < pts.Count; i++)
        {
            double x = w * i / (pts.Count - 1);
            double y = h * (hi > lo ? 1.0 - (pts[i] - lo) / (hi - lo) : 0.5);
            col.Add(new Point(x, y));
        }
        line.Points = col;
    }

    private async Task LoadVitalsAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var p = await c.CallAsync<PingResult>("daemon.ping");
            sw.Stop();

            string booted = DateTimeOffset.FromUnixTimeMilliseconds(p.BootUnixMs).LocalDateTime.ToString("yyyy-MM-dd HH:mm:ss");
            var rows = new List<string[]>
            {
                new[] { "version", p.Version },
                new[] { "host", $"{p.Goos}/{p.Goarch}" },
                new[] { "go", p.GoVersion },
                new[] { "GOMAXPROCS", p.Gomaxprocs.ToString() },
                new[] { "daemon pid", p.HostPid.ToString() },
                new[] { "booted", booted },
                new[] { "uptime", CellFormat.Duration(p.UptimeMs) },
                new[] { "UI connected", p.UiConnected ? "yes" : "no" },
                new[] { "control pipe", $@"\\.\pipe\{GoDeepPipeClient.GetPipeName()}" },
            };

            if (_app.Telemetry is { } t)
            {
                rows.Add(["goroutines", t.Goroutines.ToString()]);
                rows.Add(["processes", t.ProcCount.ToString()]);
                rows.Add(["heap", CellFormat.ByteSize((long)t.HeapBytes)]);
                rows.Add(["total memory", CellFormat.ByteSize((long)t.TotalBytes)]);
                rows.Add(["GC cycles", t.GcCycles.ToString()]);
                rows.Add(["user CPU", string.Create(CultureInfo.InvariantCulture, $"{t.UserCpuSeconds:F2} s")]);
                rows.Add(["focus", t.FocusActive ? "active" : "off"]);
            }
            if (_app.Catalog is { } cat)
            {
                rows.Add(["board", cat.Board]);
            }

            GridVitals.SetSource(VitalCols, rows, sw.ElapsedMilliseconds);
        }
        catch (Exception ex)
        {
            GridVitals.SetError(ex.Message);
        }
    }

    private async Task LoadTopProcsAsync()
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
                p.Name,
                p.State,
                p.Goroutines.ToString(),
                p.Uptime,
                p.GoroutineStates,
            }).ToList();
            GridTopProcs.SetSource(TopCols, rows, sw.ElapsedMilliseconds);
        }
        catch (Exception ex)
        {
            GridTopProcs.SetError(ex.Message);
        }
    }
}
