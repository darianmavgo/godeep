using System.Globalization;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

namespace GoDeep.UI.Models;

public enum TableShape
{
    Json,
    Tsv,
    Csv,
    KeyValue,
    Columns,
    Fields,
    Lines,
}

public sealed record ParsedTable(IReadOnlyList<string> Columns, IReadOnlyList<string[]> Rows, TableShape Shape);

/// <summary>
/// Parses command or text output into a structured table (JSON, JSONL, TSV,
/// CSV, key/value, aligned columns under a header, whitespace fields, or lines).
/// Mirrors mac-app's TextTable.swift.
/// </summary>
public static partial class TextTable
{
    [GeneratedRegex(@"\x1B\[[0-?]*[ -/]*[@-~]|\x1B\][^\x07\x1B]*(?:\x07|\x1B\\)|\x1B[()][0-9A-Za-z]|\x1B[=><78cDEHM]")]
    private static partial Regex AnsiRegex();

    public static string StripAnsi(string s) =>
        string.IsNullOrEmpty(s) || !s.Contains('\x1B') ? s : AnsiRegex().Replace(s, "");

    public static string ShapeLabel(TableShape s) => s switch
    {
        TableShape.KeyValue => "key/value",
        _ => s.ToString().ToLowerInvariant(),
    };

    public static ParsedTable Parse(string raw)
    {
        string text = StripAnsi(raw).Replace("\r\n", "\n", StringComparison.Ordinal);
        var lines = text.Split('\n')
            .Select(l => l.Replace("\r", "", StringComparison.Ordinal))
            .Where(l => !string.IsNullOrWhiteSpace(l))
            .ToList();

        if (lines.Count == 0)
        {
            return new ParsedTable([], [], TableShape.Lines);
        }

        if (TryJson(text, lines) is { } j) return j;
        if (TryDelimited(lines, '\t', TableShape.Tsv) is { } tsv) return tsv;
        if (lines.Count >= 2 && TryCsv(lines) is { } csv) return csv;
        if (TryKeyValue(lines) is { } kv) return kv;
        if (lines.Count >= 2 && TryAligned(lines) is { } al) return al;
        if (lines.Count >= 2 && TryFields(lines) is { } fl) return fl;

        return new ParsedTable(["line"], lines.Select(l => new[] { l }).ToList(), TableShape.Lines);
    }

    private static ParsedTable? TryJson(string text, List<string> lines)
    {
        string t = text.Trim();
        if (!t.StartsWith('[') && !t.StartsWith('{'))
        {
            return null;
        }
        try
        {
            using var doc = JsonDocument.Parse(t);
            if (doc.RootElement.ValueKind == JsonValueKind.Array)
            {
                var objs = doc.RootElement.EnumerateArray().Where(e => e.ValueKind == JsonValueKind.Object).ToList();
                if (objs.Count > 0)
                {
                    return FromJsonObjects(objs);
                }
            }
            else if (doc.RootElement.ValueKind == JsonValueKind.Object)
            {
                var rows = doc.RootElement.EnumerateObject()
                    .OrderBy(p => p.Name, StringComparer.Ordinal)
                    .Select(p => new[] { p.Name, JsonCell(p.Value) })
                    .ToList();
                return new ParsedTable(["key", "value"], rows, TableShape.Json);
            }
        }
        catch
        {
            // Fall through to JSONL attempt.
        }

        var ndDocs = new List<JsonDocument>();
        try
        {
            foreach (string l in lines)
            {
                var d = JsonDocument.Parse(l);
                if (d.RootElement.ValueKind != JsonValueKind.Object)
                {
                    d.Dispose();
                    foreach (var x in ndDocs) x.Dispose();
                    return null;
                }
                ndDocs.Add(d);
            }
            if (ndDocs.Count == 0)
            {
                return null;
            }
            return FromJsonObjects(ndDocs.Select(d => d.RootElement).ToList());
        }
        catch
        {
            return null;
        }
        finally
        {
            foreach (var x in ndDocs) x.Dispose();
        }
    }

    private static ParsedTable FromJsonObjects(List<JsonElement> objs)
    {
        var cols = new List<string>();
        var seen = new HashSet<string>(StringComparer.Ordinal);
        foreach (var o in objs)
        {
            foreach (var p in o.EnumerateObject())
            {
                if (seen.Add(p.Name))
                {
                    cols.Add(p.Name);
                }
            }
        }
        var rows = new List<string[]>(objs.Count);
        foreach (var o in objs)
        {
            var r = new string[cols.Count];
            for (int i = 0; i < cols.Count; i++)
            {
                r[i] = o.TryGetProperty(cols[i], out var v) ? JsonCell(v) : "";
            }
            rows.Add(r);
        }
        return new ParsedTable(cols, rows, TableShape.Json);
    }

    private static string JsonCell(JsonElement el) => el.ValueKind switch
    {
        JsonValueKind.Null or JsonValueKind.Undefined => "",
        JsonValueKind.String => el.GetString() ?? "",
        JsonValueKind.True => "true",
        JsonValueKind.False => "false",
        JsonValueKind.Number => el.GetRawText(),
        _ => el.GetRawText(),
    };

    private static ParsedTable? TryDelimited(List<string> lines, char sep, TableShape shape)
    {
        var split = lines.Select(l => l.Split(sep)).ToList();
        int n = split[0].Length;
        if (n < 2 || !split.All(r => r.Length == n))
        {
            return null;
        }
        return WithHeader(split, shape);
    }

    private static ParsedTable? TryCsv(List<string> lines)
    {
        if (!lines[0].Contains(','))
        {
            return null;
        }
        var rows = lines.Select(CsvFields).ToList();
        int n = rows[0].Length;
        if (n < 2 || !rows.All(r => r.Length == n))
        {
            return null;
        }
        if (!rows[0].All(h => !string.IsNullOrEmpty(h) && h.Length <= 64 && !h.Contains(". ", StringComparison.Ordinal)))
        {
            return null;
        }
        return WithHeader(rows, TableShape.Csv);
    }

    internal static string[] CsvFields(string line)
    {
        var outList = new List<string>();
        var cur = new StringBuilder();
        bool inQ = false;
        for (int i = 0; i < line.Length; i++)
        {
            char ch = line[i];
            if (inQ)
            {
                if (ch == '"')
                {
                    if (i + 1 < line.Length && line[i + 1] == '"')
                    {
                        cur.Append('"');
                        i++;
                    }
                    else
                    {
                        inQ = false;
                    }
                }
                else
                {
                    cur.Append(ch);
                }
            }
            else if (ch == '"' && cur.Length == 0)
            {
                inQ = true;
            }
            else if (ch == ',')
            {
                outList.Add(cur.ToString().Trim());
                cur.Clear();
            }
            else
            {
                cur.Append(ch);
            }
        }
        outList.Add(cur.ToString().Trim());
        return [.. outList];
    }

    private static ParsedTable? TryKeyValue(List<string> lines)
    {
        if (lines.Count < 2)
        {
            return null;
        }
        var rows = new List<string[]>(lines.Count);
        foreach (string l in lines)
        {
            int idx = l.IndexOf(':');
            if (idx < 0) idx = l.IndexOf('=');
            if (idx <= 0) return null;

            string k = l[..idx].Trim();
            string v = l[(idx + 1)..].Trim();
            if (string.IsNullOrEmpty(k) || k.Length > 40 || k.Contains("  ", StringComparison.Ordinal) ||
                k.Split(' ', StringSplitOptions.RemoveEmptyEntries).Length > 4)
            {
                return null;
            }
            rows.Add([k, v]);
        }
        return new ParsedTable(["key", "value"], rows, TableShape.KeyValue);
    }

    private static ParsedTable? TryAligned(List<string> lines)
    {
        string header = lines[0];
        var starts = new List<int>();
        for (int i = 0; i < header.Length; i++)
        {
            if (header[i] != ' ' && (i == 0 || header[i - 1] == ' '))
            {
                starts.Add(i);
            }
        }

        var body = lines.Skip(1).ToList();
        var filtered = new List<int>();
        for (int j = 0; j < starts.Count; j++)
        {
            int st = starts[j];
            if (j > 0 && st >= 2 && header[st - 2] != ' ')
            {
                var reach = body.Where(b => b.Length > st).ToList();
                int gaps = reach.Count(b => b[st - 1] == ' ' && b[st - 2] == ' ');
                if (reach.Count == 0 || gaps * 2 <= reach.Count)
                {
                    continue;
                }
            }
            filtered.Add(st);
        }

        if (filtered.Count < 2)
        {
            return null;
        }

        var names = new List<string>(filtered.Count);
        for (int j = 0; j < filtered.Count; j++)
        {
            int end = j + 1 < filtered.Count ? filtered[j + 1] : header.Length;
            names.Add(header[filtered[j]..end].Trim());
        }

        if (names.Any(string.IsNullOrEmpty) || names.Any(n => n.Length > 40))
        {
            return null;
        }

        var rows = new List<string[]>(body.Count);
        foreach (string rowLine in body)
        {
            var cuts = new int[filtered.Count];
            int prev = 0;
            for (int j = 0; j < filtered.Count; j++)
            {
                int pos = Math.Max(prev, Math.Min(filtered[j], rowLine.Length));
                if (j > 0 && pos > 0 && pos < rowLine.Length && rowLine[pos - 1] != ' ')
                {
                    while (pos < rowLine.Length && rowLine[pos] != ' ') pos++;
                    while (pos < rowLine.Length && rowLine[pos] == ' ') pos++;
                }
                cuts[j] = pos;
                prev = pos;
            }
            var cells = new string[filtered.Count];
            for (int j = 0; j < filtered.Count; j++)
            {
                int a = cuts[j];
                int b = j + 1 < filtered.Count ? cuts[j + 1] : rowLine.Length;
                cells[j] = a < b && a < rowLine.Length ? rowLine[a..Math.Min(b, rowLine.Length)].Trim() : "";
            }
            rows.Add(cells);
        }

        return new ParsedTable(names, rows, TableShape.Columns);
    }

    private static ParsedTable? TryFields(List<string> lines)
    {
        var rows = lines.Select(l => Regex.Split(l.Trim(), @"\t+|\s{2,}")).ToList();
        int n = rows[0].Length;
        if (n < 2 || !rows.All(r => r.Length == n))
        {
            return null;
        }
        return WithHeader(rows, TableShape.Fields);
    }

    private static ParsedTable WithHeader(List<string[]> rows, TableShape shape)
    {
        var headers = DeduplicateHeaders(rows[0]);
        var data = rows.Skip(1).ToList();
        return new ParsedTable(headers, data, shape);
    }

    private static string[] DeduplicateHeaders(string[] raw)
    {
        var seen = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        var outCols = new string[raw.Length];
        for (int i = 0; i < raw.Length; i++)
        {
            string h = string.IsNullOrWhiteSpace(raw[i]) ? $"col{i + 1}" : raw[i].Trim();
            string cand = h;
            int n = 2;
            while (!seen.Add(cand))
            {
                cand = $"{h}_{n++}";
            }
            outCols[i] = cand;
        }
        return outCols;
    }
}
