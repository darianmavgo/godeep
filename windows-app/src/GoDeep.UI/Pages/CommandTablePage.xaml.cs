using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class CommandTablePage : UserControl, IGoDeepPage
{
    private static readonly string[] TryCommands =
    [
        "ps", "top -n 1", "lsdev", "df", "lsblk", "ports",
        "irqstat", "jobs", "mem", "uptime", "ls -l host:",
        "settings", "ifconfig", "selftest"
    ];

    private readonly AppModel _app;
    private readonly List<string> _history = [];
    private readonly Border _pillShape;
    private readonly TextBlock _txtShape;
    private readonly Border _pillExit;
    private readonly TextBlock _txtExit;
    private IpcStreamHandle? _activeStream;
    private bool _hasLoaded;
    private bool _running;
    private string _raw = "";

    public event Action? AddressChanged;

    public CommandTablePage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "ps";
        Grid.OnRefresh = () => RunAsync(TxtCommand.Text);
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        _txtShape = new TextBlock { FontSize = 10.5, FontWeight = FontWeights.SemiBold, Foreground = (Brush)FindResource("TextMutedBrush") };
        _pillShape = new Border { Background = new SolidColorBrush(Color.FromRgb(45, 47, 52)), CornerRadius = new CornerRadius(9), Padding = new Thickness(7, 1, 7, 1), Margin = new Thickness(0, 0, 6, 0), Visibility = Visibility.Collapsed, Child = _txtShape };
        Grid.AddToolbarElement(_pillShape);

        _txtExit = new TextBlock { FontSize = 10.5, FontWeight = FontWeights.SemiBold };
        _pillExit = new Border { CornerRadius = new CornerRadius(9), Padding = new Thickness(7, 1, 7, 1), Visibility = Visibility.Collapsed, Child = _txtExit };
        Grid.AddToolbarElement(_pillExit);
    }

    public string GetAddress() => GoDeepAddress.PageUrl("run", Grid.CurrentSort, Grid.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (!string.IsNullOrWhiteSpace(_app.PendingCommand))
        {
            TxtCommand.Text = _app.PendingCommand;
            _app.PendingCommand = null;
            await RunAsync(TxtCommand.Text);
        }
        else if (!_hasLoaded)
        {
            await RunAsync(TxtCommand.Text);
        }

        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private async Task RunAsync(string cmdText)
    {
        var c = _app.Client;
        string cmd = cmdText.Trim();
        if (c is null || string.IsNullOrEmpty(cmd) || _running) return;

        _running = true;
        _hasLoaded = true;
        BtnRun.IsEnabled = false;
        BtnCancel.Visibility = Visibility.Visible;
        Grid.Title = cmd;

        _history.Remove(cmd);
        _history.Insert(0, cmd);
        if (_history.Count > 40) _history.RemoveRange(40, _history.Count - 40);

        var sw = System.Diagnostics.Stopwatch.StartNew();
        var buf = new StringBuilder();
        try
        {
            var stream = await c.OpenStreamAsync("exec.run", new ExecParams { Cmd = cmd });
            _activeStream = stream;

            await foreach (byte[] chunk in stream.ReadDataAsync())
            {
                buf.Append(Encoding.UTF8.GetString(chunk));
            }

            ResponseHeader rh = await stream.ResponseTask;
            sw.Stop();

            _raw = TextTable.StripAnsi(buf.ToString());
            TxtRawOutput.Text = _raw;

            var parsed = TextTable.Parse(_raw);
            _txtShape.Text = $"parsed: {TextTable.ShapeLabel(parsed.Shape)}";
            _pillShape.Visibility = Visibility.Visible;

            ExecResult? res = rh.Result is not null ? rh.Result.Value.Deserialize<ExecResult>() : null;
            if (res is not null)
            {
                bool ok = res.ExitCode == 0;
                _txtExit.Text = $"exit {res.ExitCode} · {res.DurationMs} ms" + (string.IsNullOrEmpty(res.ErrorText) ? "" : $" · {res.ErrorText}");
                _txtExit.Foreground = (Brush)FindResource(ok ? "AccentGreenBrush" : "AccentRedBrush");
                _pillExit.Background = new SolidColorBrush(Color.FromArgb(40, ok ? (byte)0x34 : (byte)0xF2, ok ? (byte)0xA8 : (byte)0x8B, ok ? (byte)0x53 : (byte)0x82));
                _pillExit.Visibility = Visibility.Visible;
            }

            Grid.SetSource(parsed.Columns, parsed.Rows, sw.ElapsedMilliseconds);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
        finally
        {
            _activeStream = null;
            _running = false;
            BtnRun.IsEnabled = true;
            BtnCancel.Visibility = Visibility.Collapsed;
        }
    }

    private async void TxtCommand_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await RunAsync(TxtCommand.Text);
        }
    }

    private async void BtnRun_Click(object sender, RoutedEventArgs e) => await RunAsync(TxtCommand.Text);

    private async void BtnCancel_Click(object sender, RoutedEventArgs e)
    {
        if (_activeStream is not null)
        {
            await _activeStream.CancelAsync();
        }
    }

    private void BtnTry_Click(object sender, RoutedEventArgs e)
    {
        var menu = new ContextMenu();
        foreach (string cmd in TryCommands)
        {
            var item = new MenuItem { Header = cmd };
            item.Click += async (_, _) =>
            {
                TxtCommand.Text = cmd;
                await RunAsync(cmd);
            };
            menu.Items.Add(item);
        }
        menu.PlacementTarget = BtnTry;
        menu.IsOpen = true;
    }

    private void BtnHistory_Click(object sender, RoutedEventArgs e)
    {
        if (_history.Count == 0) return;
        var menu = new ContextMenu();
        foreach (string cmd in _history)
        {
            var item = new MenuItem { Header = cmd };
            item.Click += async (_, _) =>
            {
                TxtCommand.Text = cmd;
                await RunAsync(cmd);
            };
            menu.Items.Add(item);
        }
        menu.PlacementTarget = BtnHistory;
        menu.IsOpen = true;
    }

    private void ChkRawOutput_Changed(object sender, RoutedEventArgs e)
    {
        bool raw = ChkRawOutput.IsChecked == true;
        TxtRawOutput.Visibility = raw ? Visibility.Visible : Visibility.Collapsed;
        Grid.Visibility = raw ? Visibility.Collapsed : Visibility.Visible;
    }
}
