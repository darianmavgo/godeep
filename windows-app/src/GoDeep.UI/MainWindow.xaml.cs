using System.Collections.ObjectModel;
using System.Data;
using System.Globalization;
using System.IO;
using System.Net;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Threading;
using GoDeep.UI.Bootstrap;
using GoDeep.UI.Focus;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI;

public partial class MainWindow : Window
{
    [DllImport("dwmapi.dll", PreserveSig = true)]
    private static extern int DwmSetWindowAttribute(nint hwnd, int attr, ref int attrValue, int attrSize);

    private readonly string? _initialPage;
    private GoDeepPipeClient? _client;
    private IpcStreamHandle? _telemetryStream;
    private IpcStreamHandle? _dmesgStream;
    private IpcStreamHandle? _uiListenStream;
    private IpcStreamHandle? _activeRunnerStream;

    private CatalogResult? _catalog;
    private string _selectedCategory = "All";
    private string _currentVfsPath = "GODEEPDATA:";
    private readonly StringBuilder _rawDmesg = new(16384);
    private readonly ObservableCollection<ShellSession> _shells = [];
    private int _nextShellNumber = 1;
    private readonly DispatcherTimer _procTimer;
    private bool _systemInSync = true;
    private bool? _lastFocusActive;
    private FocusStatusResult? _lastFocusStatus;
    private DateTimeOffset? _lastFocusEndUtc;
    private bool _applyingSystemHosts;

    public MainWindow(string? initialPage = null)
    {
        _initialPage = initialPage;
        InitializeComponent();

        LstShellTabs.ItemsSource = _shells;

        _procTimer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(2) };
        _procTimer.Tick += async (_, _) =>
        {
            if (PageProcs.Visibility == Visibility.Visible && ChkAutoRefreshProcs.IsChecked == true)
            {
                await RefreshProcsAsync();
            }
        };

        SourceInitialized += OnSourceInitialized;
        Loaded += OnWindowLoaded;
        Closed += OnWindowClosed;
    }

    private void OnSourceInitialized(object? sender, EventArgs e)
    {
        nint hwnd = new WindowInteropHelper(this).Handle;
        if (hwnd != 0)
        {
            int dark = 1;
            _ = DwmSetWindowAttribute(hwnd, 20 /* DWMWA_USE_IMMERSIVE_DARK_MODE */, ref dark, sizeof(int));
        }
    }

    private async void OnWindowLoaded(object sender, RoutedEventArgs e)
    {
        await ConnectAndHydrateAsync();
        if (!string.IsNullOrWhiteSpace(_initialPage))
        {
            SwitchToPage(_initialPage);
        }
        _procTimer.Start();
    }

    private async void OnWindowClosed(object? sender, EventArgs e)
    {
        _procTimer.Stop();
        foreach (var sh in _shells.ToArray())
        {
            await sh.DisposeAsync();
        }
        _shells.Clear();
        await TeardownStreamsAsync();
        if (_client is not null)
        {
            await _client.DisposeAsync();
            _client = null;
        }
    }

    private async Task TeardownStreamsAsync()
    {
        if (_activeRunnerStream is not null) { await _activeRunnerStream.DisposeAsync(); _activeRunnerStream = null; }
        if (_telemetryStream is not null) { await _telemetryStream.DisposeAsync(); _telemetryStream = null; }
        if (_dmesgStream is not null) { await _dmesgStream.DisposeAsync(); _dmesgStream = null; }
        if (_uiListenStream is not null) { await _uiListenStream.DisposeAsync(); _uiListenStream = null; }
    }

    // ==================== CONNECTION & BOOTSTRAP ====================

    private async Task ConnectAndHydrateAsync()
    {
        try
        {
            await TeardownStreamsAsync();
            if (_client is not null)
            {
                await _client.DisposeAsync();
                _client = null;
            }

            SetStatus("Connecting to GoDeep background daemon over Named Pipe...");
            var (client, startedFresh) = await DaemonLauncher.EnsureDaemonAndConnectAsync(msg =>
                Dispatcher.Invoke(() => SetStatus(msg)));

            _client = client;
            _client.Disconnected += () => Dispatcher.BeginInvoke(() =>
            {
                PillDaemon.Text = "○ Disconnected";
                PillDaemon.Foreground = (Brush)FindResource("AccentRedBrush");
                SetStatus("Disconnected from godeep.exe. Click 'Reconnect Pipe' to launch or reattach.");
            });

            var ping = await _client.CallAsync<PingResult>("daemon.ping");
            PillDaemon.Text = $"● PID {ping.HostPid} (Tray)";
            PillDaemon.Foreground = (Brush)FindResource("AccentGreenBrush");
            TxtBoardSubtitle.Text = $"v{ping.Version} · {ping.Goos}/{ping.Goarch} · {ping.Gomaxprocs} cores";

            StartUiActivationStream();
            StartTelemetryStream();
            StartDmesgStream();

            await LoadCatalogAsync();
            await RefreshFocusSyncStateAsync();

            SetStatus(startedFresh
                ? $"Started godeep.exe --tray (PID {ping.HostPid}) in background & connected via \\\\.\\pipe\\{GoDeepPipeClient.GetPipeName()}"
                : $"Connected to running godeep.exe tray daemon (PID {ping.HostPid}) via \\\\.\\pipe\\{GoDeepPipeClient.GetPipeName()}");
        }
        catch (Exception ex)
        {
            PillDaemon.Text = "○ Error";
            PillDaemon.Foreground = (Brush)FindResource("AccentRedBrush");
            SetStatus($"Connection error: {ex.Message}");
        }
    }

    private void StartUiActivationStream()
    {
        if (_client is null) return;
        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await _client.OpenStreamAsync("ui.listen");
                _uiListenStream = stream;
                _ = await stream.ResponseTask;
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    foreach (string line in Encoding.UTF8.GetString(chunk).Split('\n', StringSplitOptions.RemoveEmptyEntries))
                    {
                        var ev = JsonSerializer.Deserialize<UiEvent>(line);
                        if (ev is null) continue;
                        await Dispatcher.InvokeAsync(() =>
                        {
                            if (WindowState == WindowState.Minimized)
                            {
                                WindowState = WindowState.Normal;
                            }
                            Show();
                            Activate();
                            Topmost = true;
                            Topmost = false;
                            Focus();
                            if (!string.IsNullOrWhiteSpace(ev.Page))
                            {
                                SwitchToPage(ev.Page!);
                            }
                        });
                    }
                }
            }
            catch
            {
                // Closed on teardown.
            }
        });
    }

    private void StartTelemetryStream()
    {
        if (_client is null) return;
        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await _client.OpenStreamAsync("telemetry.subscribe", new { interval_ms = 1000 });
                _telemetryStream = stream;
                _ = await stream.ResponseTask;
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    foreach (string line in Encoding.UTF8.GetString(chunk).Split('\n', StringSplitOptions.RemoveEmptyEntries))
                    {
                        var snap = JsonSerializer.Deserialize<TelemetrySnapshot>(line);
                        if (snap is null) continue;
                        await Dispatcher.InvokeAsync(() =>
                        {
                            PillProcs.Text = $"Procs: {snap.ProcCount}";
                            PillGoroutines.Text = $"Goroutines: {snap.Goroutines}";
                            PillHeap.Text = $"Heap: {snap.HeapBytes / (1024.0 * 1024.0):F1} MB";
                            UpdateFocusPill(snap.FocusActive);

                            bool activeChanged = _lastFocusActive != snap.FocusActive;
                            if (activeChanged)
                            {
                                _lastFocusActive = snap.FocusActive;
                                _ = RefreshFocusOnStateChangeAsync();
                            }
                            else if (PageFocus.Visibility == Visibility.Visible && _lastFocusStatus?.Active == true && _lastFocusEndUtc is not null)
                            {
                                var rem = _lastFocusEndUtc.Value - DateTimeOffset.UtcNow;
                                if (rem <= TimeSpan.Zero)
                                {
                                    _lastFocusEndUtc = null;
                                    _ = RefreshFocusAndSettingsAsync();
                                }
                                else
                                {
                                    TxtFocusBanner.Text = $"ACTIVE until {_lastFocusStatus.EndsAt} ({(int)rem.TotalHours:D2}:{rem.Minutes:D2}:{rem.Seconds:D2} left — locked)";
                                }
                            }
                        });
                    }
                }
            }
            catch
            {
                // Closed on teardown.
            }
        });
    }

    private void StartDmesgStream()
    {
        if (_client is null) return;
        _rawDmesg.Clear();
        _ = Task.Run(async () =>
        {
            try
            {
                var stream = await _client.OpenStreamAsync("dmesg.subscribe");
                _dmesgStream = stream;
                _ = await stream.ResponseTask;
                await foreach (byte[] chunk in stream.ReadDataAsync())
                {
                    string text = Encoding.UTF8.GetString(chunk);
                    await Dispatcher.InvokeAsync(() =>
                    {
                        _rawDmesg.Append(text);
                        ApplyDmesgFilter();
                    });
                }
            }
            catch
            {
                // Closed on teardown.
            }
        });
    }

    // ==================== NAVIGATION ====================

    private void Nav_Checked(object sender, RoutedEventArgs e)
    {
        if (!IsLoaded || sender is not RadioButton rb || rb.Tag is not string page) return;
        ShowPagePanel(page);
    }

    public void SwitchToPage(string page)
    {
        switch (page.ToLowerInvariant())
        {
            case "shell": NavShell.IsChecked = true; break;
            case "procs": NavProcs.IsChecked = true; break;
            case "files": NavFiles.IsChecked = true; break;
            case "sql": NavSql.IsChecked = true; break;
            case "focus": NavFocus.IsChecked = true; break;
            case "logs": NavLogs.IsChecked = true; break;
            default: NavHub.IsChecked = true; break;
        }
        ShowPagePanel(page.ToLowerInvariant());
    }

    private async void ShowPagePanel(string page)
    {
        PageHub.Visibility = page == "hub" ? Visibility.Visible : Visibility.Collapsed;
        PageShell.Visibility = page == "shell" ? Visibility.Visible : Visibility.Collapsed;
        PageProcs.Visibility = page == "procs" ? Visibility.Visible : Visibility.Collapsed;
        PageFiles.Visibility = page == "files" ? Visibility.Visible : Visibility.Collapsed;
        PageSql.Visibility = page == "sql" ? Visibility.Visible : Visibility.Collapsed;
        PageFocus.Visibility = page == "focus" ? Visibility.Visible : Visibility.Collapsed;
        PageLogs.Visibility = page == "logs" ? Visibility.Visible : Visibility.Collapsed;

        switch (page)
        {
            case "shell":
                if (_shells.Count == 0)
                {
                    await OpenNewShellTabAsync();
                }
                TxtShellInput.Focus();
                break;
            case "procs":
                await RefreshProcsAsync();
                break;
            case "files":
                await LoadVfsDirAsync(_currentVfsPath);
                break;
            case "sql":
                if (LstSqlTables.Items.Count == 0)
                {
                    await LoadSqlSchemaAsync();
                }
                break;
            case "focus":
                await RefreshFocusAndSettingsAsync();
                TxtFocusHost.Focus(); // from the tray's "Block or Allow a Site…": type and press Enter
                break;
            case "logs":
                if (_catalog is not null)
                {
                    GridDevices.ItemsSource = _catalog.Devices;
                    GridPorts.ItemsSource = _catalog.Ports;
                }
                break;
        }
    }

    private void Window_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.K && Keyboard.Modifiers == ModifierKeys.Control)
        {
            TxtQuickCmd.Focus();
            TxtQuickCmd.SelectAll();
            e.Handled = true;
        }
    }

    // ==================== CAPABILITY HUB & RUNNER ====================

    private async Task LoadCatalogAsync()
    {
        if (_client is null) return;
        _catalog = await _client.CallAsync<CatalogResult>("catalog.get");
        BuildCategoryButtons();
        ApplyCatalogFilter();
        BuildVolumeButtons();
        GridDevices.ItemsSource = _catalog.Devices;
        GridPorts.ItemsSource = _catalog.Ports;
    }

    private void BuildCategoryButtons()
    {
        CategoryWrapPanel.Children.Clear();
        if (_catalog is null) return;

        var categories = new List<string> { "All" };
        categories.AddRange(_catalog.Commands.Select(c => c.Category).Distinct().OrderBy(c => c));

        foreach (string cat in categories)
        {
            var btn = new Button
            {
                Content = cat,
                Style = (Style)FindResource(cat == _selectedCategory ? "PrimaryButton" : "SubtleButton"),
                Padding = new Thickness(10, 4, 10, 4),
                Margin = new Thickness(0, 0, 6, 4),
                FontSize = 12,
                Tag = cat,
            };
            btn.Click += (_, _) =>
            {
                _selectedCategory = cat;
                BuildCategoryButtons();
                ApplyCatalogFilter();
            };
            CategoryWrapPanel.Children.Add(btn);
        }
    }

    private void ApplyCatalogFilter()
    {
        if (_catalog is null) return;
        string q = TxtCatalogSearch.Text.Trim();
        IEnumerable<CommandItem> items = _catalog.Commands;

        if (_selectedCategory != "All")
        {
            items = items.Where(c => c.Category == _selectedCategory);
        }
        if (!string.IsNullOrEmpty(q))
        {
            items = items.Where(c =>
                c.Name.Contains(q, StringComparison.OrdinalIgnoreCase) ||
                c.Usage.Contains(q, StringComparison.OrdinalIgnoreCase) ||
                c.Category.Contains(q, StringComparison.OrdinalIgnoreCase));
        }

        var list = items.ToList();
        LstCatalog.ItemsSource = list;
        TxtCatalogCount.Text = $"{list.Count} capabilities";
        if (LstCatalog.SelectedItem is null && list.Count > 0)
        {
            LstCatalog.SelectedIndex = 0;
        }
    }

    private void TxtCatalogSearch_TextChanged(object sender, TextChangedEventArgs e) => ApplyCatalogFilter();

    private void LstCatalog_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (LstCatalog.SelectedItem is not CommandItem item) return;
        TxtSelectedCmdTitle.Text = $"{item.Name}  ({item.Category})";
        TxtSelectedCmdUsage.Text = item.Usage;
        TxtRunnerCommand.Text = item.Name;
    }

    private async void TxtQuickCmd_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await RunQuickCommandAsync();
        }
    }

    private async void BtnQuickRun_Click(object sender, RoutedEventArgs e) => await RunQuickCommandAsync();

    private async Task RunQuickCommandAsync()
    {
        string cmd = TxtQuickCmd.Text.Trim();
        if (string.IsNullOrEmpty(cmd)) return;
        SwitchToPage("hub");
        TxtRunnerCommand.Text = cmd;
        await ExecuteRunnerCommandAsync(cmd);
    }

    private async void TxtRunnerCommand_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await ExecuteRunnerCommandAsync(TxtRunnerCommand.Text);
        }
    }

    private async void BtnRunCommand_Click(object sender, RoutedEventArgs e) =>
        await ExecuteRunnerCommandAsync(TxtRunnerCommand.Text);

    private async void BtnCancelCommand_Click(object sender, RoutedEventArgs e)
    {
        if (_activeRunnerStream is not null)
        {
            await _activeRunnerStream.CancelAsync();
            _activeRunnerStream = null;
        }
    }

    private async Task ExecuteRunnerCommandAsync(string cmd)
    {
        if (_client is null || string.IsNullOrWhiteSpace(cmd)) return;
        if (_activeRunnerStream is not null)
        {
            await _activeRunnerStream.CancelAsync();
            _activeRunnerStream = null;
        }

        TxtSelectedCmdTitle.Text = $"Running: {cmd}";
        TxtRunnerOutput.Clear();
        GridRunnerTable.ItemsSource = null;
        ShowRunnerTextMode();
        TxtRunnerDuration.Text = "Running...";
        BtnRunCommand.IsEnabled = false;
        BtnCancelCommand.IsEnabled = true;

        var fullOut = new StringBuilder();
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var stream = await _client.OpenStreamAsync("exec.run", new ExecParams { Cmd = cmd });
            _activeRunnerStream = stream;

            await foreach (byte[] chunk in stream.ReadDataAsync())
            {
                string piece = Encoding.UTF8.GetString(chunk);
                fullOut.Append(piece);
                TxtRunnerOutput.AppendText(piece);
                TxtRunnerOutput.ScrollToEnd();
            }

            ResponseHeader rh = await stream.ResponseTask;
            sw.Stop();
            if (rh.Result is not null)
            {
                var res = rh.Result.Value.Deserialize<ExecResult>();
                if (res is not null && !string.IsNullOrEmpty(res.ErrorText))
                {
                    TxtRunnerOutput.AppendText($"\n[exit {res.ExitCode}] {res.ErrorText}\n");
                    TxtRunnerDuration.Text = $"Exit {res.ExitCode} · {sw.ElapsedMilliseconds} ms";
                }
                else
                {
                    TxtRunnerDuration.Text = $"OK · {sw.ElapsedMilliseconds} ms";
                }
            }
            else
            {
                TxtRunnerDuration.Text = $"{sw.ElapsedMilliseconds} ms";
            }

            TryPopulateStructuredTable(fullOut.ToString());
        }
        catch (Exception ex)
        {
            TxtRunnerDuration.Text = "Canceled / Error";
            TxtRunnerOutput.AppendText($"\n[error] {ex.Message}\n");
        }
        finally
        {
            _activeRunnerStream = null;
            BtnRunCommand.IsEnabled = true;
            BtnCancelCommand.IsEnabled = false;
        }
    }

    private void TryPopulateStructuredTable(string rawOutput)
    {
        string[] lines = rawOutput
            .Split('\n', StringSplitOptions.RemoveEmptyEntries)
            .Select(l => l.TrimEnd('\r'))
            .Where(l => !string.IsNullOrWhiteSpace(l))
            .ToArray();

        if (lines.Length < 2)
        {
            BtnShowTableOut.Content = "Structured Table (0)";
            return;
        }

        // Split columns on 2+ spaces or tabs (matches godeep's tabwriter output in ps, lsdev, df, help).
        static string[] SplitCols(string line) =>
            System.Text.RegularExpressions.Regex.Split(line.Trim(), @"\t+|\s{2,}");

        string[] headers = SplitCols(lines[0]);
        if (headers.Length < 2 || headers.Any(h => h.Length > 32))
        {
            BtnShowTableOut.Content = "Structured Table (0)";
            return;
        }

        var dt = new DataTable();
        var usedNames = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (string h in headers)
        {
            string colName = string.IsNullOrWhiteSpace(h) ? "Col" : h.Replace('.', '_');
            while (!usedNames.Add(colName)) colName += "_";
            dt.Columns.Add(colName);
        }

        int parsedRows = 0;
        for (int i = 1; i < lines.Length; i++)
        {
            string[] parts = SplitCols(lines[i]);
            if (parts.Length < 2) continue;
            var row = dt.NewRow();
            for (int c = 0; c < dt.Columns.Count; c++)
            {
                if (c == dt.Columns.Count - 1 && parts.Length > dt.Columns.Count)
                {
                    row[c] = string.Join("  ", parts.Skip(c));
                }
                else if (c < parts.Length)
                {
                    row[c] = parts[c];
                }
            }
            dt.Rows.Add(row);
            parsedRows++;
        }

        if (parsedRows > 0)
        {
            GridRunnerTable.ItemsSource = dt.DefaultView;
            BtnShowTableOut.Content = $"Structured Table ({parsedRows})";
        }
        else
        {
            BtnShowTableOut.Content = "Structured Table (0)";
        }
    }

    private void ShowRunnerTextMode()
    {
        TxtRunnerOutput.Visibility = Visibility.Visible;
        GridRunnerTable.Visibility = Visibility.Collapsed;
    }

    private void BtnShowTextOut_Click(object sender, RoutedEventArgs e) => ShowRunnerTextMode();

    private void BtnShowTableOut_Click(object sender, RoutedEventArgs e)
    {
        if (GridRunnerTable.ItemsSource is not null)
        {
            TxtRunnerOutput.Visibility = Visibility.Collapsed;
            GridRunnerTable.Visibility = Visibility.Visible;
        }
    }

    private void BtnCopyRunnerOutput_Click(object sender, RoutedEventArgs e)
    {
        Clipboard.SetText(TxtRunnerOutput.Text ?? "");
        SetStatus("Copied command output to Windows clipboard.");
    }

    private void BtnPillFocus_Click(object sender, RoutedEventArgs e) => SwitchToPage("focus");

    private void QuickCardShell_Click(object sender, RoutedEventArgs e) => SwitchToPage("shell");
    private void QuickCardFiles_Click(object sender, RoutedEventArgs e) => SwitchToPage("files");
    private void QuickCardSql_Click(object sender, RoutedEventArgs e) => SwitchToPage("sql");
    private async void QuickCardSelftest_Click(object sender, RoutedEventArgs e)
    {
        TxtRunnerCommand.Text = "selftest";
        await ExecuteRunnerCommandAsync("selftest");
    }
    private async void QuickCardSysReport_Click(object sender, RoutedEventArgs e)
    {
        const string reportCmd = "uptime; echo ''; mem; echo ''; df; echo ''; ps";
        TxtRunnerCommand.Text = reportCmd;
        await ExecuteRunnerCommandAsync(reportCmd);
    }

    // ==================== INTERACTIVE SHELL ====================

    private async Task OpenNewShellTabAsync()
    {
        if (_client is null) return;
        try
        {
            var stream = await _client.OpenStreamAsync("tty.open", new TtyOpenParams
            {
                Cols = 130,
                Rows = 40,
                Echo = false,
            });
            ResponseHeader rh = await stream.ResponseTask;
            int pid = rh.Result?.Deserialize<TtyOpenResult>()?.Pid ?? 0;

            var session = new ShellSession(_nextShellNumber++, stream, pid);
            session.PropertyChanged += (_, args) =>
            {
                if (args.PropertyName == nameof(ShellSession.OutputText) && LstShellTabs.SelectedItem == session)
                {
                    Dispatcher.BeginInvoke(() =>
                    {
                        TxtShellTranscript.Text = session.OutputText;
                        TxtShellTranscript.ScrollToEnd();
                    });
                }
            };

            _shells.Add(session);
            LstShellTabs.SelectedItem = session;

            _ = Task.Run(async () =>
            {
                try
                {
                    await foreach (byte[] chunk in stream.ReadDataAsync())
                    {
                        string text = Encoding.UTF8.GetString(chunk);
                        session.AppendOutput(text);
                    }
                }
                catch
                {
                    // Stream closed.
                }
                finally
                {
                    await Dispatcher.InvokeAsync(() => session.Exited = true);
                }
            });
        }
        catch (Exception ex)
        {
            SetStatus($"Failed to open shell: {ex.Message}");
        }
    }

    private void LstShellTabs_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (LstShellTabs.SelectedItem is ShellSession session)
        {
            TxtShellTranscript.Text = session.OutputText;
            TxtShellTranscript.ScrollToEnd();
        }
    }

    private async void BtnShellNewTab_Click(object sender, RoutedEventArgs e) => await OpenNewShellTabAsync();

    private async void BtnShellCloseTab_Click(object sender, RoutedEventArgs e)
    {
        if (LstShellTabs.SelectedItem is not ShellSession session) return;
        await session.DisposeAsync();
        _shells.Remove(session);
        if (_shells.Count > 0)
        {
            LstShellTabs.SelectedIndex = _shells.Count - 1;
        }
        else
        {
            TxtShellTranscript.Clear();
        }
    }

    private void BtnShellClear_Click(object sender, RoutedEventArgs e)
    {
        if (LstShellTabs.SelectedItem is ShellSession session)
        {
            session.ClearOutput();
            TxtShellTranscript.Clear();
        }
    }

    private async void BtnShellCtrlC_Click(object sender, RoutedEventArgs e)
    {
        if (LstShellTabs.SelectedItem is ShellSession session)
        {
            await session.Stream.SendDataAsync(new byte[] { 0x03 });
        }
    }

    private async void BtnShellSend_Click(object sender, RoutedEventArgs e) => await SendShellLineAsync();

    private async void TxtShellInput_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (LstShellTabs.SelectedItem is not ShellSession session) return;

        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await SendShellLineAsync();
        }
        else if (e.Key == Key.C && Keyboard.Modifiers == ModifierKeys.Control && string.IsNullOrEmpty(TxtShellInput.SelectedText))
        {
            e.Handled = true;
            await session.Stream.SendDataAsync(new byte[] { 0x03 });
        }
        else if (e.Key == Key.Up)
        {
            e.Handled = true;
            string? prev = session.RecallPrevious();
            if (prev is not null)
            {
                TxtShellInput.Text = prev;
                TxtShellInput.CaretIndex = TxtShellInput.Text.Length;
            }
        }
        else if (e.Key == Key.Down)
        {
            e.Handled = true;
            string? next = session.RecallNext();
            if (next is not null)
            {
                TxtShellInput.Text = next;
                TxtShellInput.CaretIndex = TxtShellInput.Text.Length;
            }
        }
        else if (e.Key == Key.Tab)
        {
            e.Handled = true;
            await CompleteShellInputAsync();
        }
    }

    private async Task SendShellLineAsync()
    {
        if (LstShellTabs.SelectedItem is not ShellSession session) return;
        string line = TxtShellInput.Text;
        TxtShellInput.Clear();
        TxtShellCompletions.Text = "";

        session.RecordHistory(line);
        session.AppendOutput(line + "\n");
        byte[] bytes = Encoding.UTF8.GetBytes(line + "\n");
        await session.Stream.SendDataAsync(bytes);
    }

    private async Task CompleteShellInputAsync()
    {
        if (_client is null) return;
        string before = TxtShellInput.Text;
        try
        {
            var res = await _client.CallAsync<CompleteResult>("tty.complete", new CompleteParams { Line = before });
            if (res.Candidates is null || res.Candidates.Count == 0)
            {
                TxtShellCompletions.Text = "(no completions)";
                return;
            }
            if (res.Candidates.Count == 1)
            {
                string prefix = res.Start <= before.Length ? before[..res.Start] : before;
                string suffix = res.Candidates[0].EndsWith('/') || res.Candidates[0].EndsWith(':') ? "" : " ";
                TxtShellInput.Text = prefix + res.Candidates[0] + suffix;
                TxtShellInput.CaretIndex = TxtShellInput.Text.Length;
                TxtShellCompletions.Text = "";
            }
            else
            {
                TxtShellCompletions.Text = "Completions: " + string.Join("   ", res.Candidates.Take(16));
            }
        }
        catch
        {
            // Ignore completion errors.
        }
    }

    // ==================== PROCESSES & GOROUTINES ====================

    private async Task RefreshProcsAsync()
    {
        if (_client is null) return;
        try
        {
            int? selectedPid = (GridProcs.SelectedItem as ProcInfo)?.NumericPid;
            var procs = await _client.CallAsync<List<ProcInfo>>("proc.list");
            GridProcs.ItemsSource = procs;
            if (selectedPid is not null)
            {
                GridProcs.SelectedItem = procs.FirstOrDefault(p => p.NumericPid == selectedPid);
            }
            await RefreshGoroutinesAsync(selectedPid is >= 0 ? selectedPid : null);
        }
        catch (Exception ex)
        {
            SetStatus($"proc.list: {ex.Message}");
        }
    }

    private async Task RefreshGoroutinesAsync(int? pid)
    {
        if (_client is null) return;
        object? arg = pid is not null ? new { pid } : null;
        var gs = await _client.CallAsync<List<GoroutineInfo>>("proc.goroutines", arg);
        GridGoroutines.ItemsSource = gs;
        TxtGoroutineHeader.Text = pid is not null
            ? $"Goroutines in PID {pid} ({gs.Count} goroutines)"
            : $"All Kernel & Runtime Goroutines ({gs.Count} total)";
    }

    private async void BtnRefreshProcs_Click(object sender, RoutedEventArgs e) => await RefreshProcsAsync();

    private async void GridProcs_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (GridProcs.SelectedItem is ProcInfo p && p.NumericPid >= 0)
        {
            await RefreshGoroutinesAsync(p.NumericPid);
        }
    }

    private async void BtnShowAllGoroutines_Click(object sender, RoutedEventArgs e)
    {
        GridProcs.SelectedItem = null;
        await RefreshGoroutinesAsync(null);
    }

    private async void BtnKillProc_Click(object sender, RoutedEventArgs e)
    {
        if (_client is null || GridProcs.SelectedItem is not ProcInfo p) return;
        if (!p.Killable)
        {
            SetStatus($"Process {p.Name} (PID {p.Pid}) is a protected core kernel process.");
            return;
        }
        try
        {
            await _client.CallVoidAsync("proc.kill", new KillParams { Pid = p.NumericPid });
            SetStatus($"Sent cooperative context cancel (Kill) to PID {p.NumericPid} ({p.Name}).");
            await RefreshProcsAsync();
        }
        catch (Exception ex)
        {
            SetStatus($"Kill failed: {ex.Message}");
        }
    }

    // ==================== FILES & VOLUMES (VFS) ====================

    private void BuildVolumeButtons()
    {
        WrapVolumes.Children.Clear();
        if (_catalog is null) return;

        foreach (var vol in _catalog.Volumes)
        {
            var btn = new Button
            {
                Content = vol.DisplayTitle,
                Style = (Style)FindResource("SubtleButton"),
                Margin = new Thickness(0, 0, 8, 6),
                Padding = new Thickness(11, 5, 11, 5),
                FontFamily = (FontFamily)FindResource("MonoFont"),
                FontSize = 12,
            };
            string target = vol.Name + ":";
            btn.Click += async (_, _) => await LoadVfsDirAsync(target);
            WrapVolumes.Children.Add(btn);
        }
    }

    private async Task LoadVfsDirAsync(string path)
    {
        if (_client is null) return;
        try
        {
            var entries = await _client.CallAsync<List<VfsEntry>>("vfs.readdir", new VfsPathParams { Path = path });
            _currentVfsPath = path;
            TxtVfsPath.Text = path;
            GridVfsEntries.ItemsSource = entries;
        }
        catch (Exception ex)
        {
            SetStatus($"VFS error ({path}): {ex.Message}");
        }
    }

    private async void BtnVfsGo_Click(object sender, RoutedEventArgs e) => await LoadVfsDirAsync(TxtVfsPath.Text.Trim());

    private async void TxtVfsPath_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await LoadVfsDirAsync(TxtVfsPath.Text.Trim());
        }
    }

    private async void BtnVfsUp_Click(object sender, RoutedEventArgs e)
    {
        string p = _currentVfsPath.TrimEnd('/');
        int colon = p.IndexOf(':');
        if (colon < 0 || colon == p.Length - 1)
        {
            await LoadVfsDirAsync("/");
            return;
        }
        string vol = p[..(colon + 1)];
        string rest = p[(colon + 1)..];
        int slash = rest.LastIndexOf('/');
        await LoadVfsDirAsync(slash > 0 ? vol + rest[..slash] : vol);
    }

    private async void GridVfsEntries_MouseDoubleClick(object sender, MouseButtonEventArgs e)
    {
        if (GridVfsEntries.SelectedItem is VfsEntry entry && entry.IsDir)
        {
            await LoadVfsDirAsync(entry.Path);
        }
    }

    private async void GridVfsEntries_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_client is null || GridVfsEntries.SelectedItem is not VfsEntry entry || entry.IsDir)
        {
            BtnOpenInGoTable.Visibility = Visibility.Collapsed;
            return;
        }

        bool isSqlite = entry.Name.EndsWith(".db", StringComparison.OrdinalIgnoreCase)
                     || entry.Name.EndsWith(".sqlite", StringComparison.OrdinalIgnoreCase)
                     || entry.Name.EndsWith(".sqlite3", StringComparison.OrdinalIgnoreCase);
        BtnOpenInGoTable.Visibility = isSqlite ? Visibility.Visible : Visibility.Collapsed;
        BtnOpenInGoTable.Tag = entry.Path;

        try
        {
            var rf = await _client.CallAsync<VfsReadResult>("vfs.read", new VfsPathParams { Path = entry.Path });
            TxtEditorPath.Text = rf.Path + (rf.Writable ? "  [writable]" : "  [read-only]");
            if (rf.IsBinary)
            {
                TxtFileEditor.Text = $"[Binary file — {rf.Size:N0} bytes]";
                TxtFileEditor.IsReadOnly = true;
                BtnSaveVfsFile.IsEnabled = false;
            }
            else
            {
                TxtFileEditor.Text = rf.Text;
                TxtFileEditor.IsReadOnly = !rf.Writable;
                BtnSaveVfsFile.IsEnabled = rf.Writable;
                BtnSaveVfsFile.Tag = rf.Path;
            }
        }
        catch (Exception ex)
        {
            SetStatus($"Read error: {ex.Message}");
        }
    }

    private async void BtnSaveVfsFile_Click(object sender, RoutedEventArgs e)
    {
        if (_client is null || BtnSaveVfsFile.Tag is not string filePath) return;
        try
        {
            await _client.CallVoidAsync("vfs.write", new VfsWriteParams
            {
                Path = filePath,
                Text = TxtFileEditor.Text,
            });
            SetStatus($"Saved {filePath}");
            await LoadVfsDirAsync(_currentVfsPath);
        }
        catch (Exception ex)
        {
            SetStatus($"Save failed: {ex.Message}");
        }
    }

    private void BtnVfsNewFile_Click(object sender, RoutedEventArgs e)
    {
        string basePath = _currentVfsPath.EndsWith(':') ? _currentVfsPath : _currentVfsPath.TrimEnd('/') + "/";
        string newPath = basePath + "notes.txt";
        TxtEditorPath.Text = newPath + "  [new writable file]";
        TxtFileEditor.Clear();
        TxtFileEditor.IsReadOnly = false;
        BtnSaveVfsFile.IsEnabled = true;
        BtnSaveVfsFile.Tag = newPath;
        TxtFileEditor.Focus();
    }

    private async void BtnVfsMkdir_Click(object sender, RoutedEventArgs e)
    {
        if (_client is null) return;
        string basePath = _currentVfsPath.EndsWith(':') ? _currentVfsPath : _currentVfsPath.TrimEnd('/') + "/";
        string folderPath = basePath + "new-folder";
        try
        {
            await _client.CallVoidAsync("vfs.mkdir", new VfsPathParams { Path = folderPath });
            await LoadVfsDirAsync(_currentVfsPath);
            SetStatus($"Created folder {folderPath}");
        }
        catch (Exception ex)
        {
            SetStatus($"Mkdir failed: {ex.Message}");
        }
    }

    private async void BtnVfsDelete_Click(object sender, RoutedEventArgs e)
    {
        if (_client is null || GridVfsEntries.SelectedItem is not VfsEntry entry) return;
        try
        {
            await _client.CallVoidAsync("vfs.remove", new VfsPathParams { Path = entry.Path });
            await LoadVfsDirAsync(_currentVfsPath);
            SetStatus($"Removed {entry.Path}");
        }
        catch (Exception ex)
        {
            SetStatus($"Delete failed: {ex.Message}");
        }
    }

    private async void BtnOpenInGoTable_Click(object sender, RoutedEventArgs e)
    {
        if (BtnOpenInGoTable.Tag is not string dbPath) return;
        TxtSqlDbPath.Text = dbPath;
        SwitchToPage("sql");
        await LoadSqlSchemaAsync();
    }

    // ==================== GOTABLE (SQLITE) ====================

    private async Task LoadSqlSchemaAsync()
    {
        if (_client is null) return;
        try
        {
            var tables = await _client.CallAsync<List<SqlTableInfo>>("sql.tables", new SqlTablesParams
            {
                DbPath = TxtSqlDbPath.Text.Trim(),
            });
            LstSqlTables.ItemsSource = tables;
            TxtSqlStats.Text = $"Loaded {tables.Count} tables/views from {TxtSqlDbPath.Text.Trim()}";
            if (tables.Count > 0)
            {
                LstSqlTables.SelectedIndex = 0;
            }
        }
        catch (Exception ex)
        {
            TxtSqlStats.Text = $"Schema error: {ex.Message}";
        }
    }

    private async void BtnSqlLoadSchema_Click(object sender, RoutedEventArgs e) => await LoadSqlSchemaAsync();

    private async void LstSqlTables_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (LstSqlTables.SelectedItem is not SqlTableInfo tbl) return;
        string escaped = tbl.Name.Replace("\"", "\"\"");
        TxtSqlQuery.Text = $"SELECT * FROM \"{escaped}\" LIMIT 200;";
        await ExecuteSqlQueryAsync();
    }

    private async void BtnSqlExec_Click(object sender, RoutedEventArgs e) => await ExecuteSqlQueryAsync();

    private async void TxtSqlQuery_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter && Keyboard.Modifiers == ModifierKeys.Control)
        {
            e.Handled = true;
            await ExecuteSqlQueryAsync();
        }
    }

    private async Task ExecuteSqlQueryAsync()
    {
        if (_client is null) return;
        try
        {
            var res = await _client.CallAsync<SqlQueryResult>("sql.query", new SqlQueryParams
            {
                DbPath = TxtSqlDbPath.Text.Trim(),
                Sql = TxtSqlQuery.Text,
                Limit = 500,
            });

            var dt = new DataTable();
            if (res.Columns is not null)
            {
                var used = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
                foreach (string c in res.Columns)
                {
                    string clean = string.IsNullOrWhiteSpace(c) ? "col" : c.Replace('.', '_');
                    while (!used.Add(clean)) clean += "_";
                    dt.Columns.Add(clean);
                }
            }
            if (res.Rows is not null)
            {
                foreach (var r in res.Rows)
                {
                    var row = dt.NewRow();
                    for (int i = 0; i < Math.Min(r.Count, dt.Columns.Count); i++)
                    {
                        row[i] = r[i];
                    }
                    dt.Rows.Add(row);
                }
            }
            GridSqlResults.ItemsSource = dt.DefaultView;
            TxtSqlStats.Text = $"{res.RowCount} row(s) in {res.ElapsedMs} ms" + (res.Truncated ? " (truncated at 500)" : "");
        }
        catch (Exception ex)
        {
            TxtSqlStats.Text = $"SQL error: {ex.Message}";
        }
    }

    // ==================== FOCUS & SETTINGS ====================

    private static string FocusAppliedStampPath =>
        Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "GoDeep", "focus-applied.txt");

    private static string ReadAppliedStamp()
    {
        try
        {
            return File.Exists(FocusAppliedStampPath) ? File.ReadAllText(FocusAppliedStampPath).Trim() : "";
        }
        catch
        {
            return "";
        }
    }

    private static void WriteAppliedStamp(string stamp)
    {
        try
        {
            string? dir = Path.GetDirectoryName(FocusAppliedStampPath);
            if (!string.IsNullOrWhiteSpace(dir))
            {
                Directory.CreateDirectory(dir);
            }
            File.WriteAllText(FocusAppliedStampPath, stamp);
        }
        catch
        {
            // Best-effort local stamp persistence.
        }
    }

    private static string ComputeAppliedStamp(FocusStatusResult fs)
    {
        string endsAt = fs.EndsAt ?? "";
        string blocked = string.Join(",", (fs.BlockedHosts ?? []).OrderBy(s => s, StringComparer.Ordinal));
        string allowed = string.Join(",", (fs.AllowedHosts ?? []).OrderBy(s => s, StringComparer.Ordinal));
        return $"{endsAt}|{blocked}|{allowed}";
    }

    private static bool CheckSystemInSync(FocusStatusResult fs)
    {
        if (fs.HostsInSync == false)
        {
            return false;
        }
        FirewallStatus fw = FocusFirewall.QueryStatus();
        if (!fs.Active)
        {
            return fw.RuleCount == 0;
        }
        bool needsFirewall = (fs.BlockedHosts ?? []).Any(h =>
            IPAddress.TryParse(h, out _) || !FocusFirewall.FirewallExempt(h));
        if (!needsFirewall)
        {
            return true;
        }
        return fw.RuleCount > 0
            && string.Equals(ReadAppliedStamp(), ComputeAppliedStamp(fs), StringComparison.Ordinal);
    }

    private void UpdateFocusPill(bool focusActive)
    {
        if (!_systemInSync)
        {
            PillFocus.Text = "Focus: Needs Admin";
            PillFocus.Foreground = (Brush)FindResource("AccentAmberBrush");
        }
        else if (focusActive)
        {
            PillFocus.Text = "Focus: ON";
            PillFocus.Foreground = (Brush)FindResource("AccentAmberBrush");
        }
        else
        {
            PillFocus.Text = "Focus: Off";
            PillFocus.Foreground = (Brush)FindResource("TextMutedBrush");
        }
    }

    private void UpdateFocusSyncUi(FocusStatusResult? fs)
    {
        _systemInSync = fs is null || CheckSystemInSync(fs);
        UpdateFocusPill(fs?.Active ?? (_lastFocusActive ?? false));

        if (fs is null || _systemInSync)
        {
            BorderFocusSyncBanner.Visibility = Visibility.Collapsed;
            return;
        }

        BorderFocusSyncBanner.Visibility = Visibility.Visible;
        if (fs.Active)
        {
            TxtFocusSyncBanner.Text = "Chrome, Edge and other apps aren't blocked yet: hosts and Windows Defender Firewall need Administrator approval.";
            BtnFocusApplySystem.Content = "Block in All Apps (Admin)...";
        }
        else
        {
            TxtFocusSyncBanner.Text = "The block has ended, but Windows hosts or Focus firewall rules are still present.";
            BtnFocusApplySystem.Content = "Remove Block from Hosts & Firewall (Admin)...";
        }
    }

    private async Task RefreshFocusSyncStateAsync()
    {
        if (_client is null) return;
        try
        {
            var fs = await _client.CallAsync<FocusStatusResult>("focus.status");
            _lastFocusStatus = fs;
            _lastFocusActive = fs.Active;
            _lastFocusEndUtc = fs.Active
                ? DateTimeOffset.UtcNow.AddSeconds(Math.Max(0, fs.RemainingSec))
                : null;
            UpdateFocusSyncUi(fs);
        }
        catch
        {
            // Ignore transient IPC errors during refresh.
        }
    }

    private async Task RefreshFocusOnStateChangeAsync()
    {
        if (PageFocus.Visibility == Visibility.Visible)
        {
            await RefreshFocusAndSettingsAsync();
        }
        else
        {
            await RefreshFocusSyncStateAsync();
        }
    }

    private async Task RefreshFocusAndSettingsAsync()
    {
        if (_client is null) return;
        try
        {
            var fs = await _client.CallAsync<FocusStatusResult>("focus.status");
            RenderFocusStatus(fs);
            await FillFocusPresetsAsync(fs);

            var nss = await _client.CallAsync<List<string>>("settings.namespaces");
            LstSettingsNs.ItemsSource = nss;
            if (LstSettingsNs.SelectedItem is null && nss.Count > 0)
            {
                LstSettingsNs.SelectedIndex = 0;
            }
        }
        catch (Exception ex)
        {
            SetStatus($"Focus/Settings load error: {ex.Message}");
        }
    }

    private void RenderFocusStatus(FocusStatusResult fs)
    {
        _lastFocusStatus = fs;
        _lastFocusActive = fs.Active;
        if (fs.Active)
        {
            var rem = TimeSpan.FromSeconds(Math.Max(0, fs.RemainingSec));
            _lastFocusEndUtc = DateTimeOffset.UtcNow.Add(rem);
            TxtFocusBanner.Text = $"ACTIVE until {fs.EndsAt} ({(int)rem.TotalHours:D2}:{rem.Minutes:D2}:{rem.Seconds:D2} left — locked)";
            TxtFocusBanner.Foreground = (Brush)FindResource("AccentAmberBrush");
        }
        else
        {
            _lastFocusEndUtc = null;
            TxtFocusBanner.Text = "Inactive — add distraction hosts and start a timer";
            TxtFocusBanner.Foreground = (Brush)FindResource("AccentCyanBrush");
        }
        TxtFocusHostNote.Text = string.IsNullOrWhiteSpace(fs.SyncNote)
            ? (fs.HostNote ?? "")
            : $"{fs.HostNote} · {fs.SyncNote}";
        LstBlockedHosts.ItemsSource = fs.BlockedHosts ?? [];
        LstAllowedHosts.ItemsSource = fs.AllowedHosts ?? [];
        UpdateFocusSyncUi(fs);
    }

    private async Task<(string Message, bool Ok)?> ApplySystemHostsAsync()
    {
        if (_client is null || _applyingSystemHosts) return null;
        _applyingSystemHosts = true;
        BtnFocusApplySystem.IsEnabled = false;
        try
        {
            var hf = await _client.CallAsync<FocusHostsResult>("focus.hosts");
            var st = await _client.CallAsync<FocusStatusResult>("focus.status");
            if (CheckSystemInSync(st))
            {
                UpdateFocusSyncUi(st);
                return null;
            }
            if (!string.Equals(Path.GetFullPath(hf.Path), Path.GetFullPath(HostsFile.Path), StringComparison.OrdinalIgnoreCase))
            {
                return ($"godeep asked to write {hf.Path}, not {HostsFile.Path}", false);
            }

            DateTimeOffset? endsAt = null;
            if (!string.IsNullOrWhiteSpace(hf.EndsAt)
                && DateTimeOffset.TryParse(hf.EndsAt, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var parsedEnd))
            {
                endsAt = parsedEnd;
            }
            else if (st.Active)
            {
                endsAt = DateTimeOffset.UtcNow.AddSeconds(Math.Max(1, st.RemainingSec));
            }

            AppliedResult applied = await HostsAdmin.ApplyAsync(hf, st.Active ? endsAt : null);
            WriteAppliedStamp(st.Active ? ComputeAppliedStamp(st) : "");
            await RefreshFocusSyncStateAsync();

            if (!st.Active || (applied.Names == 0 && applied.Addrs == 0))
            {
                return ("Block ended for the whole PC: hosts cleared and Windows Firewall rules removed", true);
            }

            string msg = $"Blocked in all Windows apps: {applied.Addrs} addresses in Windows Firewall ({applied.RuleCount} rules), {applied.Names} names in hosts";
            var exemptShown = applied.Exempt.Where(e => !e.StartsWith("www.", StringComparison.OrdinalIgnoreCase)).ToList();
            if (exemptShown.Count > 0)
            {
                msg += $" · {string.Join(", ", exemptShown)} hosts-only (shares Google's servers)";
            }
            if (!applied.FirewallEnabled)
            {
                msg += " (warning: Windows Defender Firewall is disabled on the active network profile)";
            }
            return (msg, true);
        }
        catch (Exception ex)
        {
            await RefreshFocusSyncStateAsync();
            return (ex.Message, false);
        }
        finally
        {
            BtnFocusApplySystem.IsEnabled = true;
            _applyingSystemHosts = false;
        }
    }

    // Quick-block buttons from this target's focus_presets row of
    // ui_targets (the same list the Mac and Omarchy apps show); sites
    // already blocked are left out.
    private async Task FillFocusPresetsAsync(FocusStatusResult fs)
    {
        if (_client is null) return;
        List<string> sites;
        try
        {
            var t = await _client.CallAsync<UITargetResult>("ui.target", new UITargetParams { Target = UITargetResult.Current });
            sites = t.List("focus_presets");
        }
        catch
        {
            return; // an older godeep without ui.target: no presets
        }
        var blocked = new HashSet<string>(fs.BlockedHosts ?? []);
        while (PnlFocusPresets.Children.Count > 1) PnlFocusPresets.Children.RemoveAt(1);
        foreach (var site in sites.Where(s => !blocked.Contains(s)))
        {
            var b = new Button
            {
                Content = "+ " + site,
                Tag = site,
                Padding = new Thickness(8, 3, 8, 3),
                FontSize = 11.5,
                Margin = new Thickness(0, 0, 4, 4),
                Style = (Style)FindResource("SubtleButton"),
            };
            b.Click += BtnFocusPreset_Click;
            PnlFocusPresets.Children.Add(b);
        }
    }

    private async Task<bool> RunFocusActionAsync(FocusActionParams p)
    {
        if (_client is null) return false;
        try
        {
            var fs = await _client.CallAsync<FocusStatusResult>("focus.action", p);
            var parts = new List<string>();
            string actionSummary = FocusSummary(p.Action, fs);
            if (!string.IsNullOrEmpty(actionSummary))
            {
                parts.Add(actionSummary);
            }

            bool applyFailed = false;
            if (!CheckSystemInSync(fs))
            {
                fs.SyncNote = null;
                var sys = await ApplySystemHostsAsync();
                if (sys is not null)
                {
                    parts.Add(sys.Value.Message);
                    applyFailed = !sys.Value.Ok;
                    if (sys.Value.Ok)
                    {
                        fs = await _client.CallAsync<FocusStatusResult>("focus.status");
                    }
                }
            }

            RenderFocusStatus(fs);
            TxtFocusResult.Text = string.Join(" · ", parts);
            TxtFocusResult.Foreground = (Brush)FindResource(applyFailed ? "AccentAmberBrush" : "AccentCyanBrush");
            if (p.Action is "block" or "unblock") await FillFocusPresetsAsync(fs);
            return true;
        }
        catch (Exception ex)
        {
            TxtFocusResult.Text = ex.Message;
            TxtFocusResult.Foreground = (Brush)FindResource("AccentAmberBrush");
            SetStatus($"Focus: {ex.Message}");
            return false;
        }
    }

    private async void BtnFocusApplySystem_Click(object sender, RoutedEventArgs e)
    {
        var sys = await ApplySystemHostsAsync();
        if (sys is not null)
        {
            TxtFocusResult.Text = sys.Value.Message;
            TxtFocusResult.Foreground = (Brush)FindResource(sys.Value.Ok ? "AccentCyanBrush" : "AccentAmberBrush");
            SetStatus(sys.Value.Message);
        }
        await RefreshFocusAndSettingsAsync();
    }

    private static string FocusSummary(string action, FocusStatusResult fs)
    {
        string verb = action switch
        {
            "block" => "Blocked",
            "unblock" => "Unblocked",
            "allow" => "Allowed",
            "unallow" => "Removed from allow list",
            _ => "",
        };
        var parts = new List<string>();
        if (fs.Changed is { Count: > 0 }) parts.Add($"{verb} {string.Join(", ", fs.Changed)}");
        if (fs.Rejected is { Count: > 0 }) parts.Add("refused " + string.Join("; ", fs.Rejected));
        return string.Join(" · ", parts);
    }

    private async void BtnFocus25m_Click(object sender, RoutedEventArgs e) =>
        await RunFocusActionAsync(new FocusActionParams { Action = "start", Spec = "25m" });

    private async void BtnFocus1h_Click(object sender, RoutedEventArgs e) =>
        await RunFocusActionAsync(new FocusActionParams { Action = "start", Spec = "1h" });

    private async void BtnFocus2h_Click(object sender, RoutedEventArgs e) =>
        await RunFocusActionAsync(new FocusActionParams { Action = "start", Spec = "2h" });

    private async void BtnFocusCustom_Click(object sender, RoutedEventArgs e)
    {
        string spec = TxtFocusCustomSpec.Text.Trim();
        if (string.IsNullOrEmpty(spec)) return;
        await RunFocusActionAsync(new FocusActionParams { Action = "start", Spec = spec });
    }

    private async void BtnFocusPreset_Click(object sender, RoutedEventArgs e)
    {
        if (sender is Button btn && btn.Tag is string host && !string.IsNullOrEmpty(host))
        {
            await RunFocusActionAsync(new FocusActionParams { Action = "block", Hosts = [host] });
        }
    }

    private async void BtnFocusStop_Click(object sender, RoutedEventArgs e) =>
        await RunFocusActionAsync(new FocusActionParams { Action = "stop" });

    // The box takes one site or many (cnn.com, a URL, a pasted list);
    // godeep splits and checks them. It is cleared only when something
    // was added, so a typo can be fixed.
    private async Task AddFocusSitesAsync(string action)
    {
        string h = TxtFocusHost.Text.Trim();
        if (string.IsNullOrEmpty(h)) return;
        if (await RunFocusActionAsync(new FocusActionParams { Action = action, Hosts = [h] }))
        {
            TxtFocusHost.Clear();
        }
    }

    private async void TxtFocusHost_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key != Key.Enter) return;
        e.Handled = true;
        await AddFocusSitesAsync(Keyboard.Modifiers == ModifierKeys.Shift ? "allow" : "block");
    }

    private async void BtnFocusAddBlock_Click(object sender, RoutedEventArgs e) => await AddFocusSitesAsync("block");

    private async void BtnFocusAddAllow_Click(object sender, RoutedEventArgs e) => await AddFocusSitesAsync("allow");

    private async void BtnFocusRemoveBlock_Click(object sender, RoutedEventArgs e)
    {
        if (LstBlockedHosts.SelectedItem is string blocked)
        {
            await RunFocusActionAsync(new FocusActionParams { Action = "unblock", Hosts = [blocked] });
            return;
        }
        if (LstAllowedHosts.SelectedItem is string allowed)
        {
            await RunFocusActionAsync(new FocusActionParams { Action = "unallow", Hosts = [allowed] });
        }
    }

    private async void BtnRefreshSettings_Click(object sender, RoutedEventArgs e) =>
        await RefreshFocusAndSettingsAsync();

    private async void LstSettingsNs_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_client is null || LstSettingsNs.SelectedItem is not string ns) return;
        TxtSetNs.Text = ns;
        try
        {
            var items = await _client.CallAsync<List<SettingsItemDto>>("settings.list", new { @namespace = ns });
            GridSettingsItems.ItemsSource = items;
        }
        catch (Exception ex)
        {
            SetStatus($"settings.list: {ex.Message}");
        }
    }

    private void GridSettingsItems_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (GridSettingsItems.SelectedItem is SettingsItemDto it)
        {
            TxtSetNs.Text = it.Namespace;
            TxtSetKey.Text = it.Key;
            TxtSetVal.Text = it.Value;
        }
    }

    private async void BtnSettingsSave_Click(object sender, RoutedEventArgs e)
    {
        if (_client is null) return;
        string ns = TxtSetNs.Text.Trim();
        string key = TxtSetKey.Text.Trim();
        if (string.IsNullOrEmpty(ns) || string.IsNullOrEmpty(key)) return;
        try
        {
            await _client.CallVoidAsync("settings.set", new SettingsMutateParams
            {
                Namespace = ns,
                Key = key,
                Value = TxtSetVal.Text,
            });
            SetStatus($"Saved {ns}/{key} in godeep.db");
            await RefreshFocusAndSettingsAsync();
            LstSettingsNs.SelectedItem = ns;
        }
        catch (Exception ex)
        {
            SetStatus($"settings.set: {ex.Message}");
        }
    }

    private async void BtnSettingsDelete_Click(object sender, RoutedEventArgs e)
    {
        if (_client is null) return;
        string ns = TxtSetNs.Text.Trim();
        string key = TxtSetKey.Text.Trim();
        if (string.IsNullOrEmpty(ns) || string.IsNullOrEmpty(key)) return;
        try
        {
            await _client.CallVoidAsync("settings.delete", new SettingsMutateParams { Namespace = ns, Key = key });
            SetStatus($"Deleted {ns}/{key}");
            await RefreshFocusAndSettingsAsync();
        }
        catch (Exception ex)
        {
            SetStatus($"settings.delete: {ex.Message}");
        }
    }

    // ==================== DMESG & DAEMON LIFECYCLE ====================

    private void ApplyDmesgFilter()
    {
        string all = _rawDmesg.ToString();
        string filter = TxtDmesgFilter.Text.Trim();
        if (string.IsNullOrEmpty(filter))
        {
            TxtDmesg.Text = all;
        }
        else
        {
            var matched = all
                .Split('\n')
                .Where(l => l.Contains(filter, StringComparison.OrdinalIgnoreCase));
            TxtDmesg.Text = string.Join("\n", matched);
        }
        TxtDmesg.ScrollToEnd();
    }

    private void TxtDmesgFilter_TextChanged(object sender, TextChangedEventArgs e) => ApplyDmesgFilter();

    private void BtnCopyDmesg_Click(object sender, RoutedEventArgs e)
    {
        Clipboard.SetText(TxtDmesg.Text ?? "");
        SetStatus("Copied dmesg log to Windows clipboard.");
    }

    private async void BtnReconnect_Click(object sender, RoutedEventArgs e) => await ConnectAndHydrateAsync();

    private async void BtnQuitDaemon_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            if (_client is not null && _client.IsConnected)
            {
                await _client.CallVoidAsync("daemon.shutdown");
            }
        }
        catch
        {
            // Daemon shutting down.
        }
        Application.Current.Shutdown(0);
    }

    private void SetStatus(string message) => TxtStatusBar.Text = message;
}
