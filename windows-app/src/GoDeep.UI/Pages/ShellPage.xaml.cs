using System.Collections.ObjectModel;
using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class ShellPage : UserControl, IGoDeepPage, IAsyncDisposable
{
    private readonly AppModel _app;
    private readonly ObservableCollection<ShellSession> _sessions = [];
    private int _nextNumber = 1;

    public event Action? AddressChanged;

    public ShellPage(AppModel app)
    {
        _app = app;
        InitializeComponent();
        LstTabs.ItemsSource = _sessions;
    }

    public string GetAddress() => GoDeepAddress.PageUrl("shell");

    public async Task OnNavigatedToAsync()
    {
        if (_sessions.Count == 0)
        {
            await OpenNewTabAsync();
        }
        TxtInput.Focus();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    public async ValueTask DisposeAsync()
    {
        foreach (var s in _sessions.ToArray())
        {
            await s.DisposeAsync();
        }
        _sessions.Clear();
    }

    private async Task OpenNewTabAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            var stream = await c.OpenStreamAsync("tty.open", new TtyOpenParams
            {
                Cols = 140,
                Rows = 48,
                Echo = false,
            });
            ResponseHeader rh = await stream.ResponseTask;
            int pid = rh.Result?.Deserialize<TtyOpenResult>()?.Pid ?? 0;

            var session = new ShellSession(_nextNumber++, stream, pid);
            session.PropertyChanged += (_, args) =>
            {
                if (args.PropertyName == nameof(ShellSession.OutputText))
                {
                    void UpdateTranscript()
                    {
                        if (ReferenceEquals(LstTabs.SelectedItem, session))
                        {
                            TxtTranscript.Text = session.OutputText;
                            TxtTranscript.ScrollToEnd();
                        }
                    }

                    if (Dispatcher.CheckAccess())
                    {
                        UpdateTranscript();
                    }
                    else
                    {
                        Dispatcher.BeginInvoke(UpdateTranscript);
                    }
                }
            };

            _sessions.Add(session);
            LstTabs.SelectedItem = session;
            TxtInput.Focus();

            _ = Task.Run(async () =>
            {
                try
                {
                    await foreach (byte[] chunk in stream.ReadDataAsync())
                    {
                        string text = Encoding.UTF8.GetString(chunk);
                        await Dispatcher.InvokeAsync(() => session.AppendOutput(text));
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
            TxtCompletions.Text = $"Failed to open shell: {ex.Message}";
        }
    }

    private void LstTabs_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (LstTabs.SelectedItem is ShellSession session)
        {
            TxtTranscript.Text = session.OutputText;
            TxtTranscript.ScrollToEnd();
        }
        TxtInput.Focus();
    }

    private async void BtnNewTab_Click(object sender, RoutedEventArgs e) => await OpenNewTabAsync();

    private async void BtnCloseTab_Click(object sender, RoutedEventArgs e)
    {
        if (LstTabs.SelectedItem is not ShellSession session) return;
        await session.DisposeAsync();
        _sessions.Remove(session);
        if (_sessions.Count > 0)
        {
            LstTabs.SelectedIndex = _sessions.Count - 1;
        }
        else
        {
            TxtTranscript.Clear();
        }
    }

    private void BtnClear_Click(object sender, RoutedEventArgs e)
    {
        if (LstTabs.SelectedItem is ShellSession session)
        {
            session.ClearOutput();
            TxtTranscript.Clear();
        }
        TxtInput.Focus();
    }

    private async void BtnCtrlC_Click(object sender, RoutedEventArgs e)
    {
        if (LstTabs.SelectedItem is ShellSession session)
        {
            await session.Stream.SendDataAsync(new byte[] { 0x03 });
        }
        TxtInput.Focus();
    }

    private void BtnAsTable_Click(object sender, RoutedEventArgs e)
    {
        if (LstTabs.SelectedItem is ShellSession session && !string.IsNullOrWhiteSpace(session.LastCommand))
        {
            _app.RunCommandInTable(session.LastCommand);
        }
    }

    private async void BtnSend_Click(object sender, RoutedEventArgs e)
    {
        await SendLineAsync();
        TxtInput.Focus();
    }

    private async void TxtInput_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (LstTabs.SelectedItem is not ShellSession session) return;

        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await SendLineAsync();
        }
        else if (e.Key == Key.C && Keyboard.Modifiers == ModifierKeys.Control && string.IsNullOrEmpty(TxtInput.SelectedText))
        {
            e.Handled = true;
            await session.Stream.SendDataAsync(new byte[] { 0x03 });
        }
        else if (e.Key == Key.L && Keyboard.Modifiers == ModifierKeys.Control)
        {
            e.Handled = true;
            session.ClearOutput();
            TxtTranscript.Clear();
        }
        else if (e.Key == Key.Up)
        {
            e.Handled = true;
            string? prev = session.RecallPrevious();
            if (prev is not null)
            {
                TxtInput.Text = prev;
                TxtInput.CaretIndex = TxtInput.Text.Length;
            }
        }
        else if (e.Key == Key.Down)
        {
            e.Handled = true;
            string? next = session.RecallNext();
            if (next is not null)
            {
                TxtInput.Text = next;
                TxtInput.CaretIndex = TxtInput.Text.Length;
            }
        }
        else if (e.Key == Key.Tab)
        {
            e.Handled = true;
            await CompleteAsync();
        }
    }

    private async Task SendLineAsync()
    {
        if (LstTabs.SelectedItem is not ShellSession session) return;
        string line = TxtInput.Text;
        TxtInput.Clear();
        TxtCompletions.Text = "";

        session.RecordHistory(line);
        session.AppendOutput($"{line}\n");
        await session.Stream.SendDataAsync(Encoding.UTF8.GetBytes(line + "\n"));
    }

    private async Task CompleteAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        string before = TxtInput.Text;
        try
        {
            var res = await c.CallAsync<CompleteResult>("tty.complete", new CompleteParams { Line = before });
            if (res.Candidates is null || res.Candidates.Count == 0)
            {
                TxtCompletions.Text = "(no completions)";
                return;
            }
            string prefix = res.Start <= before.Length ? before[..res.Start] : before;
            if (res.Candidates.Count == 1)
            {
                string suffix = res.Candidates[0].EndsWith('/') || res.Candidates[0].EndsWith(':') ? "" : " ";
                TxtInput.Text = prefix + res.Candidates[0] + suffix;
                TxtInput.CaretIndex = TxtInput.Text.Length;
                TxtCompletions.Text = "";
            }
            else
            {
                string common = res.Candidates[0];
                foreach (string cand in res.Candidates.Skip(1))
                {
                    while (common.Length > 0 && !cand.StartsWith(common, StringComparison.Ordinal))
                    {
                        common = common[..^1];
                    }
                }
                if (common.Length > 0)
                {
                    TxtInput.Text = prefix + common;
                    TxtInput.CaretIndex = TxtInput.Text.Length;
                }
                TxtCompletions.Text = "Completions: " + string.Join("   ", res.Candidates.Take(16));
            }
        }
        catch
        {
            // Ignore completion errors.
        }
    }
}
