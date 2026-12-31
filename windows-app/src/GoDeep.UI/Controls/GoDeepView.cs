using System.ComponentModel;
using System.IO;
using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Markup;
using System.Xml;
using GoDeep.UI.Ipc;

namespace GoDeep.UI.Controls;

/// <summary>
/// Shows one of godeep's views (ui.view, pkg/uiview). godeep renders it as
/// XAML (xaml/template; Focus is kernel/views/focus.xaml) and sends it
/// whole once, then patches to elements by x:Name: a changed property is
/// set on the element in place, a changed part is parsed and swapped in.
/// What the person does goes back with ui.input by element name; godeep
/// decides what it means. This control knows nothing of any view.
/// </summary>
public sealed class GoDeepView : ContentControl
{
    private readonly AppModel _app;
    private readonly string _view;
    private IpcStreamHandle? _stream;
    private FrameworkElement? _root;
    private readonly HashSet<string> _sysEvents = new(StringComparer.OrdinalIgnoreCase);
    private Window? _attachedWindow;

    public GoDeepView(AppModel app, string view)
    {
        _app = app;
        _view = view;
        // Every Button, CheckBox or ToggleButton click inside the view,
        // Selector selection change, Slider value change, and Enter in a TextBox,
        // goes to godeep by the element's name.
        AddHandler(ButtonBase.ClickEvent, new RoutedEventHandler(OnClick));
        AddHandler(Selector.SelectionChangedEvent, new SelectionChangedEventHandler(OnSelectionChanged));
        AddHandler(RangeBase.ValueChangedEvent, new RoutedPropertyChangedEventHandler<double>(OnRangeChanged));
        AddHandler(KeyDownEvent, new System.Windows.Input.KeyEventHandler(OnKey));
        Loaded += OnLoaded;
        Unloaded += OnUnloaded;
    }

    private void OnLoaded(object sender, RoutedEventArgs e)
    {
        AttachWindow();
    }

    private void OnUnloaded(object sender, RoutedEventArgs e)
    {
        DetachWindow();
    }

    private void AttachWindow()
    {
        var win = Window.GetWindow(this);
        if (win is null || ReferenceEquals(win, _attachedWindow)) return;
        DetachWindow();
        _attachedWindow = win;
        win.SizeChanged += OnWindowSizeChanged;
        win.Activated += OnWindowActivated;
        win.Deactivated += OnWindowDeactivated;
        win.Closing += OnWindowClosing;
        win.PreviewKeyDown += OnWindowPreviewKeyDown;
    }

    private void DetachWindow()
    {
        if (_attachedWindow is null) return;
        _attachedWindow.SizeChanged -= OnWindowSizeChanged;
        _attachedWindow.Activated -= OnWindowActivated;
        _attachedWindow.Deactivated -= OnWindowDeactivated;
        _attachedWindow.Closing -= OnWindowClosing;
        _attachedWindow.PreviewKeyDown -= OnWindowPreviewKeyDown;
        _attachedWindow = null;
    }

    private void OnWindowPreviewKeyDown(object sender, System.Windows.Input.KeyEventArgs e)
    {
        if (e.Key == System.Windows.Input.Key.L &&
            System.Windows.Input.Keyboard.Modifiers == System.Windows.Input.ModifierKeys.Control &&
            _root is not null &&
            LogicalTreeHelper.FindLogicalNode(_root, "banquet_bar") is TextBox bar)
        {
            bar.Focus();
            System.Windows.Input.Keyboard.Focus(bar);
            bar.SelectAll();
            e.Handled = true;
        }
    }

    private void UpdateSysSubscriptions()
    {
        _sysEvents.Clear();
        if (_root?.Tag is string tag && tag.StartsWith("sys:", StringComparison.OrdinalIgnoreCase))
        {
            foreach (string part in tag[4..].Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
            {
                _sysEvents.Add(part);
            }
        }
        AttachWindow();
        if (_sysEvents.Contains("resize") && _attachedWindow is not null)
        {
            EmitSys("resize", JsonSerializer.Serialize(new { width = (int)_attachedWindow.ActualWidth, height = (int)_attachedWindow.ActualHeight }));
        }
        if (_sysEvents.Contains("theme"))
        {
            EmitSys("theme", "dark");
        }
    }

    private void EmitSys(string name, string value = "")
    {
        if (!_sysEvents.Contains(name)) return;
        _ = InputAsync("$sys", "sys." + name, value);
    }

    private void OnWindowSizeChanged(object sender, SizeChangedEventArgs e)
    {
        EmitSys("resize", JsonSerializer.Serialize(new { width = (int)e.NewSize.Width, height = (int)e.NewSize.Height }));
    }

    private void OnWindowActivated(object? sender, EventArgs e) => EmitSys("activate");
    private void OnWindowDeactivated(object? sender, EventArgs e) => EmitSys("deactivate");
    private void OnWindowClosing(object? sender, CancelEventArgs e) => EmitSys("closing");

    public string Error { get; private set; } = "";

    public event Action? ErrorChanged;

    public async Task OpenAsync()
    {
        await CloseAsync();
        if (_app.Client is not { } client) return;
        try
        {
            var stream = await client.OpenStreamAsync("ui.view", new { view = _view, format = "xaml" });
            _stream = stream;
            var header = await stream.ResponseTask;
            if (!header.Ok)
            {
                SetError(header.Error ?? "ui.view failed");
                return;
            }
            await foreach (byte[] chunk in stream.ReadDataAsync())
            {
                UIViewFrame? f = PbCodec.DecodeData<UIViewFrame>("UIViewFrame", chunk);
                if (f is null) continue;
                bool inStep = true;
                await Dispatcher.InvokeAsync(() => inStep = Apply(f));
                if (!inStep)
                {
                    _ = Dispatcher.InvokeAsync(OpenAsync); // start again from a whole document
                    return;
                }
            }
        }
        catch (Exception ex)
        {
            await Dispatcher.InvokeAsync(() => SetError(ex.Message));
        }
    }

    public async Task CloseAsync()
    {
        if (_stream is { } s)
        {
            _stream = null;
            await s.CancelAsync();
        }
    }

    private void SetError(string error)
    {
        if (error == Error) return;
        Error = error;
        ErrorChanged?.Invoke();
    }

    private const string Namespaces =
        " xmlns=\"http://schemas.microsoft.com/winfx/2006/xaml/presentation\" xmlns:x=\"http://schemas.microsoft.com/winfx/2006/xaml\"";

    // A replaced part is a fragment of the document: give its root the
    // document's namespaces.
    private static string WithNamespaces(string fragment)
    {
        int lt = fragment.IndexOf('<');
        if (lt < 0 || fragment.Contains("xmlns=")) return fragment;
        int end = lt + 1;
        while (end < fragment.Length && !char.IsWhiteSpace(fragment[end]) && fragment[end] != '>' && fragment[end] != '/') end++;
        return fragment[..end] + Namespaces + fragment[end..];
    }

    private static FrameworkElement Parse(string markup)
    {
        using var reader = XmlReader.Create(new StringReader(markup));
        return (FrameworkElement)XamlReader.Load(reader);
    }

    // Apply does one frame; false means the page is out of step with godeep.
    private bool Apply(UIViewFrame f)
    {
        if (!string.IsNullOrEmpty(f.Error))
        {
            SetError(f.Error);
            return true;
        }
        if (f.Full)
        {
            try
            {
                _root = Parse(f.Markup ?? "");
            }
            catch (Exception ex)
            {
                SetError(ex.Message);
                return true;
            }
            Content = _root;
            UpdateSysSubscriptions();
            SetError("");
            return true;
        }
        foreach (UIPatch p in f.Patches ?? [])
        {
            if (_root is null || Find(p.Id) is not FrameworkElement target) return false;
            switch (p.Op)
            {
                case "set":
                    if (!Set(target, p.Prop ?? "", p.Value ?? "")) return false;
                    break;
                case "replace":
                    if (!Replace(target, p.Markup ?? "")) return false;
                    break;
                default:
                    return false;
            }
        }
        return true;
    }

    private FrameworkElement? Find(string id) =>
        _root is null ? null : _root.Name == id ? _root : LogicalTreeHelper.FindLogicalNode(_root, id) as FrameworkElement;

    // Set writes one attribute the way XAML would: through the property's
    // type converter. "#text" is an element's text content.
    private static bool Set(FrameworkElement target, string prop, string value)
    {
        if (value.StartsWith("{}")) value = value[2..]; // a literal "{", escaped
        if (prop == "#text")
        {
            if (target is TextBlock tb) { tb.Text = value; return true; }
            if (target is ContentControl cc) { cc.Content = value; return true; }
            return false;
        }
        PropertyDescriptor? pd = TypeDescriptor.GetProperties(target)[prop];
        if (pd is null || pd.IsReadOnly) return false; // attached and unknown ones: reload
        try
        {
            object? v = pd.PropertyType == typeof(string) ? value : pd.Converter.ConvertFromInvariantString(value);
            pd.SetValue(target, v);
            return true;
        }
        catch
        {
            return false;
        }
    }

    // Replace swaps target for markup in its parent at the same place.
    private bool Replace(FrameworkElement target, string markup)
    {
        FrameworkElement made;
        try
        {
            made = Parse(WithNamespaces(markup));
        }
        catch
        {
            return false;
        }
        if (ReferenceEquals(target, _root))
        {
            _root = made;
            Content = made;
            return true;
        }
        switch (LogicalTreeHelper.GetParent(target))
        {
            case Panel panel:
                int i = panel.Children.IndexOf(target);
                panel.Children.RemoveAt(i);
                panel.Children.Insert(i, made);
                return true;
            case Decorator d:
                d.Child = made;
                return true;
            case ContentControl c:
                c.Content = made;
                return true;
        }
        return false;
    }

    // A click carries the view's named text boxes as {name: text}, so
    // godeep reads a form without a round trip.
    private string FormJson()
    {
        var form = new Dictionary<string, string>();
        void Walk(DependencyObject o)
        {
            if (o is TextBox t && !string.IsNullOrEmpty(t.Name)) form[t.Name] = t.Text;
            foreach (object c in LogicalTreeHelper.GetChildren(o))
                if (c is DependencyObject d) Walk(d);
        }
        if (_root is not null) Walk(_root);
        return JsonSerializer.Serialize(form);
    }

    private void OnClick(object sender, RoutedEventArgs e)
    {
        if (e.OriginalSource is not FrameworkElement el || string.IsNullOrEmpty(el.Name)) return;
        string value = el is ToggleButton tg ? (tg.IsChecked == true ? "true" : "false") : FormJson();
        _ = InputAsync(el.Name, "click", value);
    }

    private void OnSelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (e.OriginalSource is not Selector sel || string.IsNullOrEmpty(sel.Name)) return;
        string value = sel.SelectedItem?.ToString() ?? sel.SelectedIndex.ToString();
        _ = InputAsync(sel.Name, "select", value);
    }

    private void OnRangeChanged(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (e.OriginalSource is not RangeBase rb || string.IsNullOrEmpty(rb.Name)) return;
        _ = InputAsync(rb.Name, "change", e.NewValue.ToString(System.Globalization.CultureInfo.InvariantCulture));
    }

    private void OnKey(object sender, System.Windows.Input.KeyEventArgs e)
    {
        if (e.Key == System.Windows.Input.Key.Enter && e.OriginalSource is TextBox t && !string.IsNullOrEmpty(t.Name))
        {
            _ = InputAsync(t.Name, "submit", t.Text);
            e.Handled = true;
        }
    }

    private async Task InputAsync(string id, string ev, string value)
    {
        if (_app.Client is not { } client) return;
        try
        {
            // The note comes back in the view itself.
            await client.CallAsync<UIInputResult>("ui.input", new { view = _view, id, @event = ev, value });
            SetError("");
        }
        catch (Exception ex)
        {
            SetError(ex.Message);
        }
    }
}
