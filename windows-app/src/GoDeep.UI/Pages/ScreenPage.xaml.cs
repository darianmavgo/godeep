using System.Diagnostics;
using System.IO;
using System.Net.Http;
using System.Text;
using System.Text.Json;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using GoDeep.UI.Bootstrap;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class ScreenPage : UserControl, IGoDeepPage
{
    private const string Viewer = "http://127.0.0.1:5645";

    private readonly AppModel _app;
    private readonly HttpClient _http = new() { Timeout = TimeSpan.FromSeconds(2) };
    private readonly DispatcherTimer _poll;
    private Process? _viewer;
    private int _polling;

    public event Action? AddressChanged;

    public ScreenPage(AppModel app)
    {
        _app = app;
        InitializeComponent();
        _poll = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(200) };
        _poll.Tick += async (_, _) => await PollFrameAsync();
    }

    public string GetAddress() => GoDeepAddress.PageUrl("screen");

    public Task OnNavigatedToAsync()
    {
        if (_app.Client is null)
        {
            TxtStatus.Text = "GoDeep is not connected. Connect still opens the remote screen.";
        }
        _poll.Start();
        AddressChanged?.Invoke();
        return Task.CompletedTask;
    }

    public void OnNavigatedFrom() => _poll.Stop();

    private async void BtnConnect_Click(object sender, System.Windows.RoutedEventArgs e)
    {
        string addr = TxtAddr.Text.Trim();
        if (addr.Length == 0 || addr.Contains('"'))
        {
            TxtStatus.Text = "Address is host:port";
            return;
        }
        try
        {
            if (_viewer is { HasExited: false })
            {
                _viewer.Kill(entireProcessTree: true);
                _viewer.Dispose();
                _viewer = null;
            }
            string exe = DaemonLauncher.LocateDaemonExecutable();
            var psi = new ProcessStartInfo
            {
                FileName = exe,
                Arguments = "gooutside " + addr + " view",
                UseShellExecute = false,
                CreateNoWindow = true,
            };
            psi.Environment["GOOUTSIDE_VIEW_NO_BROWSER"] = "1";
            _viewer = Process.Start(psi);
            TxtStatus.Text = "Connecting to " + addr + "…";
            _poll.Start();
            await Task.Delay(400);
            await PollFrameAsync();
        }
        catch (Exception ex)
        {
            TxtStatus.Text = ex.Message;
        }
    }

    private async Task PollFrameAsync()
    {
        if (Interlocked.Exchange(ref _polling, 1) == 1)
        {
            return;
        }
        try
        {
            byte[] bytes = await _http.GetByteArrayAsync(Viewer + "/frame.jpg");
            var img = new BitmapImage();
            using (var ms = new MemoryStream(bytes))
            {
                img.BeginInit();
                img.CacheOption = BitmapCacheOption.OnLoad;
                img.StreamSource = ms;
                img.EndInit();
            }
            img.Freeze();
            ImageScreen.Source = img;
            if (!TxtStatus.Text.StartsWith("click ", StringComparison.Ordinal))
            {
                TxtStatus.Text = img.PixelWidth + "×" + img.PixelHeight;
            }
        }
        catch (HttpRequestException)
        {
            // The viewer is not up yet, or the remote has not sent a frame.
        }
        catch (TaskCanceledException)
        {
        }
        finally
        {
            Interlocked.Exchange(ref _polling, 0);
        }
    }

    private async void ImageScreen_MouseLeftButtonUp(object sender, MouseButtonEventArgs e)
    {
        if (ImageScreen.Source is not BitmapSource src || src.PixelWidth <= 1 || ImageScreen.ActualWidth <= 0 || ImageScreen.ActualHeight <= 0)
        {
            return;
        }
        var p = e.GetPosition(ImageScreen);
        double x = p.X / ImageScreen.ActualWidth * src.PixelWidth;
        double y = p.Y / ImageScreen.ActualHeight * src.PixelHeight;
        try
        {
            using var body = new StringContent(JsonSerializer.Serialize(new { x, y }), Encoding.UTF8, "application/json");
            using var res = await _http.PostAsync(Viewer + "/click", body);
            TxtStatus.Text = res.IsSuccessStatusCode
                ? $"click {x:0},{y:0}"
                : "click failed: " + (int)res.StatusCode;
        }
        catch (Exception ex)
        {
            TxtStatus.Text = ex.Message;
        }
    }
}
