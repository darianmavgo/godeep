using System.Diagnostics;
using System.IO;
using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;
using Microsoft.Win32;

namespace GoDeep.UI.Pages;

public partial class GoSharePage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private GoShareStatusResult? _status;
    private bool _configDirty;
    private readonly Dictionary<string, (string Text, bool Ok)> _pingStatus = new(StringComparer.Ordinal);

    public event Action? AddressChanged;

    public GoSharePage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        TxtDeviceName.TextChanged += (_, _) => _configDirty = true;
        TxtInbox.TextChanged += (_, _) => _configDirty = true;
        ChkAutoTrustTailscale.Checked += (_, _) => _configDirty = true;
        ChkAutoTrustTailscale.Unchecked += (_, _) => _configDirty = true;

        _app.GoShareUpdated += OnModelGoShareUpdated;
    }

    public string GetAddress() => GoDeepAddress.PageUrl("goshare");

    public async Task OnNavigatedToAsync()
    {
        await RefreshAsync();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private void OnModelGoShareUpdated()
    {
        if (_app.GoShareStatus is { } st)
        {
            Render(st);
        }
    }

    private async Task RefreshAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            var st = await c.CallAsync<GoShareStatusResult>("goshare.status");
            Render(st);
        }
        catch (Exception ex)
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentRedBrush");
            TxtConfigStatus.Text = ex.Message;
        }
    }

    private void Render(GoShareStatusResult st)
    {
        _status = st;

        TxtHeader.Text = $"GoShare · {st.Name} ({st.Id}) · UDP :{st.ListenPort}";
        if (st.TailscaleRunning && !string.IsNullOrWhiteSpace(st.TailscaleIp))
        {
            string dnsShort = (st.TailscaleDns ?? "").Split('.', StringSplitOptions.RemoveEmptyEntries).FirstOrDefault() ?? "";
            TxtTailscalePill.Text = string.IsNullOrWhiteSpace(dnsShort)
                ? $"Tailscale · {st.TailscaleIp}"
                : $"Tailscale · {dnsShort} · {st.TailscaleIp}";
            TxtTailscalePill.Foreground = (Brush)FindResource("AccentGreenBrush");
            BorderTailscalePill.BorderBrush = (Brush)FindResource("AccentBrush");
        }
        else
        {
            TxtTailscalePill.Text = "LAN only";
            TxtTailscalePill.Foreground = (Brush)FindResource("TextMutedBrush");
            BorderTailscalePill.BorderBrush = (Brush)FindResource("BorderStrongBrush");
        }

        if (!_configDirty)
        {
            TxtDeviceName.Text = st.Name;
            TxtInbox.Text = st.Inbox;
            ChkAutoTrustTailscale.IsChecked = st.AutoTrustTailscale;
            _configDirty = false;
        }

        RenderPending(st.Transfers);
        RenderPeers(st.Peers);
        RenderTrusted(st.Trusted);
        RenderTransfers(st.Transfers);
    }

    private void RenderPending(List<GoShareTransferDto> transfers)
    {
        PnlPending.Children.Clear();
        var pending = transfers.Where(t => t.State == "pending").ToList();
        if (pending.Count == 0)
        {
            BorderPending.Visibility = Visibility.Collapsed;
            return;
        }
        BorderPending.Visibility = Visibility.Visible;

        foreach (var tr in pending)
        {
            var card = new Border
            {
                Background = (Brush)FindResource("BgPageBrush"),
                BorderBrush = (Brush)FindResource("BorderStrongBrush"),
                BorderThickness = new Thickness(1),
                CornerRadius = new CornerRadius(5),
                Padding = new Thickness(10, 8, 10, 8),
                Margin = new Thickness(0, 0, 0, 6),
            };
            var dock = new DockPanel();

            var actions = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
            DockPanel.SetDock(actions, Dock.Right);

            var btnAcceptTrust = new Button
            {
                Content = "Accept & Trust",
                Style = (Style)FindResource("PrimaryButton"),
                Margin = new Thickness(0, 0, 6, 0),
            };
            btnAcceptTrust.Click += async (_, _) => await RespondAsync(tr.Id, true, true);

            var btnAcceptOnce = new Button
            {
                Content = "Accept Once",
                Style = (Style)FindResource("SubtleButton"),
                Margin = new Thickness(0, 0, 6, 0),
            };
            btnAcceptOnce.Click += async (_, _) => await RespondAsync(tr.Id, true, false);

            var btnDecline = new Button
            {
                Content = "Decline",
                Style = (Style)FindResource("DangerButton"),
            };
            btnDecline.Click += async (_, _) => await RespondAsync(tr.Id, false, false);

            actions.Children.Add(btnAcceptTrust);
            actions.Children.Add(btnAcceptOnce);
            actions.Children.Add(btnDecline);
            dock.Children.Add(actions);

            var info = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
            string fileSummary = string.Join(", ", tr.Files.Select(f => $"{f.Name} ({CellFormat.ByteSize(f.Size)})"));
            info.Children.Add(new TextBlock
            {
                Text = $"{tr.PeerName} ({tr.PeerOs ?? "peer"}) · {tr.Transport ?? "quic"}",
                FontWeight = FontWeights.SemiBold,
                FontSize = 13,
                Foreground = (Brush)FindResource("TextPrimaryBrush"),
            });
            info.Children.Add(new TextBlock
            {
                Text = $"{tr.Files.Count} file(s) · {CellFormat.ByteSize(tr.TotalBytes)}: {fileSummary}",
                FontSize = 11.5,
                FontFamily = (FontFamily)FindResource("MonoFont"),
                Foreground = (Brush)FindResource("TextMutedBrush"),
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 2, 12, 0),
            });
            dock.Children.Add(info);
            card.Child = dock;
            PnlPending.Children.Add(card);
        }
    }

    private void RenderPeers(List<GoSharePeerDto> peers)
    {
        PnlPeers.Children.Clear();
        TxtNoPeers.Visibility = peers.Count == 0 ? Visibility.Visible : Visibility.Collapsed;

        foreach (var p in peers)
        {
            var row = new Border
            {
                Background = (Brush)FindResource("BgPageBrush"),
                BorderBrush = (Brush)FindResource("BorderSubtleBrush"),
                BorderThickness = new Thickness(1),
                CornerRadius = new CornerRadius(5),
                Padding = new Thickness(10, 8, 10, 8),
                Margin = new Thickness(0, 0, 0, 6),
                AllowDrop = true,
            };

            string targetKey = string.IsNullOrWhiteSpace(p.Id) ? $"{p.Addr}:{p.Port}" : p.Id;
            row.DragOver += (_, e) =>
            {
                e.Effects = e.Data.GetDataPresent(DataFormats.FileDrop) ? DragDropEffects.Copy : DragDropEffects.None;
                e.Handled = true;
            };
            row.Drop += async (_, e) =>
            {
                if (e.Data.GetData(DataFormats.FileDrop) is string[] dropped && dropped.Length > 0)
                {
                    await SendFilesAsync(targetKey, dropped);
                }
            };

            var dock = new DockPanel();
            var right = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
            DockPanel.SetDock(right, Dock.Right);

            right.Children.Add(MakePill(string.IsNullOrWhiteSpace(p.Transport) ? "quic" : p.Transport, "AccentGreenBrush"));
            if (p.SameUser)
            {
                right.Children.Add(MakePill("my tailnet", "AccentGreenBrush"));
            }
            else if (p.OnTailnet)
            {
                right.Children.Add(MakePill("tailnet", "TextMutedBrush"));
            }
            if (p.Trusted)
            {
                right.Children.Add(MakePill("trusted", "AccentGreenBrush"));
            }

            var btnPing = new Button
            {
                Content = "Ping",
                Style = (Style)FindResource("SecondaryButton"),
                Margin = new Thickness(6, 0, 0, 0),
            };
            btnPing.Click += async (_, _) => await PingPeerAsync(targetKey);
            right.Children.Add(btnPing);

            var btnSend = new Button
            {
                Content = "Send Files…",
                Style = (Style)FindResource("PrimaryButton"),
                Margin = new Thickness(6, 0, 0, 0),
            };
            btnSend.Click += async (_, _) => await PickAndSendAsync(targetKey);
            right.Children.Add(btnSend);
            dock.Children.Add(right);

            var left = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
            left.Children.Add(new TextBlock
            {
                Text = $"{p.Name} ({p.Os})",
                FontWeight = FontWeights.SemiBold,
                FontSize = 13,
                Foreground = (Brush)FindResource("TextPrimaryBrush"),
            });
            string subtitle = string.IsNullOrWhiteSpace(p.TailscaleDns)
                ? $"{p.Addr}:{p.Port} · {p.Id}"
                : $"{p.Addr}:{p.Port} · {p.TailscaleDns}";
            left.Children.Add(new TextBlock
            {
                Text = subtitle,
                FontSize = 11,
                FontFamily = (FontFamily)FindResource("MonoFont"),
                Foreground = (Brush)FindResource("TextMutedBrush"),
                Margin = new Thickness(0, 2, 8, 0),
            });
            if (_pingStatus.TryGetValue(targetKey, out var pingState))
            {
                left.Children.Add(new TextBlock
                {
                    Text = pingState.Text,
                    FontSize = 11,
                    FontFamily = (FontFamily)FindResource("MonoFont"),
                    Foreground = (Brush)FindResource(pingState.Ok ? "AccentGreenBrush" : "AccentRedBrush"),
                    Margin = new Thickness(0, 2, 8, 0),
                    TextWrapping = TextWrapping.Wrap,
                });
            }
            dock.Children.Add(left);
            row.Child = dock;
            PnlPeers.Children.Add(row);
        }
    }

    private void RenderTrusted(List<GoShareTrustedDto> trusted)
    {
        PnlTrusted.Children.Clear();
        TxtNoTrusted.Visibility = trusted.Count == 0 ? Visibility.Visible : Visibility.Collapsed;

        foreach (var tp in trusted)
        {
            var chip = new Border
            {
                Background = (Brush)FindResource("BgPageBrush"),
                BorderBrush = (Brush)FindResource("BorderStrongBrush"),
                BorderThickness = new Thickness(1),
                CornerRadius = new CornerRadius(5),
                Padding = new Thickness(9, 5, 7, 5),
                Margin = new Thickness(0, 0, 6, 6),
            };
            var sp = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
            sp.Children.Add(new TextBlock
            {
                Text = $"{tp.Name} ({tp.Id})",
                FontSize = 12,
                FontFamily = (FontFamily)FindResource("MonoFont"),
                Foreground = (Brush)FindResource("TextPrimaryBrush"),
                VerticalAlignment = VerticalAlignment.Center,
                Margin = new Thickness(0, 0, 8, 0),
            });
            var btnRevoke = new Button
            {
                Content = "Revoke",
                Style = (Style)FindResource("DangerButton"),
                Padding = new Thickness(6, 2, 6, 2),
                FontSize = 11,
            };
            btnRevoke.Click += async (_, _) => await UntrustAsync(tp.Id);
            sp.Children.Add(btnRevoke);
            chip.Child = sp;
            PnlTrusted.Children.Add(chip);
        }
    }

    private void RenderTransfers(List<GoShareTransferDto> transfers)
    {
        PnlTransfers.Children.Clear();
        TxtNoTransfers.Visibility = transfers.Count == 0 ? Visibility.Visible : Visibility.Collapsed;

        foreach (var tr in transfers.Take(30))
        {
            var row = new Border
            {
                Background = (Brush)FindResource("BgPageBrush"),
                BorderBrush = (Brush)FindResource("BorderSubtleBrush"),
                BorderThickness = new Thickness(1),
                CornerRadius = new CornerRadius(5),
                Padding = new Thickness(10, 7, 10, 7),
                Margin = new Thickness(0, 0, 0, 6),
            };
            var dock = new DockPanel();
            var right = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
            DockPanel.SetDock(right, Dock.Right);

            string stateBrush = tr.State switch
            {
                "completed" => "AccentGreenBrush",
                "pending" or "transferring" => "AccentAmberBrush",
                _ => "AccentRedBrush",
            };
            right.Children.Add(MakePill(tr.State, stateBrush));

            if (tr.State == "completed" && tr.Direction == "in" && tr.SavedPaths.Count > 0)
            {
                var btnOpen = new Button
                {
                    Content = "Open",
                    Style = (Style)FindResource("SubtleButton"),
                    Padding = new Thickness(8, 2, 8, 2),
                    Margin = new Thickness(6, 0, 0, 0),
                };
                string saved = tr.SavedPaths[0];
                btnOpen.Click += (_, _) => OpenSavedPath(saved);
                right.Children.Add(btnOpen);
            }
            dock.Children.Add(right);

            var left = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
            string arrow = tr.Direction == "in" ? "IN ←" : "OUT →";
            string fileNames = string.Join(", ", tr.Files.Select(f => f.Name));
            left.Children.Add(new TextBlock
            {
                Text = $"{arrow} {tr.PeerName} · {fileNames}",
                FontSize = 12.5,
                FontWeight = FontWeights.SemiBold,
                Foreground = (Brush)FindResource("TextPrimaryBrush"),
            });

            string progress = tr.TotalBytes > 0
                ? $"{CellFormat.ByteSize(tr.DoneBytes)} / {CellFormat.ByteSize(tr.TotalBytes)} ({Math.Min(100, (int)(tr.DoneBytes * 100 / tr.TotalBytes))}%)"
                : "0 B";
            string detail = $"{progress} · {tr.Transport ?? "quic"}";
            if (!string.IsNullOrWhiteSpace(tr.Error))
            {
                detail += $" · {tr.Error}";
            }
            else if (tr.SavedPaths.Count > 0)
            {
                detail += $" · {tr.SavedPaths[0]}";
            }

            left.Children.Add(new TextBlock
            {
                Text = detail,
                FontSize = 11,
                FontFamily = (FontFamily)FindResource("MonoFont"),
                Foreground = (Brush)FindResource("TextMutedBrush"),
                TextTrimming = TextTrimming.CharacterEllipsis,
                Margin = new Thickness(0, 2, 10, 0),
            });
            dock.Children.Add(left);
            row.Child = dock;
            PnlTransfers.Children.Add(row);
        }
    }

    private Border MakePill(string text, string brushKey) => new()
    {
        Background = (Brush)FindResource("BgHeadBrush"),
        BorderBrush = (Brush)FindResource("BorderStrongBrush"),
        BorderThickness = new Thickness(1),
        CornerRadius = new CornerRadius(9),
        Padding = new Thickness(7, 2, 7, 2),
        Margin = new Thickness(0, 0, 5, 0),
        Child = new TextBlock
        {
            Text = text,
            FontSize = 10.5,
            FontFamily = (FontFamily)FindResource("MonoFont"),
            Foreground = (Brush)FindResource(brushKey),
        },
    };

    private async Task PickAndSendAsync(string target)
    {
        var dlg = new OpenFileDialog
        {
            Title = $"Send files via GoShare to {target}",
            Multiselect = true,
            CheckFileExists = true,
        };
        if (dlg.ShowDialog() != true || dlg.FileNames.Length == 0)
        {
            return;
        }
        await SendFilesAsync(target, dlg.FileNames);
    }

    private async Task SendFilesAsync(string target, string[] paths)
    {
        var c = _app.Client;
        if (c is null) return;
        TxtConfigStatus.Foreground = (Brush)FindResource("TextMutedBrush");
        TxtConfigStatus.Text = $"Sending {paths.Length} file(s) to {target}…";
        try
        {
            var tr = await c.CallAsync<GoShareTransferDto>("goshare.send", new GoShareSendParams
            {
                Target = target,
                Paths = [.. paths],
            });
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentGreenBrush");
            TxtConfigStatus.Text = $"Sent {tr.Files.Count} file(s) via {tr.Transport ?? "quic"}";
            await RefreshAsync();
        }
        catch (Exception ex)
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentRedBrush");
            TxtConfigStatus.Text = ex.Message;
            await RefreshAsync();
        }
    }

    private async Task RespondAsync(string transferId, bool accept, bool trust)
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            await c.CallVoidAsync("goshare.respond", new GoShareRespondParams
            {
                TransferId = transferId,
                Accept = accept,
                Trust = trust,
            });
            await RefreshAsync();
        }
        catch (Exception ex)
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentRedBrush");
            TxtConfigStatus.Text = ex.Message;
        }
    }

    private async Task UntrustAsync(string id)
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            await c.CallVoidAsync("goshare.untrust", new GoShareUntrustParams { Id = id });
            await RefreshAsync();
        }
        catch (Exception ex)
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentRedBrush");
            TxtConfigStatus.Text = ex.Message;
        }
    }

    private void OpenSavedPath(string savedPath)
    {
        if (Path.IsPathRooted(savedPath) && File.Exists(savedPath))
        {
            Process.Start(new ProcessStartInfo("explorer.exe", $"/select,\"{savedPath}\"") { UseShellExecute = true });
            return;
        }
        if (!string.IsNullOrWhiteSpace(_status?.InboxHostPath) && Directory.Exists(_status.InboxHostPath))
        {
            Process.Start(new ProcessStartInfo("explorer.exe", _status.InboxHostPath) { UseShellExecute = true });
            return;
        }
        _app.OpenVolumeInFiles(_status?.Inbox ?? "GODEEPDATA:/goshare");
    }

    private async void BtnScan_Click(object sender, RoutedEventArgs e)
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            var st = await c.CallAsync<GoShareStatusResult>("goshare.scan");
            Render(st);
        }
        catch (Exception ex)
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentRedBrush");
            TxtConfigStatus.Text = ex.Message;
        }
    }

    private void BtnOpenInbox_Click(object sender, RoutedEventArgs e)
    {
        string? dir = _status?.InboxHostPath;
        if (!string.IsNullOrWhiteSpace(dir))
        {
            Directory.CreateDirectory(dir);
            Process.Start(new ProcessStartInfo("explorer.exe", dir) { UseShellExecute = true });
            return;
        }
        _app.OpenVolumeInFiles(_status?.Inbox ?? "GODEEPDATA:/goshare");
    }

    private void BtnBrowseInbox_Click(object sender, RoutedEventArgs e)
    {
        var dlg = new OpenFolderDialog
        {
            Title = "Choose GoShare Inbox Folder",
        };
        if (dlg.ShowDialog() == true && !string.IsNullOrWhiteSpace(dlg.FolderName))
        {
            TxtInbox.Text = dlg.FolderName;
            _configDirty = true;
        }
    }

    private void BtnPresetScreens_Click(object sender, RoutedEventArgs e)
    {
        TxtInbox.Text = "host:/screens";
        _configDirty = true;
    }

    private async void BtnSaveConfig_Click(object sender, RoutedEventArgs e)
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            var st = await c.CallAsync<GoShareStatusResult>("goshare.config", new GoShareConfigParams
            {
                DeviceName = TxtDeviceName.Text.Trim(),
                Inbox = TxtInbox.Text.Trim(),
                AutoTrustTailscale = ChkAutoTrustTailscale.IsChecked == true,
            });
            _configDirty = false;
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentGreenBrush");
            TxtConfigStatus.Text = "Saved";
            Render(st);
        }
        catch (Exception ex)
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentRedBrush");
            TxtConfigStatus.Text = ex.Message;
        }
    }

    private async void BtnManualSend_Click(object sender, RoutedEventArgs e)
    {
        string target = TxtManualTarget.Text.Trim();
        if (string.IsNullOrWhiteSpace(target))
        {
            TxtConfigStatus.Foreground = (Brush)FindResource("AccentAmberBrush");
            TxtConfigStatus.Text = "Enter a peer name, Tailscale IP, or host:port first.";
            return;
        }
        await PickAndSendAsync(target);
    }

    private async Task PingPeerAsync(string target)
    {
        var c = _app.Client;
        if (c is null) return;

        _pingStatus[target] = ("Pinging…", true);
        if (_status is { } cur) RenderPeers(cur.Peers);

        try
        {
            var stream = await c.OpenStreamAsync("exec.run", new ExecParams
            {
                Cmd = $"goshare ping --json {QuoteShellArg(target)}",
            });
            var buf = new StringBuilder();
            await foreach (byte[] chunk in stream.ReadDataAsync())
            {
                buf.Append(Encoding.UTF8.GetString(chunk));
            }
            _ = await stream.ResponseTask;

            string raw = buf.ToString().Trim();
            var res = string.IsNullOrEmpty(raw) ? null : JsonSerializer.Deserialize<GoSharePingResult>(raw);
            if (res is null)
            {
                _pingStatus[target] = ("Empty ping response", false);
            }
            else if (res.Reachable)
            {
                _pingStatus[target] = ($"{res.RttMs:F1} ms via {res.Transport} ({res.Addr})", true);
            }
            else
            {
                _pingStatus[target] = (string.IsNullOrWhiteSpace(res.Error) ? "Unreachable" : res.Error!, false);
            }
        }
        catch (Exception ex)
        {
            _pingStatus[target] = (ex.Message, false);
        }

        if (_status is { } after) RenderPeers(after.Peers);
    }

    private static string QuoteShellArg(string value) =>
        "'" + value.Replace("'", "'\\''") + "'";
}
