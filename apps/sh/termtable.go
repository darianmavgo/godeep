package sh

import (
	"strings"
	"unicode"

	"godeep/kernel/vt"
)

type tableCol struct {
	start int
	end   int
	label string
}

type frozenTable struct {
	header       []vt.Cell
	headerText   string
	headerVisRow int // -1 if scrolled off top
	dataStartVis int
	dataEndVis   int
	pinned       bool
}

// detectFrozenTable inspects the active command block (above + visible rows)
// and returns table metadata if the active command output is multi-column
// tabular output. Single-column output and alternate-screen apps return nil
// so table headers stay hidden unless multi-column tabular data is shown.
func detectFrozenTable(s vt.Screen) *frozenTable {
	if s.AltScreen || len(s.Rows) < 2 {
		return nil
	}
	aboveLen := len(s.AboveRows)
	total := aboveLen + len(s.Rows)
	rowAt := func(idx int) []vt.Cell {
		if idx < aboveLen {
			return s.AboveRows[idx]
		}
		return s.Rows[idx-aboveLen]
	}
	textAt := func(idx int) string {
		return rowPlainText(rowAt(idx))
	}

	// Walk up from bottom skipping trailing blank rows and a trailing idle shell prompt.
	endIdx := total - 1
	for endIdx >= 0 && strings.TrimSpace(textAt(endIdx)) == "" {
		endIdx--
	}
	if endIdx >= 0 && isBarePrompt(textAt(endIdx)) {
		endIdx--
		for endIdx >= 0 && strings.TrimSpace(textAt(endIdx)) == "" {
			endIdx--
		}
	}
	if endIdx < 1 {
		return nil
	}

	// Find the start of the active command's output block (after the most recent prompt).
	startIdx := 0
	for i := endIdx; i >= 0; i-- {
		if isCommandPrompt(textAt(i)) {
			startIdx = i + 1
			break
		}
	}
	for startIdx <= endIdx && strings.TrimSpace(textAt(startIdx)) == "" {
		startIdx++
	}
	if endIdx-startIdx < 1 {
		return nil
	}

	// Find a multi-column header near the top of the command's output block whose
	// columns match all remaining non-empty rows up to endIdx.
	for h := startIdx; h < endIdx && h <= startIdx+4; h++ {
		htext := textAt(h)
		cols := splitTableCols(htext)
		if len(cols) < 2 || !isTableHeaderRow(cols) {
			continue
		}
		matchedRows := 0
		valid := true
		for r := h + 1; r <= endIdx; r++ {
			rt := textAt(r)
			if strings.TrimSpace(rt) == "" {
				continue
			}
			if !hasTableRowValues(rt, cols) {
				valid = false
				break
			}
			matchedRows++
		}
		if !valid || matchedRows == 0 {
			continue
		}

		headerVisRow := h - aboveLen
		dataStartVis := max(0, (h+1)-aboveLen)
		dataEndVis := min(len(s.Rows)-1, endIdx-aboveLen)
		if dataEndVis < dataStartVis {
			return nil
		}
		pinned := headerVisRow <= 0
		if s.CursorOn && s.CursorY == 0 {
			pinned = false
		}
		if pinned && dataStartVis == 0 && headerVisRow < 0 {
			dataStartVis = 1
		}
		return &frozenTable{
			header:       rowAt(h),
			headerText:   strings.TrimRight(htext, " "),
			headerVisRow: headerVisRow,
			dataStartVis: dataStartVis,
			dataEndVis:   dataEndVis,
			pinned:       pinned,
		}
	}
	return nil
}

func rowPlainText(row []vt.Cell) string {
	var sb strings.Builder
	sb.Grow(len(row))
	for _, c := range row {
		r := c.R
		if r == 0 {
			r = ' '
		}
		sb.WriteRune(r)
	}
	return strings.TrimRight(sb.String(), " ")
}

func isBarePrompt(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "godeep$" || trimmed == "$" || strings.HasSuffix(trimmed, ":~$")
}

func isCommandPrompt(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "godeep$ ") || trimmed == "godeep$" ||
		strings.HasPrefix(trimmed, "$ ")
}

func splitTableCols(line string) []tableCol {
	runes := []rune(line)
	var cols []tableCol
	i := 0
	for i < len(runes) {
		for i < len(runes) && runes[i] == ' ' {
			i++
		}
		if i >= len(runes) {
			break
		}
		start := i
		spaces := 0
		end := i
		for i < len(runes) {
			if runes[i] == ' ' {
				spaces++
				if spaces >= 2 {
					break
				}
			} else {
				spaces = 0
				end = i + 1
			}
			i++
		}
		label := strings.TrimSpace(string(runes[start:end]))
		if label != "" {
			cols = append(cols, tableCol{start: start, end: end, label: label})
		}
	}
	return cols
}

func isTableHeaderRow(cols []tableCol) bool {
	if len(cols) < 2 {
		return false
	}
	hasAlpha := 0
	for _, c := range cols {
		if len(c.label) > 24 {
			return false
		}
		hasLetter := false
		for _, r := range c.label {
			if unicode.IsLetter(r) {
				hasLetter = true
			}
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/' || r == '%' || r == '#' || r == ' ') {
				return false
			}
		}
		if !hasLetter {
			return false
		}
		hasAlpha++
	}
	return hasAlpha >= 2
}

func hasTableRowValues(line string, cols []tableCol) bool {
	if isCommandPrompt(line) {
		return false
	}
	runes := []rune(line)
	rowCols := splitTableCols(line)
	if len(rowCols) >= 2 {
		return true
	}
	// Some columns may be separated by a single space when wide values nearly fill
	// their column width; check if non-space characters fall under >= 2 header spans.
	hits := 0
	for ci, col := range cols {
		lo := max(0, col.start-1)
		hi := len(runes)
		if ci+1 < len(cols) {
			hi = min(len(runes), cols[ci+1].start)
		}
		for pos := lo; pos < hi; pos++ {
			if runes[pos] != ' ' {
				hits++
				break
			}
		}
	}
	return hits >= 2
}
