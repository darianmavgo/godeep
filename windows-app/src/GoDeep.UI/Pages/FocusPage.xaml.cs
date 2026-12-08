using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class FocusPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;

    public event Action? AddressChanged;

    public FocusPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Hosts";
        Grid.Note = "Del removes a host";
        Grid.OnRefresh = LoadAsync;
        Grid.OnDeleteRows = rows => _ = RemoveRowsAsync(rows);
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        var btnRemove = new Button
        {
            Content = "Remove Selected",
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(8, 3, 8, 3),
        };
        btnRemove.Click += async (_, _) => await RemoveRowsAsync(Grid.SelectedRows);
        Grid.AddToolbarElement(btnRemove);

        _app.TelemetryUpdated += OnTelemetryTick;
        _app.FocusUpdated += () =>
        {
            if (IsVisible && _app.FocusStatus is { } st)
            {
                RenderStatus(st);
            }
        };
    }

    public string GetAddress() => GoDeepAddress.PageUrl("focus", Grid.CurrentSort, Grid.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        await LoadAsync();
        TxtHost.Focus();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private void OnTelemetryTick()
    {
        if (!IsVisible) return;
        var st = _app.FocusStatus;
        var endUtc = _app.FocusEndUtc;
        if (st is null || !st.Active || endUtc is null) return;

        var rem = endUtc.Value - DateTimeOffset.UtcNow;
        if (rem <= TimeSpan.Zero)
        {
            _ = LoadAsync();
        }
        else
        {
            TxtBanner.Text = $"Focus on · {CellFormat.Duration(rem.TotalMilliseconds)} left (until {st.EndsAt})";
        }
    }

    private async Task LoadAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            var fs = await c.CallAsync<FocusStatusResult>("focus.status");
            IReadOnlyList<string>? planned = null;
            if (fs.Active)
            {
                try
                {
                    var hf = await c.CallAsync<FocusHostsResult>("focus.hosts");
                    planned = hf.Firewall ?? [];
                }
                catch { }
            }
            _app.UpdateFocusStatusSnapshot(fs, planned);
            RenderStatus(fs);
            FillPresets(fs);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private void RenderStatus(FocusStatusResult fs)
    {
        if (fs.Active)
        {
            var rem = TimeSpan.FromSeconds(Math.Max(0, fs.RemainingSec));
            DotStatus.Fill = (Brush)FindResource("AccentGreenBrush");
            TxtBanner.Text = $"Focus on · {CellFormat.Duration(rem.TotalMilliseconds)} left (until {fs.EndsAt})";
            BtnStartStop.Content = "Stop";
            BtnStartStop.Style = (Style)FindResource("DangerButton");
        }
        else
        {
            DotStatus.Fill = (Brush)FindResource("TextMutedBrush");
            TxtBanner.Text = "Focus off";
            BtnStartStop.Content = "Start";
            BtnStartStop.Style = (Style)FindResource("PrimaryButton");
        }

        TxtHostNote.Text = string.IsNullOrWhiteSpace(fs.SyncNote)
            ? (fs.HostNote ?? "")
            : $"{fs.HostNote} · {fs.SyncNote}";

        if (_app.SystemInSync)
        {
            BorderSyncBanner.Visibility = Visibility.Collapsed;
        }
        else
        {
            BorderSyncBanner.Visibility = Visibility.Visible;
            if (fs.Active)
            {
                TxtSyncBanner.Text = "Chrome, Edge and other apps aren't blocked yet: hosts and Windows Defender Firewall need Administrator approval.";
                BtnApplySystem.Content = "Block in All Apps (Admin)...";
            }
            else
            {
                TxtSyncBanner.Text = "The block has ended, but Windows hosts or Focus firewall rules are still present.";
                BtnApplySystem.Content = "Remove Block from Hosts & Firewall (Admin)...";
            }
        }

        var rows = new List<string[]>();
        foreach (string h in fs.BlockedHosts ?? []) rows.Add([h, "blocked"]);
        foreach (string h in fs.AllowedHosts ?? []) rows.Add([h, "allowed"]);
        Grid.SetSource(["host", "list"], rows);
    }

    private void FillPresets(FocusStatusResult fs)
    {
        var sites = _app.Target?.List("focus_presets") ?? [];
        var blocked = new HashSet<string>(fs.BlockedHosts ?? [], StringComparer.OrdinalIgnoreCase);
        while (PnlPresets.Children.Count > 1) PnlPresets.Children.RemoveAt(1);
        foreach (string site in sites.Where(s => !blocked.Contains(s)))
        {
            var b = new Button
            {
                Content = "+ " + site,
                Tag = site,
                Padding = new Thickness(8, 2, 8, 2),
                FontSize = 11.5,
                Margin = new Thickness(0, 0, 4, 4),
                Style = (Style)FindResource("SubtleButton"),
            };
            b.Click += async (_, _) => await RunActionAsync(new FocusActionParams { Action = "block", Hosts = [site] });
            PnlPresets.Children.Add(b);
        }
    }

    private async Task<bool> RunActionAsync(FocusActionParams p)
    {
        var c = _app.Client;
        if (c is null) return false;
        try
        {
            var fs = await c.CallAsync<FocusStatusResult>("focus.action", p);
            IReadOnlyList<string>? planned = null;
            if (fs.Active)
            {
                try
                {
                    var hf = await c.CallAsync<FocusHostsResult>("focus.hosts");
                    planned = hf.Firewall ?? [];
                }
                catch { }
            }
            var parts = new List<string>();
            string summary = FocusSummary(p.Action, fs);
            if (!string.IsNullOrEmpty(summary)) parts.Add(summary);

            bool applyFailed = false;
            if (!AppModel.CheckSystemInSync(fs, planned ?? _app.PlannedFirewallAddrs))
            {
                fs.SyncNote = null;
                var sys = await _app.ApplySystemHostsAsync();
                if (sys is not null)
                {
                    parts.Add(sys.Value.Message);
                    applyFailed = !sys.Value.Ok;
                    if (sys.Value.Ok)
                    {
                        fs = await c.CallAsync<FocusStatusResult>("focus.status");
                        if (fs.Active)
                        {
                            try
                            {
                                var hf = await c.CallAsync<FocusHostsResult>("focus.hosts");
                                planned = hf.Firewall ?? [];
                            }
                            catch { }
                        }
                    }
                }
            }

            _app.UpdateFocusStatusSnapshot(fs, planned);
            RenderStatus(fs);
            if (p.Action is "block" or "unblock") FillPresets(fs);

            ShowResult(string.Join(" · ", parts), !applyFailed);
            return true;
        }
        catch (Exception ex)
        {
            ShowResult(ex.Message, ok: false);
            return false;
        }
    }

    private void ShowResult(string text, bool ok)
    {
        if (string.IsNullOrWhiteSpace(text))
        {
            TxtResult.Visibility = Visibility.Collapsed;
            return;
        }
        TxtResult.Text = text;
        TxtResult.Foreground = (Brush)FindResource(ok ? "AccentGreenBrush" : "AccentAmberBrush");
        TxtResult.Visibility = Visibility.Visible;
    }

    private static string FocusSummary(string action, FocusStatusResult fs)
    {
        string verb = action switch
        {
            "block" => "Blocked",
            "unblock" => "Unblocked",
            "allow" => "Allowed",
            "unallow" => "Removed from allow list",
            "start" => "Started",
            "stop" => "Stopped",
            _ => "",
        };
        var parts = new List<string>();
        if (fs.Changed is { Count: > 0 }) parts.Add($"{verb} {string.Join(", ", fs.Changed)}");
        if (fs.Rejected is { Count: > 0 }) parts.Add("refused " + string.Join("; ", fs.Rejected));
        return string.Join(" · ", parts);
    }

    private async Task AddSitesAsync(string action)
    {
        string h = TxtHost.Text.Trim();
        if (string.IsNullOrEmpty(h)) return;
        if (await RunActionAsync(new FocusActionParams { Action = action, Hosts = [h] }))
        {
            TxtHost.Clear();
        }
    }

    private async Task RemoveRowsAsync(IReadOnlyList<string[]> rows)
    {
        foreach (var r in rows)
        {
            if (r.Length < 2) continue;
            string action = r[1] == "blocked" ? "unblock" : "unallow";
            await RunActionAsync(new FocusActionParams { Action = action, Hosts = [r[0]] });
        }
    }

    private async void BtnStartStop_Click(object sender, RoutedEventArgs e)
    {
        bool active = _app.FocusStatus?.Active == true;
        if (active)
        {
            await RunActionAsync(new FocusActionParams { Action = "stop" });
        }
        else
        {
            string spec = TxtSpec.Text.Trim();
            if (string.IsNullOrEmpty(spec)) spec = "25m";
            await RunActionAsync(new FocusActionParams { Action = "start", Spec = spec });
        }
    }

    private async void Btn25m_Click(object sender, RoutedEventArgs e)
    {
        TxtSpec.Text = "25m";
        await RunActionAsync(new FocusActionParams { Action = "start", Spec = "25m" });
    }

    private async void Btn1h_Click(object sender, RoutedEventArgs e)
    {
        TxtSpec.Text = "1h";
        await RunActionAsync(new FocusActionParams { Action = "start", Spec = "1h" });
    }

    private async void Btn2h_Click(object sender, RoutedEventArgs e)
    {
        TxtSpec.Text = "2h";
        await RunActionAsync(new FocusActionParams { Action = "start", Spec = "2h" });
    }

    private async void TxtHost_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key != Key.Enter) return;
        e.Handled = true;
        await AddSitesAsync(Keyboard.Modifiers == ModifierKeys.Shift ? "allow" : "block");
    }

    private async void BtnBlock_Click(object sender, RoutedEventArgs e) => await AddSitesAsync("block");

    private async void BtnAllow_Click(object sender, RoutedEventArgs e) => await AddSitesAsync("allow");

    private async void BtnApplySystem_Click(object sender, RoutedEventArgs e)
    {
        BtnApplySystem.IsEnabled = false;
        try
        {
            var sys = await _app.ApplySystemHostsAsync();
            if (sys is not null)
            {
                ShowResult(sys.Value.Message, sys.Value.Ok);
            }
            await LoadAsync();
        }
        finally
        {
            BtnApplySystem.IsEnabled = true;
        }
    }
}
