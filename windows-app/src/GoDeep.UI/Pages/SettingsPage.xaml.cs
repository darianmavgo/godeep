using System.Windows;
using System.Windows.Controls;
using GoDeep.UI.Controls;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class SettingsPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private string? _selectedNs;

    public event Action? AddressChanged;

    public SettingsPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Settings";
        Grid.Note = "Double-click edits · Del deletes";
        Grid.OnRefresh = LoadItemsAsync;
        Grid.OnActivateRow = EditRow;
        Grid.OnDeleteRows = rows => _ = DeleteRowsAsync(rows);
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        var btnNew = new Button
        {
            Content = "+ New",
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(8, 3, 8, 3),
        };
        btnNew.Click += (_, _) => OpenEditor("", "", "");
        Grid.AddToolbarElement(btnNew);
    }

    public string GetAddress() => GoDeepAddress.PageUrl("settings", Grid.CurrentSort, Grid.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        await LoadNamespacesAsync();
        await LoadItemsAsync();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private async Task LoadNamespacesAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            var nss = await c.CallAsync<List<string>>("settings.namespaces") ?? [];
            LstNamespaces.ItemsSource = nss;
            if (_selectedNs is null || !nss.Contains(_selectedNs))
            {
                _selectedNs = nss.FirstOrDefault();
            }
            if (_selectedNs is not null)
            {
                LstNamespaces.SelectedItem = _selectedNs;
            }
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private async Task LoadItemsAsync()
    {
        var c = _app.Client;
        if (c is null || string.IsNullOrEmpty(_selectedNs)) return;
        Grid.Title = _selectedNs;
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var items = await c.CallAsync<List<SettingsItemDto>>("settings.list", new { @namespace = _selectedNs }) ?? [];
            sw.Stop();
            var rows = items.Select(it => new[] { it.Key, it.Value, it.Updated }).ToList();
            Grid.SetSource(["key", "value", "updated"], rows, sw.ElapsedMilliseconds);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private void EditRow(string[] row)
    {
        if (row.Length >= 2)
        {
            OpenEditor(row[0], row[1], row.Length > 2 ? row[2] : "");
        }
    }

    private async void OpenEditor(string key, string value, string updated)
    {
        var c = _app.Client;
        if (c is null || string.IsNullOrEmpty(_selectedNs)) return;

        var dlg = new SettingEditorWindow(_selectedNs, key, value, updated)
        {
            Owner = Window.GetWindow(this),
        };
        if (dlg.ShowDialog() != true) return;

        try
        {
            await c.CallVoidAsync("settings.set", new SettingsMutateParams
            {
                Namespace = _selectedNs,
                Key = dlg.KeyText,
                Value = dlg.ValueText,
            });
            await LoadNamespacesAsync();
            await LoadItemsAsync();
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private async Task DeleteRowsAsync(IReadOnlyList<string[]> rows)
    {
        var c = _app.Client;
        if (c is null || string.IsNullOrEmpty(_selectedNs) || rows.Count == 0) return;

        var res = MessageBox.Show(
            $"Delete {rows.Count} setting{(rows.Count == 1 ? "" : "s")} from {_selectedNs}?",
            "Confirm Delete",
            MessageBoxButton.YesNo,
            MessageBoxImage.Warning);
        if (res != MessageBoxResult.Yes) return;

        foreach (var r in rows)
        {
            if (r.Length == 0) continue;
            try
            {
                await c.CallVoidAsync("settings.delete", new SettingsMutateParams
                {
                    Namespace = _selectedNs,
                    Key = r[0],
                });
            }
            catch (Exception ex)
            {
                Grid.SetError(ex.Message);
            }
        }
        await LoadItemsAsync();
    }

    private async void LstNamespaces_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (LstNamespaces.SelectedItem is string ns && ns != _selectedNs)
        {
            _selectedNs = ns;
            await LoadItemsAsync();
        }
    }
}
