using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class KernelLogPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private readonly Button _btnGroup;
    private readonly Border _pillLive;
    private readonly TextBlock _txtLive;
    private bool _bySubsystem;

    public event Action? AddressChanged;

    public KernelLogPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Kernel Log";
        Grid.OnRefresh = () => { Reload(); return Task.CompletedTask; };
        Grid.ApplyIntent(new GridIntent(Sort: new SortSpec("seq", Descending: true)));
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        _btnGroup = new Button
        {
            Content = "By subsystem",
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(8, 3, 8, 3),
            Margin = new Thickness(0, 0, 6, 0),
        };
        _btnGroup.Click += (_, _) =>
        {
            _bySubsystem = !_bySubsystem;
            _btnGroup.Content = _bySubsystem ? "All rows" : "By subsystem";
            Reload();
        };
        Grid.AddToolbarElement(_btnGroup);

        _txtLive = new TextBlock { Text = "live", FontSize = 10.5, FontWeight = FontWeights.SemiBold };
        _pillLive = new Border
        {
            CornerRadius = new CornerRadius(9),
            Padding = new Thickness(7, 1, 7, 1),
            VerticalAlignment = VerticalAlignment.Center,
            Child = _txtLive,
        };
        Grid.AddToolbarElement(_pillLive);

        _app.DmesgUpdated += () =>
        {
            if (IsVisible) Reload();
        };
    }

    public string GetAddress() => GoDeepAddress.PageUrl("logs", Grid.CurrentSort, Grid.FilterText);

    public Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        Reload();
        AddressChanged?.Invoke();
        return Task.CompletedTask;
    }

    public void OnNavigatedFrom() { }

    private void Reload()
    {
        bool live = _app.DmesgLive;
        _txtLive.Text = live ? "live" : "stopped";
        _txtLive.Foreground = (Brush)FindResource(live ? "AccentGreenBrush" : "AccentAmberBrush");
        _pillLive.Background = new SolidColorBrush(Color.FromArgb(40, live ? (byte)0x34 : (byte)0xF2, live ? (byte)0xA8 : (byte)0x99, live ? (byte)0x53 : (byte)0x00));

        if (_bySubsystem)
        {
            var grouped = _app.DmesgRows
                .GroupBy(r => string.IsNullOrEmpty(r[2]) ? "(kernel)" : r[2])
                .Select(g => new[] { g.Key, g.Count().ToString() })
                .OrderByDescending(r => int.Parse(r[1]))
                .ToList();
            Grid.SetSource(["subsystem", "count"], grouped);
        }
        else
        {
            Grid.SetSource(KernelLog.Columns, _app.DmesgRows);
        }
    }
}
