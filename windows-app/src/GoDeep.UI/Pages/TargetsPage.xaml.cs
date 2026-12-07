using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using GoDeep.UI.Controls;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class TargetsPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private static readonly JsonSerializerOptions PrettyJson = new() { WriteIndented = true };

    public event Action? AddressChanged;

    public TargetsPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = $"ui_targets · this app reads {UITargetResult.Current}";
        Grid.OnRefresh = LoadAsync;
        Grid.OnActivateRow = EditRow;
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();
    }

    public string GetAddress() => GoDeepAddress.PageUrl("targets", Grid.CurrentSort, Grid.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        await LoadAsync();
        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private async Task LoadAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        await _app.RefreshTargetAsync();
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var r = await c.CallAsync<SqlQueryResult>("sql.query", new SqlQueryParams
            {
                DbPath = "",
                Sql = "SELECT * FROM ui_targets ORDER BY field",
                Limit = 1000,
            });
            sw.Stop();
            var cols = r.Columns ?? [];
            var rows = (r.Rows ?? []).Select(row => row.ToArray()).ToList();
            Grid.SetSource(cols, rows, sw.ElapsedMilliseconds);
            Grid.Note = $"{r.RowCount} fields · ns ui.target · double-click edits";
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private async void EditRow(string[] row)
    {
        var c = _app.Client;
        if (c is null) return;
        int fi = Grid.GetColumnIndex("field");
        if (fi < 0 || fi >= row.Length) return;

        var obj = new SortedDictionary<string, string>(StringComparer.Ordinal);
        for (int i = 0; i < Grid.Columns.Count && i < row.Length; i++)
        {
            string col = Grid.Columns[i];
            if (col != "field" && col != "updated")
            {
                obj[col] = row[i];
            }
        }
        string json = JsonSerializer.Serialize(obj, PrettyJson);

        var dlg = new SettingEditorWindow("ui.target", row[fi], json)
        {
            Owner = Window.GetWindow(this),
        };
        if (dlg.ShowDialog() != true) return;

        try
        {
            await c.CallVoidAsync("settings.set", new SettingsMutateParams
            {
                Namespace = "ui.target",
                Key = dlg.KeyText,
                Value = dlg.ValueText,
            });
            await LoadAsync();
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }
}
