package edit

import "unicode"

// Match represents one occurrence of a search query inside a buffer.
type Match struct {
	StartByte int
	EndByte   int
	StartRune int
	EndRune   int
	Line      int // 0-based line number
	Col       int // 0-based rune column on Line
}

// FindMatches returns all non-overlapping occurrences of query in text.
// Rune offsets are exact even for case-insensitive Unicode matches.
func FindMatches(text, query string, caseSensitive bool) []Match {
	if query == "" || text == "" {
		return nil
	}
	qRunes := []rune(query)
	if !caseSensitive {
		for i, r := range qRunes {
			qRunes[i] = unicode.ToLower(r)
		}
	}
	qLen := len(qRunes)

	// Collect text runes with their byte offsets and line/col coordinates.
	type pos struct {
		r         rune
		byteOff   int
		line, col int
	}
	tRunes := make([]pos, 0, len(text))
	line, col := 0, 0
	for off, r := range text {
		tRunes = append(tRunes, pos{r: r, byteOff: off, line: line, col: col})
		if r == '\n' {
			line++
			col = 0
		} else {
			col++
		}
	}

	if qLen > len(tRunes) {
		return nil
	}

	var out []Match
	for i := 0; i <= len(tRunes)-qLen; {
		matched := true
		for j := 0; j < qLen; j++ {
			tr := tRunes[i+j].r
			if !caseSensitive {
				tr = unicode.ToLower(tr)
			}
			if tr != qRunes[j] {
				matched = false
				break
			}
		}
		if matched {
			endByte := len(text)
			if i+qLen < len(tRunes) {
				endByte = tRunes[i+qLen].byteOff
			}
			out = append(out, Match{
				StartByte: tRunes[i].byteOff,
				EndByte:   endByte,
				StartRune: i,
				EndRune:   i + qLen,
				Line:      tRunes[i].line,
				Col:       tRunes[i].col,
			})
			i += qLen
			continue
		}
		i++
	}
	return out
}

// NearestMatchIndex returns the index of the first match starting at or after
// caretRune, wrapping to 0 if none exists. Returns -1 when matches is empty.
func NearestMatchIndex(matches []Match, caretRune int) int {
	if len(matches) == 0 {
		return -1
	}
	for i, m := range matches {
		if m.StartRune >= caretRune {
			return i
		}
	}
	return 0
}

// StepMatchIndex advances or rewinds the current match index with wrap-around.
func StepMatchIndex(n, current, delta int) int {
	if n <= 0 {
		return -1
	}
	if current < 0 || current >= n {
		if delta >= 0 {
			return 0
		}
		return n - 1
	}
	return ((current+delta)%n + n) % n
}
