using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Interop;
using GoDeep.UI.Controls;
using GoDeep.UI.Models;

namespace GoDeep.UI;

/// <summary>
/// Empty native UI container: connects to godeep over hostipc and mounts
/// a single GoDeepView("app"). All UI layout, widgets, navigation, and
/// event handling live in Go.
/// </summary>
public partial class MainWindow : Window
{
    [DllImport("dwmapi.dll", PreserveSig = true)]
    private static extern int DwmSetWindowAttribute(nint hwnd, int attr, ref int attrValue, int attrSize);

    private readonly AppModel _app = new();
    private readonly SurfaceManager _surfaces;
    private GoDeepView? _rootView;

    public MainWindow(string? initialPage = null, string? initialAddress = null)
    {
        InitializeComponent();
        _surfaces = new SurfaceManager(_app);
        _app.SurfaceCommandRequested += cmd => _surfaces.HandleCommand(cmd);
        _app.ActivateWindowRequested += _ =>
        {
            if (WindowState == WindowState.Minimized) WindowState = WindowState.Normal;
            Activate();
        };
        SourceInitialized += OnSourceInitialized;
        Loaded += OnWindowLoaded;
        Closed += OnWindowClosed;
        StateChanged += OnWindowStateChanged;
        UpdateWindowChromeState();
    }

    private void OnWindowStateChanged(object? sender, EventArgs e) => UpdateWindowChromeState();

    private void UpdateWindowChromeState()
    {
        bool max = WindowState == WindowState.Maximized;
        RootBorder.Padding = max ? new Thickness(7) : new Thickness(0);
        BtnMaxRestore.Content = max ? "\uE923" : "\uE922";
        BtnMaxRestore.ToolTip = max ? "Restore" : "Maximize";
    }

    private void OnMinimizeClick(object sender, RoutedEventArgs e) => WindowState = WindowState.Minimized;

    private void OnMaxRestoreClick(object sender, RoutedEventArgs e) =>
        WindowState = WindowState == WindowState.Maximized ? WindowState.Normal : WindowState.Maximized;

    private void OnCloseClick(object sender, RoutedEventArgs e) => Close();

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
        if (_app.Connection != ConnectionStatus.Connected)
        {
            TxtStatus.Text = "Could not connect to godeep.";
            return;
        }

        _rootView = new GoDeepView(_app, "app");
        _rootView.ErrorChanged += () =>
        {
            if (!string.IsNullOrEmpty(_rootView.Error))
            {
                Title = "GoDeep — " + _rootView.Error;
            }
        };
        Host.Children.Clear();
        Host.Children.Add(_rootView);
        await _rootView.OpenAsync();
    }

    private async void OnWindowClosed(object? sender, EventArgs e)
    {
        _surfaces.CloseAll();
        if (_rootView is not null)
        {
            await _rootView.CloseAsync();
        }
        await _app.DisposeAsync();
    }
}
