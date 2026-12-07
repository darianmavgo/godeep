using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Interop;

namespace GoDeep.UI.Controls;

public partial class SettingEditorWindow : Window
{
    [DllImport("dwmapi.dll", PreserveSig = true)]
    private static extern int DwmSetWindowAttribute(nint hwnd, int attr, ref int attrValue, int attrSize);

    public SettingEditorWindow(string ns, string key, string value, string updated = "")
    {
        InitializeComponent();
        TxtNamespace.Text = ns.ToUpperInvariant();
        TxtKey.Text = key;
        TxtValue.Text = value;
        TxtUpdated.Text = string.IsNullOrWhiteSpace(updated) ? "" : $"updated {updated}";
        BtnSave.IsEnabled = !string.IsNullOrWhiteSpace(key);
        Title = string.IsNullOrWhiteSpace(key) ? $"New Setting ({ns})" : $"Edit {ns}/{key}";
        SourceInitialized += (_, _) =>
        {
            nint hwnd = new WindowInteropHelper(this).Handle;
            if (hwnd != 0)
            {
                int dark = 1;
                _ = DwmSetWindowAttribute(hwnd, 20, ref dark, sizeof(int));
            }
        };
    }

    public string KeyText => TxtKey.Text.Trim();
    public string ValueText => TxtValue.Text;

    private void TxtKey_TextChanged(object sender, TextChangedEventArgs e) =>
        BtnSave.IsEnabled = !string.IsNullOrWhiteSpace(TxtKey.Text);

    private void BtnSave_Click(object sender, RoutedEventArgs e)
    {
        if (string.IsNullOrWhiteSpace(TxtKey.Text)) return;
        DialogResult = true;
    }

    private void BtnCancel_Click(object sender, RoutedEventArgs e) => DialogResult = false;

    private void Window_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Escape)
        {
            e.Handled = true;
            DialogResult = false;
        }
        else if (e.Key == Key.Enter && Keyboard.Modifiers == ModifierKeys.Control && BtnSave.IsEnabled)
        {
            e.Handled = true;
            DialogResult = true;
        }
    }
}
