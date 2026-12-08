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

    public void AppendOutput(string chunk)
    {
        string clean = TextTable.StripAnsi(chunk).Replace("\r\n", "\n", StringComparison.Ordinal);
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

    public void ClearOutput()
    {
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

    private static string HistoryFilePath()
    {
        string localApp = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
        return Path.Combine(localApp, "GoDeep", "shell_history.txt");
    }

    private static List<string> LoadSharedHistoryLocked()
    {
        if (_sharedHistory is not null)
        {
            return _sharedHistory;
        }
        var list = new List<string>();
        try
        {
            string path = HistoryFilePath();
            if (File.Exists(path))
            {
                foreach (string line in File.ReadLines(path, Encoding.UTF8))
                {
                    if (!string.IsNullOrWhiteSpace(line))
                    {
                        list.Add(line);
                    }
                }
                if (list.Count > MaxSharedHistory)
                {
                    list.RemoveRange(0, list.Count - MaxSharedHistory);
                }
            }
        }
        catch
        {
            // Ignore history read failures.
        }
        _sharedHistory = list;
        return _sharedHistory;
    }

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
            try
            {
                string path = HistoryFilePath();
                string? dir = Path.GetDirectoryName(path);
                if (!string.IsNullOrEmpty(dir))
                {
                    Directory.CreateDirectory(dir);
                }
                File.WriteAllLines(path, shared, new UTF8Encoding(false));
            }
            catch
            {
                // Ignore history write failures.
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
