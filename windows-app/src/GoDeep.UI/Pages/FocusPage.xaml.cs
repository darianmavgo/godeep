using System.Windows;
using System.Windows.Controls;
using GoDeep.UI.Controls;
using GoDeep.UI.Models;

namespace GoDeep.UI.Pages;

/// <summary>
/// The site blocker. Everything on it comes from godeep (ui.view "focus":
/// kernel/views/focus.xaml) and every click goes back as ui.input; what
/// Focus means, blocks and applies lives in godeep.
/// </summary>
public partial class FocusPage : UserControl, IGoDeepPage
{
    private readonly GoDeepView _view;

    public event Action? AddressChanged;

    public FocusPage(AppModel app)
    {
        InitializeComponent();
        _view = new GoDeepView(app, "focus");
        _view.ErrorChanged += () =>
        {
            TxtError.Text = _view.Error;
            TxtError.Visibility = _view.Error == "" ? Visibility.Collapsed : Visibility.Visible;
        };
        Host.Content = _view;
    }

    public string GetAddress() => GoDeepAddress.PageUrl("focus", null, null);

    public Task OnNavigatedToAsync()
    {
        _ = _view.OpenAsync();
        return Task.CompletedTask;
    }

    public void OnNavigatedFrom() => _ = _view.CloseAsync();
}
