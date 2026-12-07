using System.ComponentModel;
using System.Globalization;
using System.Text;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Data;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Threading;
using GoDeep.UI.Models;

namespace GoDeep.UI.Controls;

public sealed class TableRow
{
    public TableRow(int rowNumber, string[] cells)
    {
        RowNumber = rowNumber;
        Cells = cells;
    }

    public int RowNumber { get; }
    public string[] Cells { get; }

    public string this[int index] => index >= 0 && index < Cells.Length ? Cells[index] : "";
}

/// <summary>
/// Reusable sortable, filterable DataGrid chrome with row count pill, timing
/// badge, TSV copy, optional auto-refresh timer, and status footer.
/// Mirrors mac-app's TableBrowser.swift.
/// </summary>
public partial class TableBrowser : UserControl
{
    private readonly List<string> _columns = [];
    private readonly List<string[]> _sourceRows = [];
    private readonly List<TableRow> _viewRows = [];
    private readonly DispatcherTimer _autoTimer = new();
    private Func<Task>? _onRefresh;
    private int _autoRefreshSeconds;
    private SortSpec? _sort;
    private string _note = "";
    private string _error = "";

    public TableBrowser()
    {
        InitializeComponent();
        _autoTimer.Tick += async (_, _) =>
        {
            if (IsVisible && _onRefresh is not null)
            {
                await _onRefresh();
            }
        };
    }

    public string Title
    {
        get => TxtTitle.Text;
        set => TxtTitle.Text = value;
    }

    public string Note
    {
        get => _note;
        set
        {
            _note = value;
            TxtNote.Text = value;
        }
    }

    public string FilterText
    {
        get => TxtFilter.Text;
        set => TxtFilter.Text = value;
    }

    public SortSpec? CurrentSort => _sort;

    public IReadOnlyList<string> Columns => _columns;

    public Func<Task>? OnRefresh
    {
        get => _onRefresh;
        set
        {
            _onRefresh = value;
            BtnRefresh.Visibility = value is not null ? Visibility.Visible : Visibility.Collapsed;
            UpdateAutoTimerState();
        }
    }

    public int AutoRefreshSeconds
    {
        get => _autoRefreshSeconds;
        set
        {
            _autoRefreshSeconds = value;
            if (value > 0)
            {
                _autoTimer.Interval = TimeSpan.FromSeconds(value);
                ChkAutoRefresh.Visibility = Visibility.Visible;
                ChkAutoRefresh.Content = $"{value}s";
                ChkAutoRefresh.IsChecked = true;
            }
            else
            {
                ChkAutoRefresh.Visibility = Visibility.Collapsed;
                _autoTimer.Stop();
            }
            UpdateAutoTimerState();
        }
    }

    public Action<string[]>? OnActivateRow { get; set; }
    public Action<IReadOnlyList<string[]>>? OnDeleteRows { get; set; }
    public event Action? ViewStateChanged;

    public void AddToolbarElement(UIElement element) => ExtraToolbar.Children.Add(element);

    public int GetColumnIndex(string name) =>
        _columns.FindIndex(c => c.Equals(name, StringComparison.OrdinalIgnoreCase));

    public IReadOnlyList<string[]> SelectedRows =>
        Grid.SelectedItems.OfType<TableRow>().Select(r => r.Cells).ToList();

    public void StartAutoRefresh() => UpdateAutoTimerState();

    public void StopAutoRefresh() => _autoTimer.Stop();

    private void UpdateAutoTimerState()
    {
        if (_autoRefreshSeconds > 0 && _onRefresh is not null && ChkAutoRefresh.IsChecked == true)
        {
            _autoTimer.Start();
        }
        else
        {
            _autoTimer.Stop();
        }
    }

    public void SetSource(IReadOnlyList<string> columns, IReadOnlyList<string[]> rows, long? elapsedMs = null)
    {
        _error = "";
        TxtError.Visibility = Visibility.Collapsed;
        TxtNote.Visibility = Visibility.Visible;

        bool schemaChanged = !_columns.SequenceEqual(columns, StringComparer.Ordinal);
        _columns.Clear();
        _columns.AddRange(columns);

        _sourceRows.Clear();
        _sourceRows.AddRange(rows);

        if (schemaChanged)
        {
            RebuildColumns();
        }

        UpdateTimingBadge(elapsedMs);
        RebuildView();
    }

    public void SetError(string message)
    {
        _error = message;
        TxtError.Text = message;
        TxtError.Visibility = Visibility.Visible;
        TxtNote.Visibility = Visibility.Collapsed;
    }

    public void ApplyIntent(GridIntent intent)
    {
        if (!string.Equals(TxtFilter.Text, intent.Filter, StringComparison.Ordinal))
        {
            TxtFilter.Text = intent.Filter;
        }
        _sort = intent.Sort;
        RebuildView();
        UpdateSortGlyphs();
    }

    private void RebuildColumns()
    {
        Grid.Columns.Clear();
        if (_columns.Count == 0)
        {
            return;
        }

        Grid.Columns.Add(new DataGridTextColumn
        {
            Header = "#",
            Binding = new Binding(nameof(TableRow.RowNumber)),
            Width = 44,
            CanUserSort = false,
            Foreground = (Brush)FindResource("TextMutedBrush"),
        });

        for (int i = 0; i < _columns.Count; i++)
        {
            var col = new DataGridTextColumn
            {
                Header = _columns[i],
                Binding = new Binding($"[{i}]") { Mode = BindingMode.OneWay },
                SortMemberPath = _columns[i],
                Width = i == _columns.Count - 1
                    ? new DataGridLength(1, DataGridLengthUnitType.Star)
                    : DataGridLength.Auto,
                MaxWidth = 460,
            };
            Grid.Columns.Add(col);
        }
        UpdateSortGlyphs();
    }

    private void RebuildView()
    {
        string? selectedFirst = (Grid.SelectedItem as TableRow)?.Cells.FirstOrDefault();

        IEnumerable<string[]> filtered = _sourceRows;
        string q = TxtFilter.Text.Trim();
        if (!string.IsNullOrEmpty(q))
        {
            filtered = filtered.Where(r => MatchesFilter(r, q));
        }

        var list = filtered.ToList();
        if (_sort is not null)
        {
            int colIdx = GetColumnIndex(_sort.Column);
            if (colIdx >= 0)
            {
                list.Sort((a, b) =>
                {
                    string sa = colIdx < a.Length ? a[colIdx] : "";
                    string sb = colIdx < b.Length ? b[colIdx] : "";
                    int cmp = CompareSmart(sa, sb);
                    return _sort.Descending ? -cmp : cmp;
                });
            }
        }

        _viewRows.Clear();
        for (int i = 0; i < list.Count; i++)
        {
            _viewRows.Add(new TableRow(i + 1, list[i]));
        }

        Grid.ItemsSource = null;
        Grid.ItemsSource = _viewRows;

        PillRows.Text = list.Count == _sourceRows.Count
            ? $"{_sourceRows.Count} rows"
            : $"{list.Count} / {_sourceRows.Count}";

        if (selectedFirst is not null)
        {
            var match = _viewRows.FirstOrDefault(r => r.Cells.Length > 0 && r.Cells[0] == selectedFirst);
            if (match is not null)
            {
                Grid.SelectedItem = match;
            }
        }
        UpdateSelectionLabel();
    }

    private void UpdateSortGlyphs()
    {
        foreach (var col in Grid.Columns.OfType<DataGridTextColumn>())
        {
            if (_sort is not null && string.Equals(col.SortMemberPath, _sort.Column, StringComparison.OrdinalIgnoreCase))
            {
                col.SortDirection = _sort.Descending ? ListSortDirection.Descending : ListSortDirection.Ascending;
            }
            else
            {
                col.SortDirection = null;
            }
        }
    }

    private void UpdateTimingBadge(long? elapsedMs)
    {
        if (elapsedMs is null)
        {
            BadgeTiming.Visibility = Visibility.Collapsed;
            return;
        }
        long ms = elapsedMs.Value;
        BadgeTiming.Visibility = Visibility.Visible;
        TxtTiming.Text = ms < 1000 ? $"{ms} ms" : string.Create(CultureInfo.InvariantCulture, $"{ms / 1000.0:F2} s");
        bool fast = ms < 250;
        BadgeTiming.Background = new SolidColorBrush(Color.FromArgb(40, fast ? (byte)0x34 : (byte)0xF2, fast ? (byte)0xA8 : (byte)0x99, fast ? (byte)0x53 : (byte)0x00));
        TxtTiming.Foreground = (Brush)FindResource(fast ? "AccentGreenBrush" : "AccentAmberBrush");
    }

    private void Grid_Sorting(object sender, DataGridSortingEventArgs e)
    {
        e.Handled = true;
        string colName = e.Column.SortMemberPath;
        if (string.IsNullOrEmpty(colName))
        {
            return;
        }
        bool desc = _sort is not null && _sort.Column.Equals(colName, StringComparison.OrdinalIgnoreCase) && !_sort.Descending;
        _sort = new SortSpec(colName, desc);
        RebuildView();
        UpdateSortGlyphs();
        ViewStateChanged?.Invoke();
    }

    private void TxtFilter_TextChanged(object sender, TextChangedEventArgs e)
    {
        RebuildView();
        ViewStateChanged?.Invoke();
    }

    private void Grid_MouseDoubleClick(object sender, MouseButtonEventArgs e)
    {
        if (Grid.SelectedItem is TableRow row)
        {
            OnActivateRow?.Invoke(row.Cells);
        }
    }

    private void Grid_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter && Grid.SelectedItem is TableRow row)
        {
            e.Handled = true;
            OnActivateRow?.Invoke(row.Cells);
        }
        else if (e.Key == Key.Delete && OnDeleteRows is not null && Grid.SelectedItems.Count > 0)
        {
            e.Handled = true;
            OnDeleteRows(SelectedRows);
        }
        else if (e.Key == Key.C && Keyboard.Modifiers == ModifierKeys.Control && Grid.SelectedItems.Count > 0)
        {
            e.Handled = true;
            CopyRowsToClipboard(SelectedRows);
        }
    }

    private void Grid_SelectionChanged(object sender, SelectionChangedEventArgs e) => UpdateSelectionLabel();

    private void UpdateSelectionLabel()
    {
        int n = Grid.SelectedItems.Count;
        TxtSelCount.Text = n > 0 ? $"{n} selected" : "";
    }

    private void BtnCopy_Click(object sender, RoutedEventArgs e)
    {
        var rows = Grid.SelectedItems.Count > 0
            ? SelectedRows
            : _viewRows.Select(r => r.Cells).ToList();
        CopyRowsToClipboard(rows);
    }

    private void CopyRowsToClipboard(IReadOnlyList<string[]> rows)
    {
        var sb = new StringBuilder();
        sb.AppendLine(string.Join("\t", _columns));
        foreach (var r in rows)
        {
            sb.AppendLine(string.Join("\t", r));
        }
        Clipboard.SetText(sb.ToString());
    }

    private async void BtnRefresh_Click(object sender, RoutedEventArgs e)
    {
        if (_onRefresh is not null)
        {
            await _onRefresh();
        }
    }

    private void ChkAutoRefresh_Changed(object sender, RoutedEventArgs e) => UpdateAutoTimerState();

    // ==================== FILTER & COMPARE ====================

    private bool MatchesFilter(string[] row, string query)
    {
        foreach (string orGroup in query.Split('|', StringSplitOptions.RemoveEmptyEntries))
        {
            var terms = orGroup.Split(' ', StringSplitOptions.RemoveEmptyEntries);
            if (terms.Length > 0 && terms.All(t => MatchesTerm(row, t)))
            {
                return true;
            }
        }
        return false;
    }

    private bool MatchesTerm(string[] row, string term)
    {
        bool negate = term.StartsWith('-') && term.Length > 1;
        string raw = negate ? term[1..] : term;

        bool hit;
        if (TryEvalColumnTerm(row, raw, out bool colResult))
        {
            hit = colResult;
        }
        else
        {
            hit = row.Any(c => c.Contains(raw, StringComparison.OrdinalIgnoreCase));
        }
        return negate ? !hit : hit;
    }

    private bool TryEvalColumnTerm(string[] row, string raw, out bool result)
    {
        result = false;
        foreach (string op in new[] { "!=", ">=", "<=", ">", "<", "=", ":" })
        {
            int idx = raw.IndexOf(op, StringComparison.Ordinal);
            if (idx <= 0) continue;

            string colPart = raw[..idx];
            string valPart = raw[(idx + op.Length)..];
            int colIdx = _columns.FindIndex(c => c.Equals(colPart, StringComparison.OrdinalIgnoreCase));
            if (colIdx < 0)
            {
                colIdx = _columns.FindIndex(c => c.StartsWith(colPart, StringComparison.OrdinalIgnoreCase));
            }
            if (colIdx < 0) return false;

            string cell = colIdx < row.Length ? row[colIdx] : "";
            result = op switch
            {
                ":" => string.IsNullOrEmpty(valPart)
                    ? string.IsNullOrWhiteSpace(cell)
                    : cell.Contains(valPart, StringComparison.OrdinalIgnoreCase),
                "=" => cell.Equals(valPart, StringComparison.OrdinalIgnoreCase),
                "!=" => !cell.Equals(valPart, StringComparison.OrdinalIgnoreCase),
                ">" => CompareSmart(cell, valPart) > 0,
                "<" => CompareSmart(cell, valPart) < 0,
                ">=" => CompareSmart(cell, valPart) >= 0,
                "<=" => CompareSmart(cell, valPart) <= 0,
                _ => false,
            };
            return true;
        }
        return false;
    }

    private static int CompareSmart(string a, string b)
    {
        if (double.TryParse(a, NumberStyles.Float, CultureInfo.InvariantCulture, out double da) &&
            double.TryParse(b, NumberStyles.Float, CultureInfo.InvariantCulture, out double db))
        {
            return da.CompareTo(db);
        }
        return string.Compare(a, b, StringComparison.OrdinalIgnoreCase);
    }
}
