package tableshell

import (
	"fmt"
	"strings"
	"unicode"
)

// ParsedTable is a structured table extracted from command stdout.
type ParsedTable struct {
	Headers []string
	Rows    [][]string
}

// ParseTable inspects command stdout and extracts a structured table when the
// output is tabular (TSV, whitespace-aligned with header like ps/top/df/lsdev,
// or ls -la / ls -l long listing). Returns nil if the output is not tabular.
func ParseTable(output string) *ParsedTable {
	rawLines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	var lines []string
	for _, l := range rawLines {
		clean := stripANSI(l)
		if strings.TrimSpace(clean) == "" {
			continue
		}
		lines = append(lines, clean)
	}
	if len(lines) < 2 {
		return nil
	}

	// 1. Tab-separated output (e.g. sqlite, help, custom TSV commands).
	if t := parseTSV(lines); t != nil {
		return t
	}

	// 2. Unix `ls -la` / `ls -l` listing (optionally starting with "total N").
	if t := parseLSLong(lines); t != nil {
		return t
	}

	// 3. Whitespace-aligned multi-column table with a header row (ps, top, df, lsdev, lsblk).
	if t := parseAlignedTable(lines); t != nil {
		return t
	}

	return nil
}

func parseTSV(lines []string) *ParsedTable {
	if !strings.Contains(lines[0], "\t") {
		return nil
	}
	hdr := strings.Split(lines[0], "\t")
	if len(hdr) < 2 {
		return nil
	}
	for i := range hdr {
		hdr[i] = strings.TrimSpace(hdr[i])
	}
	var rows [][]string
	for _, l := range lines[1:] {
		if !strings.Contains(l, "\t") {
			return nil
		}
		parts := strings.Split(l, "\t")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		rows = append(rows, parts)
	}
	if len(rows) == 0 {
		return nil
	}
	return &ParsedTable{Headers: hdr, Rows: rows}
}

func parseLSLong(lines []string) *ParsedTable {
	start := 0
	if strings.HasPrefix(lines[0], "total ") {
		start = 1
	}
	if len(lines)-start < 1 {
		return nil
	}
	var rows [][]string
	for _, l := range lines[start:] {
		f := strings.Fields(l)
		// Standard ls -l: mode links owner group size month day time name... (9+ fields)
		// Or godeep ls -l: mode size name... (3+ fields starting with drwx/-rw-)
		if len(f) < 3 || !isModeToken(f[0]) {
			return nil
		}
		if len(f) >= 9 {
			rows = append(rows, []string{
				f[0], f[1], f[2], f[3], f[4],
				f[5] + " " + f[6] + " " + f[7],
				strings.Join(f[8:], " "),
			})
		} else {
			rows = append(rows, []string{
				f[0], f[1], strings.Join(f[2:], " "),
			})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	if len(rows[0]) == 7 {
		return &ParsedTable{
			Headers: []string{"MODE", "LINKS", "OWNER", "GROUP", "SIZE", "MODIFIED", "NAME"},
			Rows:    rows,
		}
	}
	return &ParsedTable{
		Headers: []string{"MODE", "SIZE", "NAME"},
		Rows:    rows,
	}
}

func isModeToken(s string) bool {
	if len(s) < 4 || len(s) > 11 {
		return false
	}
	switch s[0] {
	case '-', 'd', 'l', 'c', 'b', 'p', 's':
	default:
		return false
	}
	for _, r := range s[1:] {
		switch r {
		case 'r', 'w', 'x', '-', 's', 'S', 't', 'T', '@', '+':
		default:
			return false
		}
	}
	return true
}

func parseAlignedTable(lines []string) *ParsedTable {
	// Skip up to 4 preamble lines (e.g. `top` summary lines before PID/CPU header).
	maxHeaderIdx := min(4, len(lines)-2)
	for hIdx := 0; hIdx <= maxHeaderIdx; hIdx++ {
		hdrFields := splitHeaderCols(lines[hIdx])
		if len(hdrFields) < 2 || !looksLikeHeader(hdrFields) {
			continue
		}
		var rows [][]string
		valid := true
		for _, l := range lines[hIdx+1:] {
			f := splitRowToCols(l, len(hdrFields))
			if len(f) < 2 {
				valid = false
				break
			}
			rows = append(rows, f)
		}
		if valid && len(rows) > 0 {
			return &ParsedTable{
				Headers: hdrFields,
				Rows:    rows,
			}
		}
	}
	return nil
}

// splitHeaderCols splits a header line on 2+ spaces if present, otherwise on whitespace.
func splitHeaderCols(line string) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	// Prefer splitting on 2+ spaces so multi-word headers like "HEAP IN USE" stay together.
	var cols []string
	var cur strings.Builder
	spaces := 0
	for _, r := range trimmed {
		if r == ' ' || r == '\t' {
			spaces++
			if spaces == 1 {
				cur.WriteRune(' ')
			}
		} else {
			if spaces >= 2 {
				s := strings.TrimSpace(cur.String())
				if s != "" {
					cols = append(cols, s)
				}
				cur.Reset()
			}
			spaces = 0
			cur.WriteRune(r)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		cols = append(cols, s)
	}
	if len(cols) >= 2 {
		return cols
	}
	return strings.Fields(trimmed)
}

// splitRowToCols splits a data row into at most nCols fields, keeping any
// trailing spaces/tokens inside the final column (e.g. COMMAND or NAME).
func splitRowToCols(line string, nCols int) []string {
	f := strings.Fields(line)
	if len(f) <= nCols {
		return f
	}
	out := make([]string, nCols)
	copy(out[:nCols-1], f[:nCols-1])
	out[nCols-1] = strings.Join(f[nCols-1:], " ")
	return out
}

func looksLikeHeader(cols []string) bool {
	if len(cols) < 2 {
		return false
	}
	letters := 0
	for _, c := range cols {
		hasLetter := false
		for _, r := range c {
			if unicode.IsLetter(r) {
				hasLetter = true
				break
			}
		}
		if hasLetter {
			letters++
		}
	}
	return letters == len(cols)
}

// RenderTable formats a literal table with a static header bar and aligned columns.
func RenderTable(tableName string, headers []string, rows [][]string) string {
	if len(headers) == 0 {
		return ""
	}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = len(h)
	}
	for _, r := range rows {
		for i := 0; i < len(headers) && i < len(r); i++ {
			if len(r[i]) > widths[i] {
				widths[i] = len(r[i])
			}
		}
	}

	var b strings.Builder
	if tableName != "" {
		fmt.Fprintf(&b, "\x1b[2m[%s | %d rows]\x1b[0m\n", tableName, len(rows))
	}
	// Static header row (bold + underline)
	b.WriteString("\x1b[1;4m")
	for i, h := range headers {
		if i > 0 {
			b.WriteString("  ")
		}
		fmt.Fprintf(&b, "%-*s", widths[i], h)
	}
	b.WriteString("\x1b[0m\n")

	// Data rows
	for _, r := range rows {
		for i := range headers {
			if i > 0 {
				b.WriteString("  ")
			}
			val := ""
			if i < len(r) {
				val = r[i]
			}
			fmt.Fprintf(&b, "%-*s", widths[i], val)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) && !((s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z')) {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
