namespace GoDeep.UI.Controls;

/// <summary>
/// Manages borderless GoDeepView overlay windows in response to Go hostipc
/// ui.listen commands ("surface:open:<name>", "surface:close:<name>",
/// "surface:toggle:<name>"). Holds zero application logic or persistent state.
/// </summary>
public sealed class SurfaceManager
{
    private readonly AppModel _app;
    private readonly Dictionary<string, OverlayWindow> _windows = new(StringComparer.OrdinalIgnoreCase);

    public SurfaceManager(AppModel app)
    {
        _app = app;
    }

    public void HandleCommand(string command)
    {
        if (string.IsNullOrWhiteSpace(command) || !command.StartsWith("surface:", StringComparison.OrdinalIgnoreCase))
        {
            return;
        }
        string[] parts = command.Split(':', StringSplitOptions.RemoveEmptyEntries);
        if (parts.Length < 3) return;
        string op = parts[1].ToLowerInvariant();
        string name = parts[2].ToLowerInvariant();

        switch (op)
        {
            case "open":
                GetOrCreate(name).ShowAndFocus();
                break;
            case "close":
                if (_windows.TryGetValue(name, out var w))
                {
                    if (name == "bar")
                    {
                        w.Close();
                        _windows.Remove(name);
                    }
                    else
                    {
                        w.HideSurface();
                    }
                }
                break;
            case "toggle":
                if (_windows.TryGetValue(name, out var existing) && existing.IsVisible)
                {
                    existing.HideSurface();
                }
                else
                {
                    GetOrCreate(name).ShowAndFocus();
                }
                break;
        }
    }

    private OverlayWindow GetOrCreate(string name)
    {
        if (_windows.TryGetValue(name, out var existing))
        {
            return existing;
        }
        var win = new OverlayWindow(_app, name);
        win.Closed += (_, _) => _windows.Remove(name);
        _windows[name] = win;
        return win;
    }

    public void CloseAll()
    {
        foreach (var w in _windows.Values.ToList())
        {
            try { w.Close(); } catch { }
        }
        _windows.Clear();
    }
}
