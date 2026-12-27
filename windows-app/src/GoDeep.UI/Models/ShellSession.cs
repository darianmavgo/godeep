using System.ComponentModel;
using System.IO;
using System.Runtime.CompilerServices;
using System.Text;
using GoDeep.UI.Ipc;

namespace GoDeep.UI.Models;

public sealed class ShellSession : INotifyPropertyChanged, IAsyncDisposable
{
    private const int MaxSharedHistory = 500;
    private static readonly object SharedHistoryLock = new();
    private static List<string>? _sharedHistory;

    private readonly StringBuilder _buffer = new(8192);
    private readonly List<string> _history = [];
    private int _historyIndex = -1;
    private string _title;
    private string _outputText = "";
    private int _pid;
    private bool _exited;
    private string _lastCommand = "";

    public ShellSession(int number, IpcStreamHandle stream, int pid)
    {
        Number = number;
        Stream = stream;
        _pid = pid;
        _title = $"sh #{number} (pid {pid})";

        lock (SharedHistoryLock)
        {
            var shared = LoadSharedHistoryLocked();
            _history.AddRange(shared);
            _historyIndex = _history.Count;
        }
    }

    public int Number { get; }

    public IpcStreamHandle Stream { get; }

    public string LastCommand
    {
        get => _lastCommand;
        private set { _lastCommand = value; OnPropertyChanged(); }
    }

    public int Pid
    {
        get => _pid;
        set { _pid = value; OnPropertyChanged(); }
    }

    public string Title
    {
        get => _title;
        set { _title = value; OnPropertyChanged(); }
    }

    public string OutputText
    {
        get => _outputText;
        private set { _outputText = value; OnPropertyChanged(); }
    }

    public bool Exited
    {
        get => _exited;
        set
        {
            _exited = value;
            Title = value ? $"sh #{Number} (exited)" : $"sh #{Number} (pid {Pid})";
            OnPropertyChanged();
        }
    }

    private string _pendingAnsi = "";

    public void AppendOutput(string chunk)
    {
        if (string.IsNullOrEmpty(chunk))
        {
            return;
        }
        string combined = _pendingAnsi.Length > 0 ? _pendingAnsi + chunk : chunk;
        _pendingAnsi = "";

        int splitAt = FindIncompleteAnsiTail(combined);
        if (splitAt >= 0)
        {
            _pendingAnsi = combined[splitAt..];
            combined = combined[..splitAt];
        }

        string clean = TextTable.StripAnsi(combined).Replace("\r\n", "\n", StringComparison.Ordinal);
        foreach (char c in clean)
        {
            if (c == '\b')
            {
                if (_buffer.Length > 0 && _buffer[^1] != '\n')
                {
                    _buffer.Length--;
                }
            }
            else if (c == '\r')
            {
                continue;
            }
            else
            {
                _buffer.Append(c);
            }
        }

        if (_buffer.Length > 256_000)
        {
            _buffer.Remove(0, _buffer.Length - 200_000);
        }
        OutputText = _buffer.ToString();
    }

    /// <summary>
    /// Returns the index of an incomplete trailing ANSI escape sequence (CSI, OSC, or charset)
    /// that may complete in the next chunk, or -1 if the chunk ends cleanly.
    /// </summary>
    public static int FindIncompleteAnsiTail(string s)
    {
        int esc = s.LastIndexOf('\x1B');
        if (esc < 0)
        {
            return -1;
        }
        int rem = s.Length - esc;
        if (rem == 1)
        {
            return esc; // bare ESC at end
        }
        char next = s[esc + 1];
        if (next == '[')
        {
            // CSI ends at first byte in 0x40..0x7E ('@'..'~').
            for (int i = esc + 2; i < s.Length; i++)
            {
                char ch = s[i];
                if (ch >= '@' && ch <= '~')
                {
                    return -1;
                }
            }
            return rem <= 64 ? esc : -1;
        }
        if (next == ']')
        {
            // OSC ends at BEL (\x07) or ST (\x1B\\).
            for (int i = esc + 2; i < s.Length; i++)
            {
                if (s[i] == '\x07')
                {
                    return -1;
                }
                if (s[i] == '\x1B' && i + 1 < s.Length && s[i + 1] == '\\')
                {
                    return -1;
                }
            }
            return rem <= 256 ? esc : -1;
        }
        if (next is '(' or ')')
        {
            return rem < 3 ? esc : -1;
        }
        return -1;
    }

    public void ClearOutput()
    {
        _pendingAnsi = "";
        _buffer.Clear();
        OutputText = "";
    }

    public void RecordHistory(string line)
    {
        string trimmed = line.Trim();
        if (!string.IsNullOrEmpty(trimmed))
        {
            LastCommand = trimmed;
        }
        if (!string.IsNullOrWhiteSpace(line) && (_history.Count == 0 || _history[^1] != line))
        {
            _history.Add(line);
            AppendSharedHistory(line);
        }
        _historyIndex = _history.Count;
    }

    // Shared by this window's shell sessions, in memory only: a native UI
    // keeps nothing between launches (skill one-app).
    private static List<string> LoadSharedHistoryLocked() => _sharedHistory ??= new List<string>();

    private static void AppendSharedHistory(string line)
    {
        if (line.IndexOfAny(['\r', '\n']) >= 0)
        {
            return;
        }
        lock (SharedHistoryLock)
        {
            var shared = LoadSharedHistoryLocked();
            if (shared.Count > 0 && shared[^1] == line)
            {
                return;
            }
            shared.Add(line);
            if (shared.Count > MaxSharedHistory)
            {
                shared.RemoveRange(0, shared.Count - MaxSharedHistory);
            }
        }
    }

    public string? RecallPrevious()
    {
        if (_history.Count == 0)
        {
            return null;
        }
        if (_historyIndex > 0)
        {
            _historyIndex--;
        }
        return _history[_historyIndex];
    }

    public string? RecallNext()
    {
        if (_history.Count == 0)
        {
            return null;
        }
        if (_historyIndex < _history.Count - 1)
        {
            _historyIndex++;
            return _history[_historyIndex];
        }
        _historyIndex = _history.Count;
        return "";
    }

    public ValueTask DisposeAsync() => Stream.DisposeAsync();

    public event PropertyChangedEventHandler? PropertyChanged;

    private void OnPropertyChanged([CallerMemberName] string? prop = null) =>
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(prop));
}
