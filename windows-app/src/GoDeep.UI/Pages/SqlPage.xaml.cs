using System.Windows;
using System.Windows.Controls;
using System.Windows.Data;
using System.Windows.Input;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class SqlPage : UserControl, IGoDeepPage
{
    private const int PageSize = 5000;

    private sealed class TableListItem
    {
        public required SqlTableInfo Info { get; init; }
        public string Name => Info.Name;
        public string Group => Info.Kind == "view" ? "VIEWS" : "TABLES";
        public string ColCountText => (Info.Columns?.Count ?? 0).ToString();
    }

    private readonly AppModel _app;
    private readonly List<SqlTableInfo> _tables = [];
    private readonly List<string> _history = [];
    private readonly List<string[]> _browseRows = [];
    private readonly List<string> _browseCols = [];
    private readonly Button _btnLoadMore;
    private readonly Button _btnLoadAll;
    private int? _totalRows;
    private int _loadedRows;
    private bool _suppressSelection;

    public event Action? AddressChanged;

    public SqlPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        GridBrowse.Title = "Pick a table";
        GridBrowse.OnRefresh = () => BrowseTableAsync(reset: true);
        GridBrowse.ViewStateChanged += () => AddressChanged?.Invoke();

        _btnLoadMore = new Button { Content = "Load more", Style = (Style)FindResource("SubtleButton"), Padding = new Thickness(7, 2, 7, 2), Margin = new Thickness(0, 0, 4, 0), Visibility = Visibility.Collapsed };
        _btnLoadMore.Click += async (_, _) => await BrowseTableAsync(reset: false);
        GridBrowse.AddToolbarElement(_btnLoadMore);

        _btnLoadAll = new Button { Content = "Load all", Style = (Style)FindResource("SubtleButton"), Padding = new Thickness(7, 2, 7, 2), Visibility = Visibility.Collapsed };
        _btnLoadAll.Click += async (_, _) => await BrowseAllAsync();
        GridBrowse.AddToolbarElement(_btnLoadAll);

        GridResult.Title = "Result";
        GridSchema.Title = "Schema";
    }

    public string GetAddress() =>
        GoDeepAddress.DatabaseUrl(_app.SqlDbPath, _app.SqlTable, GridBrowse.CurrentSort, GridBrowse.FilterText);

    public async Task OnNavigatedToAsync()
    {
        if (!string.Equals(TxtDbPath.Text.Trim(), _app.SqlDbPath, StringComparison.Ordinal))
        {
            TxtDbPath.Text = _app.SqlDbPath;
        }

        string? desiredTable = _app.SqlTable;
        await LoadTablesAsync(desiredTable);

        if (!string.IsNullOrWhiteSpace(_app.PendingSql))
        {
            string sql = _app.PendingSql;
            _app.PendingSql = null;
            TabQuery.IsChecked = true;
            TxtQuery.Text = sql;
            await RunQueryAsync();
        }
        else if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            TabBrowse.IsChecked = true;
            GridBrowse.ApplyIntent(intent);
        }

        AddressChanged?.Invoke();
    }

    public void OnNavigatedFrom() { }

    private async Task LoadTablesAsync(string? preferTable = null)
    {
        var c = _app.Client;
        if (c is null) return;
        try
        {
            _app.SqlDbPath = TxtDbPath.Text.Trim();
            var list = await c.CallAsync<List<SqlTableInfo>>("sql.tables", new SqlTablesParams { DbPath = _app.SqlDbPath }) ?? [];
            _tables.Clear();
            _tables.AddRange(list);
            TxtTablesError.Visibility = Visibility.Collapsed;

            string? pick = preferTable;
            if (string.IsNullOrEmpty(pick) || !_tables.Any(t => t.Name == pick))
            {
                pick = _tables.FirstOrDefault(t => t.Name == "settings")?.Name
                    ?? _tables.FirstOrDefault()?.Name;
            }
            _app.SqlTable = pick;
            RebuildTableList();

            if (_app.SqlTable is not null)
            {
                await BrowseTableAsync(reset: true);
                FillSchema();
            }
        }
        catch (Exception ex)
        {
            TxtTablesError.Text = ex.Message;
            TxtTablesError.Visibility = Visibility.Visible;
        }
    }

    private void RebuildTableList()
    {
        string q = TxtTableSearch.Text.Trim();
        var items = _tables
            .Where(t => string.IsNullOrEmpty(q) || t.Name.Contains(q, StringComparison.OrdinalIgnoreCase))
            .Select(t => new TableListItem { Info = t })
            .ToList();

        var view = CollectionViewSource.GetDefaultView(items);
        view.GroupDescriptions.Clear();
        view.GroupDescriptions.Add(new PropertyGroupDescription(nameof(TableListItem.Group)));

        _suppressSelection = true;
        LstTables.ItemsSource = view;
        if (_app.SqlTable is not null)
        {
            LstTables.SelectedItem = items.FirstOrDefault(i => i.Name == _app.SqlTable);
        }
        _suppressSelection = false;
    }

    private static string QuoteIdent(string s) => "\"" + s.Replace("\"", "\"\"", StringComparison.Ordinal) + "\"";

    private async Task<SqlQueryResult> QueryAsync(string sql, int limit = PageSize)
    {
        var c = _app.Client ?? throw new InvalidOperationException("Not connected");
        return await c.CallAsync<SqlQueryResult>("sql.query", new SqlQueryParams
        {
            DbPath = _app.SqlDbPath,
            Sql = sql,
            Limit = limit,
        });
    }

    private async Task BrowseTableAsync(bool reset)
    {
        if (string.IsNullOrEmpty(_app.SqlTable) || _app.Client is null) return;
        string tbl = _app.SqlTable;
        GridBrowse.Title = tbl;
        try
        {
            if (reset)
            {
                var cnt = await QueryAsync($"SELECT count(*) FROM {QuoteIdent(tbl)}", 1);
                _totalRows = int.TryParse(cnt.Rows?.FirstOrDefault()?.FirstOrDefault(), out int n) ? n : null;
                _loadedRows = 0;
                _browseRows.Clear();
                _browseCols.Clear();
            }

            var sw = System.Diagnostics.Stopwatch.StartNew();
            var res = await QueryAsync($"SELECT * FROM {QuoteIdent(tbl)} LIMIT {PageSize} OFFSET {_loadedRows}", PageSize);
            sw.Stop();

            if (res.Columns is { Count: > 0 } && _browseCols.Count == 0)
            {
                _browseCols.AddRange(res.Columns);
            }
            if (res.Rows is not null)
            {
                foreach (var r in res.Rows)
                {
                    _browseRows.Add([.. r]);
                }
            }
            _loadedRows = _browseRows.Count;
            GridBrowse.SetSource(_browseCols, _browseRows, sw.ElapsedMilliseconds);
            GridBrowse.Note = _totalRows is int tot ? $"{_loadedRows} of {tot} loaded" : $"{_loadedRows} loaded";

            bool more = _totalRows is int t && _loadedRows < t;
            _btnLoadMore.Visibility = more ? Visibility.Visible : Visibility.Collapsed;
            _btnLoadAll.Visibility = more ? Visibility.Visible : Visibility.Collapsed;
            if (more && _totalRows is int tot2)
            {
                _btnLoadMore.Content = $"Load {Math.Min(PageSize, tot2 - _loadedRows)} more";
                _btnLoadAll.Content = $"Load all {tot2}";
            }
        }
        catch (Exception ex)
        {
            GridBrowse.SetError(ex.Message);
        }
    }

    private async Task BrowseAllAsync()
    {
        while (_totalRows is int t && _loadedRows < t)
        {
            int before = _loadedRows;
            await BrowseTableAsync(reset: false);
            if (_loadedRows == before) break;
        }
    }

    private void FillSchema()
    {
        var tbl = _tables.FirstOrDefault(t => t.Name == _app.SqlTable);
        if (tbl is null) return;
        GridSchema.Title = $"Schema · {tbl.Name}";
        var rows = (tbl.Columns ?? []).Select(c => new[]
        {
            c.Name,
            c.Type,
            c.NotNull ? "true" : "false",
            c.PrimaryKey ? "true" : "false",
        }).ToList();
        GridSchema.SetSource(["name", "type", "not_null", "primary_key"], rows);
    }

    private async Task RunQueryAsync()
    {
        string sql = TxtQuery.Text.Trim();
        if (string.IsNullOrEmpty(sql) || _app.Client is null) return;

        _history.Remove(sql);
        _history.Insert(0, sql);
        if (_history.Count > 30) _history.RemoveRange(30, _history.Count - 30);

        try
        {
            var r = await QueryAsync(sql, PageSize);
            var cols = r.Columns ?? [];
            var rows = (r.Rows ?? []).Select(row => row.ToArray()).ToList();
            GridResult.SetSource(cols, rows, r.ElapsedMs);
            GridResult.Note = r.Truncated ? $"truncated at {r.RowCount} rows" : $"{r.RowCount} row(s)";
        }
        catch (Exception ex)
        {
            GridResult.SetError(ex.Message);
        }
    }

    private async void TxtDbPath_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter)
        {
            e.Handled = true;
            await LoadTablesAsync();
            AddressChanged?.Invoke();
        }
    }

    private async void BtnReloadTables_Click(object sender, RoutedEventArgs e)
    {
        await LoadTablesAsync(_app.SqlTable);
        AddressChanged?.Invoke();
    }

    private void TxtTableSearch_TextChanged(object sender, TextChangedEventArgs e) => RebuildTableList();

    private async void LstTables_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_suppressSelection || LstTables.SelectedItem is not TableListItem item) return;
        _app.SqlTable = item.Name;
        FillSchema();
        await BrowseTableAsync(reset: true);
        AddressChanged?.Invoke();
    }

    private void SqlTab_Checked(object sender, RoutedEventArgs e)
    {
        if (!IsLoaded) return;
        GridBrowse.Visibility = TabBrowse.IsChecked == true ? Visibility.Visible : Visibility.Collapsed;
        PanelQuery.Visibility = TabQuery.IsChecked == true ? Visibility.Visible : Visibility.Collapsed;
        GridSchema.Visibility = TabSchema.IsChecked == true ? Visibility.Visible : Visibility.Collapsed;
    }

    private async void BtnRunSql_Click(object sender, RoutedEventArgs e) => await RunQueryAsync();

    private async void TxtQuery_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter && Keyboard.Modifiers == ModifierKeys.Control)
        {
            e.Handled = true;
            await RunQueryAsync();
        }
    }

    private void BtnSqlHistory_Click(object sender, RoutedEventArgs e)
    {
        if (_history.Count == 0) return;
        var menu = new ContextMenu();
        foreach (string h in _history)
        {
            string label = h.Length > 80 ? h[..77] + "..." : h;
            var item = new MenuItem { Header = label };
            item.Click += (_, _) => TxtQuery.Text = h;
            menu.Items.Add(item);
        }
        menu.PlacementTarget = BtnSqlHistory;
        menu.IsOpen = true;
    }

    private void BtnSqlSnippets_Click(object sender, RoutedEventArgs e)
    {
        var menu = new ContextMenu();
        void AddSnippet(string title, string sql)
        {
            var it = new MenuItem { Header = title };
            it.Click += (_, _) => TxtQuery.Text = sql;
            menu.Items.Add(it);
        }
        AddSnippet("Settings by namespace", "SELECT ns, count(*) AS keys, max(updated) AS last_updated FROM settings GROUP BY ns ORDER BY keys DESC");
        AddSnippet("Schema objects", "SELECT name, type FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name");
        if (!string.IsNullOrEmpty(_app.SqlTable))
        {
            AddSnippet($"SELECT * FROM {_app.SqlTable}", $"SELECT * FROM {QuoteIdent(_app.SqlTable)} LIMIT 1000");
        }
        menu.PlacementTarget = BtnSqlSnippets;
        menu.IsOpen = true;
    }
}
