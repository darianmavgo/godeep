using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using GoDeep.UI.Ipc;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class FilesPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private readonly TextBox _txtPath;
    private readonly Button _btnVolumes;
    private VfsReadResult? _currentFile;
    private string? _savePath;

    public event Action? AddressChanged;

    public FilesPage(AppModel app)
    {
        _app = app;
        InitializeComponent();

        Grid.Title = "Files";
        Grid.OnRefresh = () => LoadDirAsync(_app.FilesPath);
        Grid.OnActivateRow = row => _ = ActivateEntryAsync(row);
        Grid.OnDeleteRows = rows => _ = DeleteRowsAsync(rows);

        var btnUp = new Button
        {
            Content = "↑",
            Style = (Style)FindResource("ToolIconButton"),
            Margin = new Thickness(0, 0, 4, 0),
            ToolTip = "Parent folder",
        };
        btnUp.Click += async (_, _) => await LoadDirAsync(ParentPath(_app.FilesPath));
        Grid.AddToolbarElement(btnUp);

        _btnVolumes = new Button
        {
            Content = "Volumes ▾",
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(8, 3, 8, 3),
            Margin = new Thickness(0, 0, 6, 0),
        };
        _btnVolumes.Click += BtnVolumes_Click;
        Grid.AddToolbarElement(_btnVolumes);

        _txtPath = new TextBox
        {
            Width = 230,
            FontFamily = (System.Windows.Media.FontFamily)FindResource("MonoFont"),
            FontSize = 11.5,
            Padding = new Thickness(6, 3, 6, 3),
            Margin = new Thickness(0, 0, 6, 0),
            ToolTip = "VOLUME:path (Enter opens)",
        };
        _txtPath.KeyDown += async (_, e) =>
        {
            if (e.Key == Key.Enter)
            {
                e.Handled = true;
                await LoadDirAsync(_txtPath.Text.Trim());
            }
        };
        Grid.AddToolbarElement(_txtPath);

        var btnNew = new Button
        {
            Content = "+ File",
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(7, 3, 7, 3),
            Margin = new Thickness(0, 0, 4, 0),
        };
        btnNew.Click += (_, _) => OpenNewFileEditor();
        Grid.AddToolbarElement(btnNew);

        var btnMkdir = new Button
        {
            Content = "+ Folder",
            Style = (Style)FindResource("SubtleButton"),
            Padding = new Thickness(7, 3, 7, 3),
        };
        btnMkdir.Click += async (_, _) => await MkdirAsync();
        Grid.AddToolbarElement(btnMkdir);
    }

    public string GetAddress() => GoDeepAddress.FolderUrl(_app.FilesPath);

    public async Task OnNavigatedToAsync()
    {
        if (Grid.CurrentSort is null)
        {
            Grid.ApplyIntent(new GridIntent(Sort: new SortSpec("is_dir", Descending: true)));
        }
        await LoadDirAsync(_app.FilesPath);
    }

    public void OnNavigatedFrom() { }

    private async Task LoadDirAsync(string path)
    {
        var c = _app.Client;
        if (c is null) return;
        var sw = System.Diagnostics.Stopwatch.StartNew();
        try
        {
            var entries = await c.CallAsync<List<VfsEntry>>("vfs.readdir", new VfsPathParams { Path = path }) ?? [];
            sw.Stop();
            _app.FilesPath = path;
            _txtPath.Text = path;

            var rows = entries.Select(e => new[]
            {
                e.Name,
                e.IsDir ? "true" : "false",
                e.IsDir ? "" : CellFormat.ByteSize(e.Size),
                e.Mode,
                e.ModTime,
                e.Path,
            }).ToList();

            Grid.SetSource(["name", "is_dir", "size", "mode", "mod_time", "path"], rows, sw.ElapsedMilliseconds);
            Grid.Note = path;
            AddressChanged?.Invoke();
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private async Task ActivateEntryAsync(string[] row)
    {
        if (row.Length < 6) return;
        bool isDir = row[1] == "true";
        string entryPath = row[5];
        if (isDir)
        {
            await LoadDirAsync(entryPath);
            return;
        }

        var c = _app.Client;
        if (c is null) return;
        try
        {
            var rf = await c.CallAsync<VfsReadResult>("vfs.read", new VfsPathParams { Path = entryPath });
            ShowPreview(rf);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private void ShowPreview(VfsReadResult rf)
    {
        _currentFile = rf;
        _savePath = rf.Writable && !rf.IsBinary ? rf.Path : null;

        TxtPreviewPath.Text = rf.Path + (rf.Writable ? "  [writable]" : "  [read-only]");
        TxtPreviewSize.Text = CellFormat.ByteSize(rf.Size);
        BadgeTruncated.Visibility = rf.Truncated ? Visibility.Visible : Visibility.Collapsed;

        string ext = Path.GetExtension(rf.Path).ToLowerInvariant();
        bool isSqlite = ext is ".db" or ".sqlite" or ".sqlite3";
        BtnOpenSql.Visibility = isSqlite ? Visibility.Visible : Visibility.Collapsed;

        bool tableDefault = ext is ".csv" or ".tsv" or ".json" or ".jsonl";
        ChkAsTable.IsChecked = tableDefault;

        if (rf.IsBinary)
        {
            TxtFileEditor.Text = $"[Binary file — {rf.Size:N0} bytes]";
            TxtFileEditor.IsReadOnly = true;
            BtnSaveFile.IsEnabled = false;
        }
        else
        {
            TxtFileEditor.Text = rf.Text;
            TxtFileEditor.IsReadOnly = !rf.Writable;
            BtnSaveFile.IsEnabled = rf.Writable;
        }

        UpdatePreviewMode();
        OpenPreviewPane();
    }

    private void OpenNewFileEditor()
    {
        string basePath = _app.FilesPath.EndsWith(':') ? _app.FilesPath : _app.FilesPath.TrimEnd('/') + "/";
        string newPath = basePath + "notes.txt";
        _currentFile = null;
        _savePath = newPath;
        TxtPreviewPath.Text = newPath + "  [new file]";
        TxtPreviewSize.Text = "0 B";
        BadgeTruncated.Visibility = Visibility.Collapsed;
        BtnOpenSql.Visibility = Visibility.Collapsed;
        ChkAsTable.IsChecked = false;
        TxtFileEditor.Clear();
        TxtFileEditor.IsReadOnly = false;
        BtnSaveFile.IsEnabled = true;
        UpdatePreviewMode();
        OpenPreviewPane();
        TxtFileEditor.Focus();
    }

    private void OpenPreviewPane()
    {
        if (RowPreview.Height.Value < 100)
        {
            RowGrid.Height = new GridLength(1, GridUnitType.Star);
            RowSplitter.Height = new GridLength(4);
            RowPreview.Height = new GridLength(240);
            RowPreview.MinHeight = 120;
        }
        SplitPreview.Visibility = Visibility.Visible;
        PanelPreview.Visibility = Visibility.Visible;
    }

    private void ClosePreviewPane()
    {
        _currentFile = null;
        _savePath = null;
        PanelPreview.Visibility = Visibility.Collapsed;
        SplitPreview.Visibility = Visibility.Collapsed;
        RowPreview.MinHeight = 0;
        RowPreview.Height = new GridLength(0);
        RowSplitter.Height = new GridLength(0);
    }

    private void UpdatePreviewMode()
    {
        bool asTable = ChkAsTable.IsChecked == true && _currentFile is { IsBinary: false };
        if (asTable && _currentFile is not null)
        {
            var parsed = TextTable.Parse(_currentFile.Text);
            GridPreview.Title = Path.GetFileName(_currentFile.Path);
            GridPreview.SetSource(parsed.Columns, parsed.Rows);
            GridPreview.Visibility = Visibility.Visible;
            TxtFileEditor.Visibility = Visibility.Collapsed;
        }
        else
        {
            GridPreview.Visibility = Visibility.Collapsed;
            TxtFileEditor.Visibility = Visibility.Visible;
        }
    }

    private async Task MkdirAsync()
    {
        var c = _app.Client;
        if (c is null) return;
        string basePath = _app.FilesPath.EndsWith(':') ? _app.FilesPath : _app.FilesPath.TrimEnd('/') + "/";
        try
        {
            await c.CallVoidAsync("vfs.mkdir", new VfsPathParams { Path = basePath + "new-folder" });
            await LoadDirAsync(_app.FilesPath);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private async Task DeleteRowsAsync(IReadOnlyList<string[]> rows)
    {
        var c = _app.Client;
        if (c is null || rows.Count == 0) return;

        var res = MessageBox.Show(
            $"Delete {rows.Count} item{(rows.Count == 1 ? "" : "s")}?",
            "Confirm Delete",
            MessageBoxButton.YesNo,
            MessageBoxImage.Warning);
        if (res != MessageBoxResult.Yes) return;

        foreach (var r in rows)
        {
            if (r.Length < 6) continue;
            try
            {
                await c.CallVoidAsync("vfs.remove", new VfsPathParams { Path = r[5] });
            }
            catch (Exception ex)
            {
                Grid.SetError(ex.Message);
            }
        }
        await LoadDirAsync(_app.FilesPath);
    }

    private void BtnVolumes_Click(object sender, RoutedEventArgs e)
    {
        var vols = _app.Catalog?.Volumes;
        if (vols is null || vols.Count == 0) return;
        var menu = new ContextMenu();
        foreach (var v in vols)
        {
            var item = new MenuItem { Header = $"{v.Name}:  {v.Type}{(v.Writable ? "" : " (read-only)")}" };
            item.Click += async (_, _) => await LoadDirAsync(v.Name + ":");
            menu.Items.Add(item);
        }
        menu.PlacementTarget = _btnVolumes;
        menu.IsOpen = true;
    }

    private async void BtnSaveFile_Click(object sender, RoutedEventArgs e)
    {
        var c = _app.Client;
        if (c is null || string.IsNullOrEmpty(_savePath)) return;
        try
        {
            await c.CallVoidAsync("vfs.write", new VfsWriteParams
            {
                Path = _savePath,
                Text = TxtFileEditor.Text,
            });
            await LoadDirAsync(_app.FilesPath);
        }
        catch (Exception ex)
        {
            Grid.SetError(ex.Message);
        }
    }

    private void BtnOpenSql_Click(object sender, RoutedEventArgs e)
    {
        if (_currentFile is not null)
        {
            _app.OpenDbInSql(_currentFile.Path);
        }
    }

    private void ChkAsTable_Changed(object sender, RoutedEventArgs e) => UpdatePreviewMode();

    private void BtnClosePreview_Click(object sender, RoutedEventArgs e) => ClosePreviewPane();

    private static string ParentPath(string raw)
    {
        string p = raw.Trim().TrimEnd('/');
        if (string.IsNullOrEmpty(p) || p.EndsWith(':'))
        {
            return "/";
        }
        int slash = p.LastIndexOf('/');
        if (slash >= 0) return p[..slash];
        int colon = p.IndexOf(':');
        if (colon >= 0) return p[..(colon + 1)];
        return "/";
    }
}
