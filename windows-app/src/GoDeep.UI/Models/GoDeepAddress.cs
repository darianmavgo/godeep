using System.Text;

namespace GoDeep.UI.Models;

public sealed record SortSpec(string Column, bool Descending);

public sealed record GridIntent(
    IReadOnlyList<string>? Select = null,
    SortSpec? Sort = null,
    string Filter = "",
    string? Sql = null);

public abstract record AddressTarget
{
    public sealed record PageTarget(string PageId, GridIntent Intent) : AddressTarget;
    public sealed record DatabaseTarget(string DbPath, string? Table, GridIntent Intent) : AddressTarget;
    public sealed record FolderTarget(string VfsPath) : AddressTarget;
}

/// <summary>
/// Parses and formats Banquet-style addresses for GoDeep's top bar:
/// <list type="bullet">
/// <item><c>kernel.db</c> or <c>kernel.db/procs/-goroutines?where=goroutines&gt;3</c></item>
/// <item><c>godeep.db/settings/-updated</c> or <c>GODEEPDATA/godeep/godeep.db/settings</c></item>
/// <item><c>GODEEPDATA/godeep/</c> or <c>GODEEPDATA:godeep/</c></item>
/// </list>
/// Mirrors mac-app's GoDeepAddress.swift.
/// </summary>
public static class GoDeepAddress
{
    public const string KernelDataset = "kernel.db";
    public const string DefaultDb = "GODEEPDATA:godeep/godeep.db";

    public static AddressTarget Resolve(string raw, IReadOnlyCollection<string> pages)
    {
        string text = (raw ?? "").Trim();
        if (string.IsNullOrEmpty(text))
        {
            return new AddressTarget.PageTarget("hub", new GridIntent());
        }

        // Shorthand page names ("procs", "procs/-goroutines", "processes", "log", etc.)
        int firstSep = text.IndexOfAny(['/', '?', '[']);
        string head = firstSep >= 0 ? text[..firstSep] : text;
        string? mappedPage = NormalizePageName(head, pages);
        if (mappedPage is not null && !text.Contains('.'))
        {
            string rest = firstSep >= 0 ? text[firstSep..] : "";
            text = $"{KernelDataset}/{mappedPage}{rest}";
        }

        // Convert VFS colon spelling ("GODEEPDATA:godeep/godeep.db/settings") to slash path.
        int colon = text.IndexOf(':');
        if (colon > 0 && !text.Contains("://", StringComparison.Ordinal))
        {
            string vol = text[..colon];
            if (vol.All(c => char.IsLetterOrDigit(c) || c == '_' || c == '-'))
            {
                text = vol + "/" + text[(colon + 1)..];
            }
        }

        // Split query (?where=...) and slice ([a:b])
        string pathPart = text;
        string? whereClause = null;
        int qIdx = text.IndexOf('?');
        if (qIdx >= 0)
        {
            pathPart = text[..qIdx];
            string query = text[(qIdx + 1)..];
            foreach (string kv in query.Split('&', StringSplitOptions.RemoveEmptyEntries))
            {
                int eq = kv.IndexOf('=');
                if (eq > 0 && kv[..eq].Equals("where", StringComparison.OrdinalIgnoreCase))
                {
                    whereClause = Uri.UnescapeDataString(kv[(eq + 1)..]);
                }
                else if (eq < 0 && whereClause is null)
                {
                    whereClause = Uri.UnescapeDataString(kv);
                }
            }
        }

        int? limit = null;
        int? offset = null;
        int brOpen = pathPart.LastIndexOf('[');
        if (brOpen >= 0 && pathPart.EndsWith(']'))
        {
            string slice = pathPart[(brOpen + 1)..^1];
            int sc = slice.IndexOf(':');
            if (sc >= 0 &&
                int.TryParse(slice[..sc], out int start) &&
                int.TryParse(slice[(sc + 1)..], out int end) &&
                start >= 0 && end >= start)
            {
                offset = start;
                limit = end - start;
                pathPart = pathPart[..brOpen];
            }
        }

        if (pathPart.EndsWith('/'))
        {
            string folder = pathPart.StartsWith("./", StringComparison.Ordinal) ? pathPart[2..] : pathPart;
            folder = folder.TrimStart('/');
            string vfs = VfsPath(folder);
            if (!vfs.EndsWith('/') && !vfs.EndsWith(':'))
            {
                vfs += "/";
            }
            else if (vfs.EndsWith(':') && folder.EndsWith('/'))
            {
                // Keep trailing slash on folder URL round-trips as VOL: or VOL:sub/
            }
            return new AddressTarget.FolderTarget(vfs);
        }

        // Separate dataset (.db/.sqlite/.sqlite3) from /table/cols/sort
        if (pathPart.StartsWith("./", StringComparison.Ordinal))
        {
            pathPart = pathPart[2..];
        }

        string dataset;
        string remainder = "";
        int dbExtEnd = FindDatasetBoundary(pathPart);
        if (dbExtEnd >= 0)
        {
            dataset = pathPart[..dbExtEnd];
            remainder = pathPart[dbExtEnd..].TrimStart('/');
        }
        else
        {
            throw new FormatException($"Expected kernel.db/..., *.db/..., or folder/ (got {raw})");
        }

        string table = "";
        List<string>? selectCols = null;
        SortSpec? sort = null;
        if (!string.IsNullOrEmpty(remainder))
        {
            string[] segs = remainder.Split('/', StringSplitOptions.RemoveEmptyEntries);
            if (segs.Length > 0)
            {
                table = segs[0];
            }
            for (int i = 1; i < segs.Length; i++)
            {
                string seg = segs[i];
                if (seg.StartsWith('-') && seg.Length > 1 && !seg.Contains(','))
                {
                    sort = new SortSpec(seg[1..], Descending: true);
                }
                else if (seg.StartsWith('+') && seg.Length > 1 && !seg.Contains(','))
                {
                    sort = new SortSpec(seg[1..], Descending: false);
                }
                else if (seg.Contains(','))
                {
                    var cols = new List<string>();
                    foreach (string part in seg.Split(',', StringSplitOptions.RemoveEmptyEntries))
                    {
                        string p = part.Trim();
                        if (p.StartsWith('-') && p.Length > 1)
                        {
                            sort = new SortSpec(p[1..], Descending: true);
                            cols.Add(p[1..]);
                        }
                        else if (p.StartsWith('+') && p.Length > 1)
                        {
                            sort = new SortSpec(p[1..], Descending: false);
                            cols.Add(p[1..]);
                        }
                        else if (p != "*")
                        {
                            cols.Add(p);
                        }
                    }
                    if (cols.Count > 0)
                    {
                        selectCols = cols;
                    }
                }
                else if (seg != "*")
                {
                    // Single non-prefixed column segment acts as sort ascending if already selected or last segment.
                    selectCols ??= [];
                    if (!selectCols.Contains(seg, StringComparer.Ordinal))
                    {
                        selectCols.Add(seg);
                    }
                }
            }
        }

        var intent = new GridIntent(Select: selectCols, Sort: sort, Filter: whereClause ?? "");

        if (dataset.Equals(KernelDataset, StringComparison.OrdinalIgnoreCase))
        {
            if (string.IsNullOrEmpty(table))
            {
                return new AddressTarget.PageTarget("hub", intent);
            }
            string? resolved = NormalizePageName(table, pages)
                ?? throw new FormatException($"kernel.db has no table \"{table}\"");
            return new AddressTarget.PageTarget(resolved, intent);
        }

        string db = dataset.Equals("godeep.db", StringComparison.OrdinalIgnoreCase) ||
                    VfsPath(dataset).Equals(DefaultDb, StringComparison.OrdinalIgnoreCase)
            ? ""
            : VfsPath(dataset);

        bool needsSql = !string.IsNullOrEmpty(table) &&
                        (limit is not null || offset is not null || LooksLikeSqlWhere(whereClause));
        if (needsSql)
        {
            string sql = ComposeSql(table, selectCols, whereClause, sort, limit, offset);
            intent = intent with { Filter = "", Sql = sql };
        }

        return new AddressTarget.DatabaseTarget(db, string.IsNullOrEmpty(table) ? null : table, intent);
    }

    private static string? NormalizePageName(string candidate, IReadOnlyCollection<string> pages)
    {
        string low = candidate.ToLowerInvariant();
        if (pages.Contains(low))
        {
            return low;
        }
        return low switch
        {
            "processes" or "ps" => pages.Contains("procs") ? "procs" : null,
            "log" or "dmesg" => pages.Contains("logs") ? "logs" : null,
            "db" or "database" => pages.Contains("sql") ? "sql" : null,
            "target" or "ui_targets" => pages.Contains("targets") ? "targets" : null,
            "share" or "airdrop" or "drop" => pages.Contains("goshare") ? "goshare" : null,
            _ => null,
        };
    }

    private static int FindDatasetBoundary(string pathPart)
    {
        foreach (string ext in new[] { ".db", ".sqlite3", ".sqlite" })
        {
            int idx = pathPart.IndexOf(ext, StringComparison.OrdinalIgnoreCase);
            while (idx >= 0)
            {
                int end = idx + ext.Length;
                if (end == pathPart.Length || pathPart[end] == '/')
                {
                    return end;
                }
                idx = pathPart.IndexOf(ext, end, StringComparison.OrdinalIgnoreCase);
            }
        }
        return -1;
    }

    private static bool LooksLikeSqlWhere(string? where)
    {
        if (string.IsNullOrWhiteSpace(where))
        {
            return false;
        }
        string w = where.Trim();
        return w.Contains(" AND ", StringComparison.OrdinalIgnoreCase)
            || w.Contains(" OR ", StringComparison.OrdinalIgnoreCase)
            || w.Contains(" LIKE ", StringComparison.OrdinalIgnoreCase)
            || w.Contains(" IN ", StringComparison.OrdinalIgnoreCase)
            || w.Contains('(')
            || w.Contains('\'');
    }

    private static string ComposeSql(string table, IReadOnlyList<string>? select, string? where, SortSpec? sort, int? limit, int? offset)
    {
        var sb = new StringBuilder();
        string cols = select is { Count: > 0 }
            ? string.Join(", ", select.Select(QuoteIdent))
            : "*";
        sb.Append($"SELECT {cols} FROM {QuoteIdent(table)}");
        if (!string.IsNullOrWhiteSpace(where))
        {
            sb.Append($" WHERE {where}");
        }
        if (sort is not null)
        {
            sb.Append($" ORDER BY {QuoteIdent(sort.Column)} {(sort.Descending ? "DESC" : "ASC")}");
        }
        if (limit is not null)
        {
            sb.Append($" LIMIT {limit.Value}");
            if (offset is not null && offset.Value > 0)
            {
                sb.Append($" OFFSET {offset.Value}");
            }
        }
        return sb.ToString();
    }

    private static string QuoteIdent(string id) => "\"" + id.Replace("\"", "\"\"", StringComparison.Ordinal) + "\"";

    /// <summary>"GODEEPDATA/godeep/godeep.db" -> "GODEEPDATA:godeep/godeep.db"</summary>
    public static string VfsPath(string p)
    {
        string s = p.TrimStart('/');
        int slash = s.IndexOf('/');
        if (slash < 0)
        {
            return string.IsNullOrEmpty(s) ? "" : s + ":";
        }
        return s[..slash] + ":" + s[(slash + 1)..];
    }

    /// <summary>"GODEEPDATA:godeep/godeep.db" -> "GODEEPDATA/godeep/godeep.db"</summary>
    public static string UrlPath(string vfs)
    {
        int colon = vfs.IndexOf(':');
        if (colon < 0)
        {
            return vfs;
        }
        string rest = vfs[(colon + 1)..].TrimStart('/');
        return string.IsNullOrEmpty(rest) ? vfs[..colon] + "/" : vfs[..colon] + "/" + rest;
    }

    public static string PageUrl(string page, SortSpec? sort = null, string? filter = null)
    {
        if (page == "hub")
        {
            return KernelDataset;
        }
        return FormatCanonical(KernelDataset, page, sort, filter);
    }

    public static string DatabaseUrl(string? dbPath, string? table, SortSpec? sort = null, string? filter = null)
    {
        string ds = string.IsNullOrWhiteSpace(dbPath) || dbPath == DefaultDb
            ? "godeep.db"
            : UrlPath(dbPath);
        if (string.IsNullOrWhiteSpace(table))
        {
            return ds;
        }
        return FormatCanonical(ds, table, sort, filter);
    }

    public static string FolderUrl(string vfsPath)
    {
        string p = UrlPath(vfsPath);
        return p.EndsWith('/') ? p : p + "/";
    }

    private static string FormatCanonical(string dataset, string table, SortSpec? sort, string? filter)
    {
        var sb = new StringBuilder();
        sb.Append(dataset).Append('/').Append(table);
        if (sort is not null && !string.IsNullOrWhiteSpace(sort.Column))
        {
            sb.Append('/').Append(sort.Descending ? "-" : "").Append(sort.Column);
        }
        if (!string.IsNullOrWhiteSpace(filter))
        {
            sb.Append("?where=").Append(filter.Trim());
        }
        return sb.ToString();
    }
}
