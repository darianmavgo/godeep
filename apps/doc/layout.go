package doc

import (
	"strings"

	"godeep/pkg/settings"
)

// Row is one row of the screen: a piece of a text line (long lines wrap
// at spaces), a table row with its cells padded into columns, or a
// border rule (with cell borders on).
type Row struct {
	Line     int    // the document line
	TableRow int    // the table row, -1 for text
	Text     string // what to draw, one column per rune
	Style    string // the line's or table row's style
	Start    int    // text: the rune offset in the line where this row starts
	Prefix   int    // text: columns before the text (a bullet, a quote bar)
	Border   bool   // a rule between table rows
	Cells    []Span // table rows: each cell's columns
}

// Span is a cell's place in its row: its first column and width.
type Span struct{ At, Width int }

// View is the document laid out, with the cursor's row and column.
type View struct {
	Rows      []Row
	CurRow    int
	CurColumn int
}

// Marks drawn before a styled line's text.
var prefixes = map[string]string{"bullet": "• ", "todo": "[ ] ", "done": "[x] ", "quote": "│ "} // glyphs both JetBrains Mono and Go Mono have

// Layout lays the document out; width gives the columns a row of a style
// has (a heading's bigger letters fit fewer).
func (e *Editor) Layout(width func(style string) int) View {
	var v View
	for li, l := range e.Doc.Lines {
		if l.Table != nil {
			e.layoutTable(&v, li, l.Table)
			continue
		}
		pre := prefixes[Block(l.Style)]
		w := max(1, width(l.Style)-runes(pre))
		segs := wrap([]rune(l.Text), w)
		for si, s := range segs {
			p := pre
			if si > 0 {
				p = strings.Repeat(" ", runes(pre))
			}
			if li == e.Cur.Line {
				end := s.start + s.n
				if e.Cur.Off >= s.start && (e.Cur.Off < end || si == len(segs)-1 || (e.Cur.Off == end && s.n == 0)) {
					v.CurRow, v.CurColumn = len(v.Rows), runes(p)+e.Cur.Off-s.start
				}
			}
			v.Rows = append(v.Rows, Row{Line: li, TableRow: -1, Text: p + string([]rune(l.Text)[s.start:s.start+s.n]),
				Style: l.Style, Start: s.start, Prefix: runes(p)})
		}
	}
	return v
}

type seg struct{ start, n int }

// wrap breaks r into rows of at most w runes, at the last space that fits
// (the space stays at the row's end), else mid-word.
func wrap(r []rune, w int) []seg {
	if len(r) <= w {
		return []seg{{0, len(r)}}
	}
	var out []seg
	start := 0
	for len(r)-start > w {
		cut := -1
		for i := start + w; i > start; i-- {
			if r[i-1] == ' ' {
				cut = i
				break
			}
		}
		if cut < 0 {
			cut = start + w
		}
		out = append(out, seg{start, cut - start})
		start = cut
	}
	return append(out, seg{start, len(r) - start})
}

func (e *Editor) layoutTable(v *View, li int, t *settings.DocTable) {
	widths := make([]int, t.Cols)
	for _, r := range t.Rows {
		for j, c := range r.Cells {
			widths[j] = max(widths[j], runes(c), 3)
		}
	}
	lead, sep, tail := "", "   ", ""
	if e.Grid {
		lead, sep, tail = "│ ", " │ ", " │"
	}
	rule := func(l, m, r string) {
		var b strings.Builder
		b.WriteString(l)
		for j, w := range widths {
			if j > 0 {
				b.WriteString(m)
			}
			b.WriteString(strings.Repeat("─", w))
		}
		b.WriteString(r)
		v.Rows = append(v.Rows, Row{Line: li, TableRow: -1, Text: b.String(), Border: true})
	}
	if e.Grid {
		rule("┌─", "─┬─", "─┐")
	}
	for ri, r := range t.Rows {
		if e.Grid && ri > 0 {
			rule("├─", "─┼─", "─┤")
		}
		var b strings.Builder
		b.WriteString(lead)
		at := runes(lead)
		spans := make([]Span, t.Cols)
		for j, c := range r.Cells {
			if j > 0 {
				b.WriteString(sep)
				at += runes(sep)
			}
			spans[j] = Span{At: at, Width: widths[j]}
			b.WriteString(c)
			b.WriteString(strings.Repeat(" ", widths[j]-runes(c)))
			at += widths[j]
		}
		b.WriteString(tail)
		if li == e.Cur.Line && ri == e.Cur.Row {
			v.CurRow, v.CurColumn = len(v.Rows), spans[e.Cur.Col].At+e.Cur.Off
		}
		v.Rows = append(v.Rows, Row{Line: li, TableRow: ri, Text: strings.TrimRight(b.String(), " "), Style: r.Style, Cells: spans})
	}
	if e.Grid {
		rule("└─", "─┴─", "─┘")
	}
}

// Click moves the cursor to row and column of v (what a mouse press on
// the screen means).
func (e *Editor) Click(v View, row, col int) {
	if len(v.Rows) == 0 {
		return
	}
	row = min(max(row, 0), len(v.Rows)-1)
	for v.Rows[row].Border { // a rule: the cell row below it, or above
		if row+1 < len(v.Rows) && !v.Rows[row+1].Border && v.Rows[row+1].Line == v.Rows[row].Line {
			row++
		} else if row > 0 {
			row--
		} else {
			return
		}
	}
	r := v.Rows[row]
	e.typed = false
	e.Note = ""
	if r.TableRow < 0 {
		text := []rune(e.Doc.Lines[r.Line].Text)
		n := runes(r.Text) - r.Prefix
		e.Cur = Pos{Line: r.Line, Off: min(r.Start+min(max(col-r.Prefix, 0), n), len(text))}
	} else {
		c := 0
		for j, s := range r.Cells {
			if col >= s.At-1 { // the gap before a cell is the cell's
				c = j
			}
		}
		cell := e.Doc.Lines[r.Line].Table.Rows[r.TableRow].Cells[c]
		e.Cur = Pos{Line: r.Line, Row: r.TableRow, Col: c, Off: min(max(col-r.Cells[c].At, 0), runes(cell))}
	}
	e.goal = e.Cur.Off
}
