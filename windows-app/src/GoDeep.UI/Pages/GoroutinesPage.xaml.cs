using System.Windows;
using System.Windows.Controls;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class GoroutinesPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private static readonly string[] Cols = ["gid", "pid", "proc", "state", "waiting", "function", "locked"];
    private string? _groupBy;

    public event Action? AddressChanged;

    public GoroutinesPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Goroutines";
        Grid.OnRefresh = LoadAsync;
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        AddQuickButton("All", null);
        AddQuickButton("By process", "proc");
        AddQuickButton("By state", "state");
        AddQuickButton("By function", "function");
    }

    private void AddQuickButton(string label, string? groupCol)
    {
        var btn = new Button
        {
            Content = label,
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(7, 3, 7, 3),
            Margin = new Thickness(0, 0, 4, 0),
        };
        btn.Click += async (_, _) =>
        {
            _groupBy = groupCol;
            await LoadAsync();
        };
        Grid.AddToolbarElement(btn);
    }

    public string GetAddress() => GoDeepAddress.PageUrl("goroutines", Grid.CurrentSort, Grid.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (!string.IsNullOrEmpty(_app.GoroutineFilter))
        {
            Grid.FilterText = _app.GoroutineFilter;
            _app.GoroutineFilter = null;
        }
        else if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        await LoadAsync();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private async Task LoadAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var gs = await c.CallAsync<List<GoroutineInfo>>("proc.goroutines") ?? [];
            sw.Stop();

            if (_groupBy is not null)
            {
                var grouped = gs
                    .GroupBy(g => _groupBy switch
                    {
                        "proc" => g.Proc,
                        "state" => g.State,
                        "function" => g.Function,
                        _ => g.Proc,
                    })
                    .Select(grp => new[] { grp.Key, grp.Count().ToString() })
                    .OrderByDescending(r => int.Parse(r[1]))
                    .ToList();
                Grid.SetSource([_groupBy, "count"], grouped, sw.ElapsedMilliseconds);
                return;
            }

            var rows = gs.Select(g => new[]
            {
                g.Gid.ToString(),
                g.Pid.ToString(),
                g.Proc,
                g.State,
                g.Waiting,
                g.Function,
                g.Locked ? "true" : "false",
            }).ToList();
            Grid.SetSource(Cols, rows, sw.ElapsedMilliseconds);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }
}
