using System.Globalization;

namespace GoDeep.UI.Models;

/// <summary>
/// Human-readable formatting for byte sizes and millisecond durations.
/// Mirrors mac-app's CellFormat.swift.
/// </summary>
public static class CellFormat
{
    private static readonly string[] Units = ["B", "KB", "MB", "GB", "TB"];

    public static string ByteSize(long n)
    {
        if (n < 0)
        {
            return $"{n} B";
        }
        double v = n;
        int i = 0;
        while (v >= 1024 && i < Units.Length - 1)
        {
            v /= 1024.0;
            i++;
        }
        return i == 0
            ? $"{n} B"
            : string.Create(CultureInfo.InvariantCulture, $"{v:F1} {Units[i]}");
    }

    public static string Duration(double ms)
    {
        if (ms < 1000)
        {
            string num = Math.Abs(ms - Math.Round(ms)) < 1e-6
                ? ((long)Math.Round(ms)).ToString(CultureInfo.InvariantCulture)
                : ms.ToString("0.##", CultureInfo.InvariantCulture);
            return num + " ms";
        }
        double s = ms / 1000.0;
        if (s < 120)
        {
            return string.Create(CultureInfo.InvariantCulture, $"{s:F2} s");
        }
        int m = (int)s / 60;
        int h = m / 60;
        if (h > 0)
        {
            return $"{h}h {m % 60}m";
        }
        return $"{m}m {(int)s % 60}s";
    }
}
