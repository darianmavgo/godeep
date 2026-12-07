using System.ComponentModel;
using System.Runtime.CompilerServices;
using System.Text;
using GoDeep.UI.Ipc;

namespace GoDeep.UI.Models;

public sealed class ShellSession : INotifyPropertyChanged, IAsyncDisposable
{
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
        }
        _historyIndex = _history.Count;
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
