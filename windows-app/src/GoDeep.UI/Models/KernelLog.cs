namespace GoDeep.UI.Models;

public sealed record KernelLogRow(int Seq, string TimeSeconds, string Subsystem, string Message)
{
    public string[] ToArray() => [Seq.ToString(), TimeSeconds, Subsystem, Message];
}

/// <summary>
/// Parses godeep's kernel log (klog) lines into structured rows:
/// <c>[    12.345] sshd: listening on :22</c> -> [seq, time_s, subsystem, message].
/// Mirrors mac-app's KernelLog.swift.
/// </summary>
public static class KernelLog
{
    public static readonly string[] Columns = ["seq", "time_s", "subsystem", "message"];

    public static KernelLogRow ParseStructured(string line, int seq)
    {
        string rest = TextTable.StripAnsi(line);
        string time = "";
        if (rest.StartsWith('['))
        {
            int close = rest.IndexOf(']');
            if (close > 0)
            {
                time = rest[1..close].Trim();
                rest = rest[(close + 1)..];
            }
        }

        string msg = rest.Trim();
        string sub = "";
        string body = msg;

        int colon = msg.IndexOf(": ", StringComparison.Ordinal);
        if (colon > 0)
        {
            string head = msg[..colon];
            if (head.Length <= 24 && !head.Contains(' '))
            {
                sub = head;
                body = msg[(colon + 2)..];
            }
        }

        return new KernelLogRow(seq, time, sub, body);
    }

    public static string[] ParseRow(string line, int seq) =>
        ParseStructured(line, seq).ToArray();

    public static IReadOnlyList<KernelLogRow> ParseAll(string text)
    {
        if (string.IsNullOrEmpty(text))
        {
            return [];
        }
        var rows = new List<KernelLogRow>();
        int seq = 1;
        foreach (string rawLine in text.Replace("\r\n", "\n", StringComparison.Ordinal).Split('\n'))
        {
            if (string.IsNullOrWhiteSpace(rawLine))
            {
                continue;
            }
            rows.Add(ParseStructured(rawLine, seq++));
        }
        return rows;
    }
}
