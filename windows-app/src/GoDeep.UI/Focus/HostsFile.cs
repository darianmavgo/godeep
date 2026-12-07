using System.IO;
using System.Text;

namespace GoDeep.UI.Focus;

/// <summary>
/// Validation and parsing for the Windows hosts file before GoDeepUI writes it
/// as an administrator. Mirrors mac-app's HostsFile.swift and apps/focus/hosts.go:
/// only godeep's own marked section may change, and that section may hold only
/// comments, blank lines, and sinkhole mappings for non-protected hostnames.
/// </summary>
public static class HostsFile
{
    public static readonly UTF8Encoding Utf8NoBom = new(encoderShouldEmitUTF8Identifier: false);

    public const string MarkBegin = "# godeep-focus begin";
    public const string MarkEnd = "# godeep-focus end";

    private static readonly HashSet<string> Sinkholes = new(StringComparer.Ordinal)
    {
        "0.0.0.0",
        "::",
        "127.0.0.1",
        "::1",
    };

    public static string Path
    {
        get
        {
            string? sysRoot = Environment.GetEnvironmentVariable("SystemRoot");
            if (string.IsNullOrWhiteSpace(sysRoot))
            {
                sysRoot = @"C:\Windows";
            }
            return System.IO.Path.Combine(sysRoot, "System32", "drivers", "etc", "hosts");
        }
    }

    /// <summary>
    /// Returns null when <paramref name="proposed"/> is safe to write over
    /// <paramref name="current"/>, or a human-readable refusal reason.
    /// </summary>
    public static string? Refusal(string current, string proposed)
    {
        var cur = Lines(current);
        var next = Lines(proposed);

        if (next.Count(l => l.Trim() == MarkBegin) > 1)
        {
            return "more than one godeep section";
        }

        var section = Section(next);
        if (section is null)
        {
            return "godeep's section is not closed";
        }

        foreach (string ln in section)
        {
            string t = ln.Trim();
            if (string.IsNullOrEmpty(t) || t.StartsWith('#'))
            {
                continue;
            }
            string[] parts = t.Split([' ', '\t'], StringSplitOptions.RemoveEmptyEntries);
            if (parts.Length != 2 || !Sinkholes.Contains(parts[0]) || !IsHostName(parts[1]))
            {
                return $"unexpected line in godeep's section: {t}";
            }
            if (IsProtected(parts[1]))
            {
                return $"refusing to block {parts[1]}";
            }
        }

        if (!TrimTail(Strip(cur)).SequenceEqual(TrimTail(Strip(next)), StringComparer.Ordinal))
        {
            return "the change touches lines outside godeep's section";
        }

        return null;
    }

    /// <summary>Extracts the IPv4 sinkholed hostnames inside godeep's section.</summary>
    public static List<string> BlockedNames(string text)
    {
        var outList = new List<string>();
        var section = Section(Lines(text));
        if (section is null)
        {
            return outList;
        }
        foreach (string ln in section)
        {
            string[] parts = ln.Trim().Split([' ', '\t'], StringSplitOptions.RemoveEmptyEntries);
            if (parts.Length == 2 && (parts[0] == "0.0.0.0" || parts[0] == "127.0.0.1"))
            {
                outList.Add(parts[1]);
            }
        }
        return outList;
    }

    internal static List<string> Lines(string s)
    {
        var ls = s.Replace("\r\n", "\n", StringComparison.Ordinal).Split('\n').ToList();
        if (ls.Count > 0 && ls[^1] == "")
        {
            ls.RemoveAt(ls.Count - 1);
        }
        return ls;
    }

    internal static List<string>? Section(IReadOnlyList<string> ls)
    {
        bool inside = false;
        var outList = new List<string>();
        foreach (string ln in ls)
        {
            string t = ln.Trim();
            if (t == MarkBegin)
            {
                inside = true;
                continue;
            }
            if (inside && t == MarkEnd)
            {
                inside = false;
                continue;
            }
            if (inside)
            {
                outList.Add(ln);
            }
        }
        return inside ? null : outList;
    }

    internal static List<string> Strip(IReadOnlyList<string> ls)
    {
        bool inside = false;
        var outList = new List<string>();
        foreach (string ln in ls)
        {
            string t = ln.Trim();
            if (t == MarkBegin)
            {
                inside = true;
                continue;
            }
            if (inside)
            {
                if (t == MarkEnd)
                {
                    inside = false;
                }
                continue;
            }
            outList.Add(ln);
        }
        return outList;
    }

    internal static List<string> TrimTail(List<string> ls)
    {
        while (ls.Count > 0 && string.IsNullOrWhiteSpace(ls[^1]))
        {
            ls.RemoveAt(ls.Count - 1);
        }
        return ls;
    }

    private static bool IsHostName(string s)
    {
        if (s.Length == 0 || s.Length > 253)
        {
            return false;
        }
        foreach (char c in s)
        {
            bool ok = (c >= 'a' && c <= 'z')
                   || (c >= 'A' && c <= 'Z')
                   || (c >= '0' && c <= '9')
                   || c is '.' or '-' or '_';
            if (!ok)
            {
                return false;
            }
        }
        return true;
    }

    private static bool IsProtected(string s)
    {
        string n = s.ToLowerInvariant();
        return n == "localhost" || n.EndsWith(".localhost", StringComparison.Ordinal) || n == "broadcasthost";
    }
}
