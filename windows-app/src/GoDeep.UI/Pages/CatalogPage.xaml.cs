using System.Windows.Controls;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

public partial class CatalogPage : UserControl, IGoDeepPage
{
    private readonly AppModel _app;
    private readonly PageId _pageId;
    private readonly PageMeta _meta;

    public event Action? AddressChanged;

    public CatalogPage(AppModel app, PageId pageId)
    {
        _app = app;
        _pageId = pageId;
        _meta = PageCatalog.Meta(pageId);
        InitializeComponent();

        Grid.Title = _meta.Title;
        Grid.OnRefresh = async () =>
        {
            await _app.RefreshCatalogAsync();
            Populate();
        };
        Grid.ViewStateChanged += () => AddressChanged?.Invoke();

        if (pageId == PageId.Commands)
        {
            Grid.Note = "Double-click a command to run it in Command → Table";
            Grid.OnActivateRow = row =>
            {
                if (row.Length > 0 && !string.IsNullOrEmpty(row[0]))
                {
                    _app.RunCommandInTable(row[0]);
                }
            };
        }
        else if (pageId == PageId.Volumes)
        {
            Grid.Note = "Double-click a volume to browse it in Files";
            Grid.OnActivateRow = row =>
            {
                if (row.Length > 0 && !string.IsNullOrEmpty(row[0]))
                {
                    _app.OpenVolumeInFiles(row[0]);
                }
            };
        }

        _app.CatalogUpdated += () =>
        {
            if (IsVisible) Populate();
        };
    }

    public string GetAddress() => GoDeepAddress.PageUrl(_meta.Key, Grid.CurrentSort, Grid.FilterText);

    public Task OnNavigatedToAsync()
    {
        if (_app.PendingGridIntent is { } intent)
        {
            _app.PendingGridIntent = null;
            Grid.ApplyIntent(intent);
        }
        Populate();
        AddressChanged?.Invoke();
        return Task.CompletedTask;
    }

    public void OnNavigatedFrom() { }

    private void Populate()
    {
        var cat = _app.Catalog;
        if (cat is null) return;

        switch (_pageId)
        {
            case PageId.Commands:
                Grid.SetSource(
                    ["name", "category", "kind", "usage"],
                    (cat.Commands ?? []).Select(c => new[] { c.Name, c.Category, c.Kind, c.Usage }).ToList());
                break;

            case PageId.Devices:
                Grid.SetSource(
                    ["name", "compatible", "state", "pid", "restarts"],
                    (cat.Devices ?? []).Select(d => new[] { d.Name, d.Compatible, d.State, d.Pid.ToString(), d.Restarts.ToString() }).ToList());
                break;

            case PageId.Ports:
                Grid.SetSource(
                    ["name", "type", "calls", "servers"],
                    (cat.Ports ?? []).Select(p => new[] { p.Name, p.Type, p.Calls.ToString(), p.Servers.ToString() }).ToList());
                break;

            case PageId.Volumes:
                Grid.SetSource(
                    ["name", "type", "label", "writable"],
                    (cat.Volumes ?? []).Select(v => new[] { v.Name, v.Type, v.Label, v.Writable ? "true" : "false" }).ToList());
                break;

            case PageId.Features:
                Grid.SetSource(
                    ["name", "state", "help"],
                    (cat.Features ?? []).Select(f => new[] { f.Name, f.State, f.Help }).ToList());
                break;
        }
    }
}
