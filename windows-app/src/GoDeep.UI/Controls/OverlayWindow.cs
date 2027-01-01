using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Input;
using System.Windows.Interop;
using System.Windows.Media;

namespace GoDeep.UI.Controls;

/// <summary>
/// Thin, stateless native Win11 overlay window hosting one GoDeepView(viewName)
/// driven 100% by Go over hostipc (skill: one-app). Used for borderless shell
/// surfaces: "launcher" (Alt+Space), "bar" (Topbar/Dock), "cliphist" (Win+Shift+V),
/// and "quick" (Quick Settings &amp; Volume Mixer).
/// </summary>
public sealed class OverlayWindow : Window
{
    [DllImport("dwmapi.dll", PreserveSig = true)]
    private static extern int DwmSetWindowAttribute(nint hwnd, int attr, ref int attrValue, int attrSize);

    [DllImport("user32.dll", EntryPoint = "GetWindowLongPtrW")]
    private static extern nint GetWindowLongPtr(nint hWnd, int nIndex);

    [DllImport("user32.dll", EntryPoint = "SetWindowLongPtrW")]
    private static extern nint SetWindowLongPtr(nint hWnd, int nIndex, nint dwNewLong);

    private const int GWL_EXSTYLE = -20;
    private const long WS_EX_TOOLWINDOW = 0x00000080L;

    private readonly AppModel _app;
    private readonly string _viewName;
    private readonly bool _dismissOnDeactivate;
    private GoDeepView? _view;

    public string ViewName => _viewName;

    public OverlayWindow(AppModel app, string viewName)
    {
        _app = app;
        _viewName = viewName;
        _dismissOnDeactivate = viewName != "bar";

        Title = "GoDeepOverlay:" + viewName;
        WindowStyle = WindowStyle.None;
        ResizeMode = ResizeMode.NoResize;
        AllowsTransparency = true;
        Background = Brushes.Transparent;
        Topmost = true;
        ShowInTaskbar = false;

        PositionForSurface(viewName);

        SourceInitialized += OnSourceInitialized;
        Loaded += OnLoaded;
        Closed += OnClosed;
        PreviewKeyDown += OnPreviewKeyDown;
        if (_dismissOnDeactivate)
        {
            Deactivated += (_, _) => HideSurface();
        }
    }

    private void PositionForSurface(string view)
    {
        double screenW = SystemParameters.PrimaryScreenWidth;
        double screenH = SystemParameters.PrimaryScreenHeight;
        switch (view)
        {
            case "bar":
                Width = screenW;
                Height = 40;
                Left = 0;
                Top = 0;
                break;
            case "launcher":
                Width = 640;
                Height = 440;
                Left = (screenW - Width) / 2;
                Top = Math.Max(80, screenH * 0.16);
                break;
            case "cliphist":
                Width = 460;
                Height = 520;
                Left = Math.Max(20, screenW - Width - 24);
                Top = Math.Max(56, screenH - Height - 64);
                break;
            case "quick":
                Width = 420;
                Height = 370;
                Left = Math.Max(20, screenW - Width - 20);
                Top = 48;
                break;
            default:
                Width = 560;
                Height = 420;
                Left = (screenW - Width) / 2;
                Top = (screenH - Height) / 2;
                break;
        }
    }

    private void OnSourceInitialized(object? sender, EventArgs e)
    {
        nint hwnd = new WindowInteropHelper(this).Handle;
        if (hwnd == 0) return;

        // Keep overlay surfaces out of Alt+Tab.
        nint ex = GetWindowLongPtr(hwnd, GWL_EXSTYLE);
        SetWindowLongPtr(hwnd, GWL_EXSTYLE, (nint)(ex.ToInt64() | WS_EX_TOOLWINDOW));

        int dark = 1;
        _ = DwmSetWindowAttribute(hwnd, 20, ref dark, sizeof(int));
        int round = _viewName == "bar" ? 1 : 2; // DWMWCP_DONOTROUND (1) for bar, DWMWCP_ROUND (2) for flyouts
        _ = DwmSetWindowAttribute(hwnd, 33, ref round, sizeof(int));
    }

    private async void OnLoaded(object sender, RoutedEventArgs e)
    {
        if (_view is not null) return;
        _view = new GoDeepView(_app, _viewName);
        Content = _view;
        await _view.OpenAsync();
    }

    private void OnPreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Escape && _dismissOnDeactivate)
        {
            HideSurface();
            e.Handled = true;
        }
    }

    public void ShowAndFocus()
    {
        PositionForSurface(_viewName);
        if (!IsVisible)
        {
            Show();
        }
        Activate();
        Focus();
    }

    public void HideSurface()
    {
        if (IsVisible)
        {
            Hide();
        }
    }

    private async void OnClosed(object? sender, EventArgs e)
    {
        if (_view is not null)
        {
            await _view.CloseAsync();
            _view = null;
        }
    }
}
