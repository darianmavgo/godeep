using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Interop;
using System.Windows.Media;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;
using GoDeep.UI.Pages;

namespace GoDeep.UI;

public partial class MainWindow : Window
{
    [DllImport("dwmapi.dll", PreserveSig = true)]
    private static extern int DwmSetWindowAttribute(nint hwnd, int attr, ref int attrValue, int attrSize);

    private readonly AppModel _app = new();
    private readonly string? _initialPage;
    private readonly string? _initialAddress;
    private readonly Dictionary<PageId, UserControl> _pageCache = [];
    private readonly Dictionary<PageId, (Border Row, TextBlock Title, TextBlock Glyph, Border Badge, TextBlock BadgeText)> _navRows = [];
    private IGoDeepPage? _activePage;
    private bool _sidebarVisible = true;
    private bool _addressFocused;
    private string _currentAddress = GoDeepAddress.KernelDataset;

    public MainWindow(string? initialPage = null, string? initialAddress = null)
    {
        _initialPage = initialPage;
        _initialAddress = initialAddress;
        InitializeComponent();

        BuildSidebar();
        TxtConn.ToolTip = $@"\\.\pipe\{GoDeepPipeClient.GetPipeName()}";

        _app.ConnectionChanged += UpdateConnectionChrome;
        _app.TelemetryUpdated += UpdateSidebarBadgesAndFocusPill;
        _app.CatalogUpdated += UpdateSidebarBadgesAndFocusPill;
        _app.FocusUpdated += UpdateSidebarBadgesAndFocusPill;
        _app.GoShareUpdated += UpdateSidebarBadgesAndFocusPill;
        _app.AddressRefreshRequested += RefreshAddressBar;
        _app.PageChanged += async page => await ShowPageAsync(page);
        _app.ActivateWindowRequested += async page =>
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
            if (page is not null)
            {
                _app.CurrentPage = page.Value;
                await ShowPageAsync(page.Value);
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
            _ = DwmSetWindowAttribute(hwnd, 20, ref dark, sizeof(int));
        }
    }

    private async void OnWindowLoaded(object sender, RoutedEventArgs e)
    {
        await _app.ConnectAsync();

        if (_app.Connection == ConnectionStatus.Connected)
        {
            if (!string.IsNullOrWhiteSpace(_initialAddress))
            {
                _ = _app.GoToAddress(_initialAddress);
            }
            else if (PageCatalog.TryParsePage(_initialPage, out var target))
            {
                _app.CurrentPage = target;
            }
            await ShowPageAsync(_app.CurrentPage);
        }
    }

    private async void OnWindowClosed(object? sender, EventArgs e)
    {
        _activePage?.OnNavigatedFrom();
        foreach (var page in _pageCache.Values.OfType<IAsyncDisposable>())
        {
            await page.DisposeAsync();
        }
        _pageCache.Clear();
        await _app.DisposeAsync();
    }

    // ==================== SIDEBAR BUILD & BADGES ====================

    private void BuildSidebar()
    {
        PnlSidebarSections.Children.Clear();
        _navRows.Clear();

        foreach (var section in PageCatalog.Sections)
        {
            var hdr = new TextBlock
            {
                Text = section.Title.ToUpperInvariant(),
                FontSize = 10,
                FontWeight = FontWeights.SemiBold,
                Foreground = (Brush)FindResource("TextMutedBrush"),
                Margin = new Thickness(10, 10, 8, 4),
            };
            PnlSidebarSections.Children.Add(hdr);

            foreach (var meta in section.Pages)
            {
                var grid = new Grid();
                grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(20) });
                grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

                var glyph = new TextBlock
                {
                    Text = meta.Glyph,
                    FontFamily = (FontFamily)FindResource("IconFont"),
                    FontSize = 12,
                    Foreground = (Brush)FindResource("TextMutedBrush"),
                    VerticalAlignment = VerticalAlignment.Center,
                };
                Grid.SetColumn(glyph, 0);

                var title = new TextBlock
                {
                    Text = meta.Title,
                    FontSize = 12.5,
                    Foreground = (Brush)FindResource("TextPrimaryBrush"),
                    VerticalAlignment = VerticalAlignment.Center,
                    TextTrimming = TextTrimming.CharacterEllipsis,
                };
                Grid.SetColumn(title, 1);

                var badgeText = new TextBlock
                {
                    FontSize = 10,
                    FontWeight = FontWeights.SemiBold,
                    Foreground = (Brush)FindResource("TextMutedBrush"),
                };
                var badge = new Border
                {
                    Background = new SolidColorBrush(Color.FromRgb(45, 47, 52)),
                    CornerRadius = new CornerRadius(8),
                    Padding = new Thickness(6, 1, 6, 1),
                    Margin = new Thickness(6, 0, 0, 0),
                    VerticalAlignment = VerticalAlignment.Center,
                    Visibility = Visibility.Collapsed,
                    Child = badgeText,
                };
                Grid.SetColumn(badge, 2);

                grid.Children.Add(glyph);
                grid.Children.Add(title);
                grid.Children.Add(badge);

                var row = new Border
                {
                    CornerRadius = new CornerRadius(5),
                    Padding = new Thickness(9, 5, 8, 5),
                    Margin = new Thickness(0, 1, 0, 1),
                    Cursor = Cursors.Hand,
                    Background = Brushes.Transparent,
                    Child = grid,
                };

                PageId captured = meta.Id;
                row.MouseLeftButtonUp += async (_, _) =>
                {
                    if (_app.CurrentPage == captured)
                    {
                        await ShowPageAsync(captured);
                    }
                    else
                    {
                        _app.CurrentPage = captured;
                    }
                };
                row.MouseEnter += (_, _) =>
                {
                    if (_app.CurrentPage != captured)
                    {
                        row.Background = (Brush)FindResource("BgHoverBrush");
                    }
                };
                row.MouseLeave += (_, _) =>
                {
                    if (_app.CurrentPage != captured)
                    {
                        row.Background = Brushes.Transparent;
                    }
                };

                _navRows[meta.Id] = (row, title, glyph, badge, badgeText);
                PnlSidebarSections.Children.Add(row);
            }
        }
        HighlightSelectedNav();
    }

    private void HighlightSelectedNav()
    {
        foreach (var (id, item) in _navRows)
        {
            bool selected = id == _app.CurrentPage;
            item.Row.Background = selected ? (Brush)FindResource("BgSelectedBrush") : Brushes.Transparent;
            item.Title.FontWeight = selected ? FontWeights.SemiBold : FontWeights.Normal;
            item.Title.Foreground = selected ? Brushes.White : (Brush)FindResource("TextPrimaryBrush");
            item.Glyph.Foreground = selected ? (Brush)FindResource("AccentGreenBrush") : (Brush)FindResource("TextMutedBrush");
        }
    }

    private void UpdateSidebarBadgesAndFocusPill()
    {
        foreach (var (id, item) in _navRows)
        {
            string? count = _app.PageCountBadge(id);
            if (string.IsNullOrEmpty(count))
            {
                item.Badge.Visibility = Visibility.Collapsed;
            }
            else
            {
                item.BadgeText.Text = count;
                item.Badge.Visibility = Visibility.Visible;
                if (id == PageId.Focus)
                {
                    item.BadgeText.Foreground = (Brush)FindResource(_app.SystemInSync ? "AccentGreenBrush" : "AccentAmberBrush");
                }
                else if (id == PageId.GoShare)
                {
                    item.BadgeText.Foreground = (Brush)FindResource(count.EndsWith('!') ? "AccentAmberBrush" : "AccentGreenBrush");
                }
                else
                {
                    item.BadgeText.Foreground = (Brush)FindResource("TextMutedBrush");
                }
            }
        }

        if (!_app.SystemInSync)
        {
            TxtFocusPill.Text = "Focus: Needs Admin";
            TxtFocusPill.Foreground = (Brush)FindResource("AccentAmberBrush");
            BtnFocusPill.Visibility = Visibility.Visible;
        }
        else if (_app.FocusStatus?.Active == true)
        {
            TxtFocusPill.Text = "Focus: ON";
            TxtFocusPill.Foreground = (Brush)FindResource("AccentGreenBrush");
            BtnFocusPill.Visibility = Visibility.Visible;
        }
        else
        {
            BtnFocusPill.Visibility = Visibility.Collapsed;
        }
    }

    // ==================== CONNECTION & NAVIGATION ====================

    private void UpdateConnectionChrome()
    {
        switch (_app.Connection)
        {
            case ConnectionStatus.Connecting:
                DotConn.Fill = (Brush)FindResource("AccentAmberBrush");
                TxtConn.Text = "connecting…";
                TxtConnecting.Text = _app.ConnectionMessage;
                PanelConnecting.Visibility = Visibility.Visible;
                PanelFailed.Visibility = Visibility.Collapsed;
                PageHost.Visibility = Visibility.Collapsed;
                break;

            case ConnectionStatus.Connected:
                DotConn.Fill = (Brush)FindResource("AccentGreenBrush");
                TxtConn.Text = _app.ConnectionMessage;
                PanelConnecting.Visibility = Visibility.Collapsed;
                PanelFailed.Visibility = Visibility.Collapsed;
                PageHost.Visibility = Visibility.Visible;
                break;

            case ConnectionStatus.Failed:
                DotConn.Fill = (Brush)FindResource("AccentRedBrush");
                TxtConn.Text = "not running";
                TxtFailedError.Text = _app.ConnectionMessage;
                PanelConnecting.Visibility = Visibility.Collapsed;
                PanelFailed.Visibility = Visibility.Visible;
                PageHost.Visibility = Visibility.Collapsed;
                break;
        }
    }

    private async Task ShowPageAsync(PageId pageId)
    {
        HighlightSelectedNav();
        var meta = PageCatalog.Meta(pageId);
        Title = $"GoDeep — {meta.Title}";

        if (_app.Connection != ConnectionStatus.Connected)
        {
            return;
        }

        _activePage?.OnNavigatedFrom();

        if (!_pageCache.TryGetValue(pageId, out var control))
        {
            control = CreatePage(pageId);
            if (control is IGoDeepPage gp)
            {
                gp.AddressChanged += RefreshAddressBar;
            }
            _pageCache[pageId] = control;
        }

        PageHost.Content = control;
        _activePage = control as IGoDeepPage;
        if (_activePage is not null)
        {
            await _activePage.OnNavigatedToAsync();
        }
        RefreshAddressBar();
    }

    private UserControl CreatePage(PageId pageId) => pageId switch
    {
        PageId.Hub => new OverviewPage(_app),
        PageId.Telemetry => new TelemetryPage(_app),
        PageId.Logs => new KernelLogPage(_app),
        PageId.Procs => new ProcessesPage(_app),
        PageId.Goroutines => new GoroutinesPage(_app),
        PageId.Run => new CommandTablePage(_app),
        PageId.Shell => new ShellPage(_app),
        PageId.Commands or PageId.Devices or PageId.Ports or PageId.Volumes or PageId.Features => new CatalogPage(_app, pageId),
        PageId.Sql => new SqlPage(_app),
        PageId.Settings => new SettingsPage(_app),
        PageId.Targets => new TargetsPage(_app),
        PageId.Files => new FilesPage(_app),
        PageId.GoShare => new GoSharePage(_app),
        PageId.Screen => new ScreenPage(_app),
        PageId.Focus => new FocusPage(_app),
        _ => new OverviewPage(_app),
    };

    // ==================== BANQUET BAR & SHORTCUTS ====================

    private void RefreshAddressBar()
    {
        string addr = _activePage?.GetAddress() ?? GoDeepAddress.PageUrl(PageCatalog.Meta(_app.CurrentPage).Key);
        _currentAddress = addr;

        if (!_addressFocused)
        {
            TxtBanquetAddress.Text = addr;
            TxtBanquetError.Visibility = Visibility.Collapsed;
        }

        if (addr.StartsWith(GoDeepAddress.KernelDataset, StringComparison.OrdinalIgnoreCase))
        {
            TxtBanquetGlyph.Text = "\uE950";
        }
        else if (addr.EndsWith('/'))
        {
            TxtBanquetGlyph.Text = "\uE8B7";
        }
        else
        {
            TxtBanquetGlyph.Text = "\uE968";
        }
    }

    private void Window_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.L && Keyboard.Modifiers == ModifierKeys.Control)
        {
            e.Handled = true;
            TxtBanquetAddress.Focus();
            TxtBanquetAddress.SelectAll();
        }
        else if (e.Key == Key.S && Keyboard.Modifiers == (ModifierKeys.Control | ModifierKeys.Alt))
        {
            e.Handled = true;
            ToggleSidebar();
        }
    }

    private void ToggleSidebar()
    {
        _sidebarVisible = !_sidebarVisible;
        if (_sidebarVisible)
        {
            ColSidebar.Width = new GridLength(220);
            ColSidebar.MinWidth = 185;
            ColSplitter.Width = new GridLength(4);
            BorderSidebar.Visibility = Visibility.Visible;
            SplitSidebar.Visibility = Visibility.Visible;
        }
        else
        {
            ColSidebar.MinWidth = 0;
            ColSidebar.Width = new GridLength(0);
            ColSplitter.Width = new GridLength(0);
            BorderSidebar.Visibility = Visibility.Collapsed;
            SplitSidebar.Visibility = Visibility.Collapsed;
        }
    }

    private void BtnToggleSidebar_Click(object sender, RoutedEventArgs e) => ToggleSidebar();

    private void TxtBanquetAddress_GotKeyboardFocus(object sender, KeyboardFocusChangedEventArgs e)
    {
        _addressFocused = true;
        BorderBanquet.BorderBrush = (Brush)FindResource("AccentBrush");
    }

    private void TxtBanquetAddress_LostKeyboardFocus(object sender, KeyboardFocusChangedEventArgs e)
    {
        _addressFocused = false;
        BorderBanquet.BorderBrush = (Brush)FindResource("BorderSubtleBrush");
        TxtBanquetAddress.Text = _currentAddress;
        TxtBanquetError.Visibility = Visibility.Collapsed;
    }

    private void TxtBanquetAddress_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            string? err = _app.GoToAddress(TxtBanquetAddress.Text);
            if (err is not null)
            {
                TxtBanquetError.Text = err;
                TxtBanquetError.Visibility = Visibility.Visible;
            }
            else
            {
                TxtBanquetError.Visibility = Visibility.Collapsed;
                _addressFocused = false;
                Keyboard.ClearFocus();
                RefreshAddressBar();
            }
        }
        else if (e.Key == Key.Escape)
        {
            e.Handled = true;
            TxtBanquetAddress.Text = _currentAddress;
            TxtBanquetError.Visibility = Visibility.Collapsed;
            Keyboard.ClearFocus();
        }
    }

    private async void BtnCopyAddress_Click(object sender, RoutedEventArgs e)
    {
        Clipboard.SetText(_currentAddress);
        BtnCopyAddress.Content = "\uE73E";
        BtnCopyAddress.Foreground = (Brush)FindResource("AccentGreenBrush");
        await Task.Delay(1200);
        BtnCopyAddress.Content = "\uE8C8";
        BtnCopyAddress.Foreground = (Brush)FindResource("TextMutedBrush");
    }

    private void BtnFocusPill_Click(object sender, RoutedEventArgs e) => _app.CurrentPage = PageId.Focus;

    private async void BtnReconnect_Click(object sender, RoutedEventArgs e)
    {
        await _app.ReconnectAsync();
        if (_app.Connection == ConnectionStatus.Connected)
        {
            await ShowPageAsync(_app.CurrentPage);
        }
    }

    private async void BtnQuitDaemon_Click(object sender, RoutedEventArgs e)
    {
        await _app.ShutdownDaemonAsync();
        Application.Current.Shutdown(0);
    }
}
