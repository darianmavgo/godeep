// Package doc is a document editor that is really a table editor. A
// document is a table with a row per line (pkg/settings docs.go: every
// line a row of content_doc<ID>, its look in the hidden style column),
// and a line that is a table of two or more columns is a SQLite table of
// its own (content_doc<ID>_table<N>). Tables don't nest. The editor shows
// none of that: no cell borders (Ctrl+G shows them), just text, headings,
// lists and aligned columns, the way Zed opens a file.
//
// This package is pure logic: an Editor takes Keys and pasted text and
// lays the document out in rows of characters (Layout). The Gio window
// (apps/doc/docgio) and the terminal (the shell's doc builtin) draw that
// layout and send the keys; the shell's builtin loads and saves through
// pkg/settings.
//
// Keys:
//
//	Enter        text: split the line (a list continues; on an empty
//	             list item, end the list). table: the row below, a new
//	             one at the end. Shift+Enter in a table: a line after it.
//	Tab          table: next cell (a new row after the last);
//	             Shift+Tab: the cell before. text: indent; Shift+Tab: outdent
//	Backspace    at a line's start: its style first, then join the lines
//	Ctrl+1/2/3   heading 1-3   Ctrl+0 plain   Ctrl+Shift+L list
//	Ctrl+Shift+Q quote         Ctrl+Shift+C code    Ctrl+Shift+X to-do
//	Ctrl+B / I   bold / italic (the whole line, or the table row)
//	# ## ### - * > ``` [] then a space at a line's start: the same styles
//	Ctrl+T       a table (from "a | b" or tab-separated text on the line)
//	Ctrl+Alt+Right/Left  a column after/before   Ctrl+Alt+Down/Up a row
//	Ctrl+Alt+Backspace   delete the column (one left: back to lines)
//	Ctrl+Shift+K delete the line or table row    Ctrl+Shift+D duplicate it
//	Alt+Up/Down  move the line or row            Ctrl+G cell borders
//	Ctrl+Z undo  Ctrl+Shift+Z / Ctrl+Y redo
package doc

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/settings"
)

// Key is one key press, already named by the window or terminal: Name is
// "Enter", "Backspace", "Delete", "Left", "Right", "Up", "Down", "Home",
// "End", "PageUp", "PageDown", "Tab", or "" for a typed Rune.
type Key struct {
	Name             string
	Rune             rune
	Ctrl, Alt, Shift bool
}

// Pos is where the cursor is: a line, and in a table line a row and a
// column; Off counts runes into the text there.
type Pos struct {
	Line, Row, Col, Off int
}

// Editor edits one document. One goroutine owns it.
type Editor struct {
	Doc   *settings.Doc
	Cur   Pos
	Grid  bool   // show cell borders
	Dirty bool   // changed since MarkSaved
	Page  int    // rows PageUp/PageDown move (the window's height)
	Note  string // what the last command did or why it couldn't

	goal  int // the column Up and Down aim for
	undo  []snapshot
	redo  []snapshot
	typed bool // the last change was typing: the next one joins its undo step
}

type snapshot struct {
	lines []settings.DocLine
	cur   Pos
}

// MaxUndo is how many steps Ctrl+Z goes back.
const MaxUndo = 500

// New edits d (which has at least one line).
func New(d *settings.Doc) *Editor {
	if len(d.Lines) == 0 {
		d.Lines = []settings.DocLine{{}}
	}
	return &Editor{Doc: d, Page: 20}
}

// MarkSaved records that what is shown is what is stored.
func (e *Editor) MarkSaved() { e.Dirty = false }

// Title is the document's name: its first line with words in it.
func (e *Editor) Title() string {
	for _, l := range e.Doc.Lines {
		if l.Table == nil {
			if t := strings.TrimSpace(l.Text); t != "" {
				if utf8.RuneCountInString(t) > 60 {
					t = string([]rune(t)[:60])
				}
				return t
			}
		}
	}
	return e.Doc.Title
}

func (e *Editor) line() *settings.DocLine { return &e.Doc.Lines[e.Cur.Line] }

func (e *Editor) inTable() bool { return e.line().Table != nil }

// text is the text the cursor is in: the line's, or the cell's.
func (e *Editor) text() string {
	l := e.line()
	if l.Table != nil {
		return l.Table.Rows[e.Cur.Row].Cells[e.Cur.Col]
	}
	return l.Text
}

func (e *Editor) setText(s string) {
	l := e.line()
	if l.Table != nil {
		l.Table.Rows[e.Cur.Row].Cells[e.Cur.Col] = s
	} else {
		l.Text = s
	}
}

// style is the style of the cursor's line, or of its table row.
func (e *Editor) style() *string {
	l := e.line()
	if l.Table != nil {
		return &l.Table.Rows[e.Cur.Row].Style
	}
	return &l.Style
}

func runes(s string) int { return utf8.RuneCountInString(s) }

func splitAt(s string, off int) (string, string) {
	r := []rune(s)
	off = min(max(off, 0), len(r))
	return string(r[:off]), string(r[off:])
}

// change saves an undo step before an edit (typing joins the step before).
func (e *Editor) change(typing bool) {
	if !(typing && e.typed) {
		e.undo = append(e.undo, snapshot{cloneLines(e.Doc.Lines), e.Cur})
		if len(e.undo) > MaxUndo {
			e.undo = e.undo[len(e.undo)-MaxUndo:]
		}
	}
	e.redo = nil
	e.typed = typing
	e.Dirty = true
}

func cloneLines(ls []settings.DocLine) []settings.DocLine {
	out := make([]settings.DocLine, len(ls))
	for i, l := range ls {
		out[i] = l
		if l.Table != nil {
			t := *l.Table
			t.Rows = make([]settings.DocRow, len(l.Table.Rows))
			for j, r := range l.Table.Rows {
				t.Rows[j] = settings.DocRow{Style: r.Style, Cells: slices.Clone(r.Cells)}
			}
			out[i].Table = &t
		}
	}
	return out
}

func (e *Editor) Undo() {
	if len(e.undo) == 0 {
		e.Note = "nothing to undo"
		return
	}
	s := e.undo[len(e.undo)-1]
	e.undo = e.undo[:len(e.undo)-1]
	e.redo = append(e.redo, snapshot{cloneLines(e.Doc.Lines), e.Cur})
	e.Doc.Lines, e.Cur = s.lines, s.cur
	e.typed, e.Dirty = false, true
	e.clamp()
}

func (e *Editor) Redo() {
	if len(e.redo) == 0 {
		e.Note = "nothing to redo"
		return
	}
	s := e.redo[len(e.redo)-1]
	e.redo = e.redo[:len(e.redo)-1]
	e.undo = append(e.undo, snapshot{cloneLines(e.Doc.Lines), e.Cur})
	e.Doc.Lines, e.Cur = s.lines, s.cur
	e.typed, e.Dirty = false, true
	e.clamp()
}

// clamp puts the cursor back inside the document.
func (e *Editor) clamp() {
	if len(e.Doc.Lines) == 0 {
		e.Doc.Lines = []settings.DocLine{{}}
	}
	e.Cur.Line = min(max(e.Cur.Line, 0), len(e.Doc.Lines)-1)
	if t := e.line().Table; t != nil {
		e.Cur.Row = min(max(e.Cur.Row, 0), len(t.Rows)-1)
		e.Cur.Col = min(max(e.Cur.Col, 0), t.Cols-1)
	} else {
		e.Cur.Row, e.Cur.Col = 0, 0
	}
	e.Cur.Off = min(max(e.Cur.Off, 0), runes(e.text()))
}

// Key does what k means; it reports whether anything changed or moved.
func (e *Editor) Key(k Key) {
	e.Note = ""
	if k.Name != "" || k.Ctrl || k.Alt {
		e.typed = false
	}
	vertical := k.Name == "Up" || k.Name == "Down" || k.Name == "PageUp" || k.Name == "PageDown"
	defer func() {
		e.clamp()
		if !vertical {
			e.goal = e.Cur.Off
		}
	}()
	if k.Ctrl && k.Alt {
		e.tableKey(k)
		return
	}
	if k.Alt {
		switch k.Name {
		case "Up":
			e.moveLine(-1)
		case "Down":
			e.moveLine(1)
		}
		return
	}
	if k.Ctrl {
		e.ctrlKey(k)
		return
	}
	switch k.Name {
	case "":
		if k.Rune != 0 {
			e.Insert(string(k.Rune))
		}
	case "Enter":
		if k.Shift && e.inTable() {
			e.change(false)
			e.insertLine(e.Cur.Line+1, settings.DocLine{})
			e.Cur = Pos{Line: e.Cur.Line + 1}
			return
		}
		e.enter()
	case "Tab":
		e.tab(k.Shift)
	case "Backspace":
		e.backspace()
	case "Delete":
		e.del()
	case "Left":
		e.left()
	case "Right":
		e.right()
	case "Up":
		e.up()
	case "Down":
		e.down()
	case "PageUp":
		for range max(1, e.Page) {
			e.up()
		}
	case "PageDown":
		for range max(1, e.Page) {
			e.down()
		}
	case "Home":
		e.Cur.Off = 0
	case "End":
		e.Cur.Off = runes(e.text())
	}
}

func (e *Editor) ctrlKey(k Key) {
	r := unicode.ToLower(k.Rune)
	switch {
	case k.Name == "Home":
		e.Cur = Pos{}
	case k.Name == "End":
		e.Cur = Pos{Line: len(e.Doc.Lines) - 1, Row: 1 << 30, Col: 1 << 30, Off: 1 << 30}
	case k.Name == "Left":
		e.wordLeft()
	case k.Name == "Right":
		e.wordRight()
	case r == 'z' && k.Shift, r == 'y':
		e.Redo()
	case r == 'z':
		e.Undo()
	case r >= '0' && r <= '3' && !k.Shift:
		e.setBlock(map[rune]string{'0': "", '1': "h1", '2': "h2", '3': "h3"}[r])
	case r == 'b':
		e.toggleFlag("bold")
	case r == 'i':
		e.toggleFlag("italic")
	case r == 'l' && k.Shift:
		e.toggleBlock("bullet")
	case r == 'q' && k.Shift:
		e.toggleBlock("quote")
	case r == 'c' && k.Shift:
		e.toggleBlock("code")
	case r == 'x' && k.Shift:
		e.toggleTodo()
	case r == 't':
		e.makeTable()
	case r == 'g':
		e.Grid = !e.Grid
	case r == 'k' && k.Shift:
		e.deleteLine()
	case r == 'd' && k.Shift:
		e.duplicate()
	case k.Name == "Backspace":
		e.wordBackspace()
	}
}

// --- typing ---

// Insert types s at the cursor; newlines and tabs in it act as Enter and
// Tab (a pasted block becomes lines, or fills table cells).
func (e *Editor) Insert(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	first := true
	startCol := e.Cur.Col // a pasted table's rows start in this column
	for s != "" {
		i := strings.IndexAny(s, "\n\t")
		part := s
		if i >= 0 {
			part = s[:i]
		}
		if part != "" {
			e.change(first && !strings.ContainsAny(s, "\n\t"))
			first = false
			start := e.Cur.Off
			a, b := splitAt(e.text(), e.Cur.Off)
			e.setText(a + part + b)
			e.Cur.Off += runes(part)
			if strings.Contains(part, " ") {
				e.shortcut(start)
			}
		}
		if i < 0 {
			break
		}
		if s[i] == '\n' {
			e.enter()
			if e.inTable() {
				e.Cur.Col = startCol
				e.Cur.Off = runes(e.text())
			}
		} else {
			e.tab(false)
		}
		s = s[i+1:]
	}
	e.goal = e.Cur.Off
}

// marks are the markdown starts that become a line's style.
var marks = []struct{ mark, block string }{
	{"### ", "h3"}, {"## ", "h2"}, {"# ", "h1"}, {"- ", "bullet"}, {"* ", "bullet"},
	{"> ", "quote"}, {"``` ", "code"}, {"[ ] ", "todo"}, {"[] ", "todo"},
}

// shortcut turns "# " and the like at a plain line's start into its
// style, when the text just inserted (from rune start) finished the mark.
func (e *Editor) shortcut(start int) {
	if e.inTable() || Block(*e.style()) != "" {
		return
	}
	text := e.text()
	for _, m := range marks {
		n := runes(m.mark)
		if strings.HasPrefix(text, m.mark) && start < n && n <= e.Cur.Off {
			e.setText(text[len(m.mark):])
			e.Cur.Off -= n
			*e.style() = SetBlock(*e.style(), m.block)
			return
		}
	}
}

func (e *Editor) insertLine(at int, l settings.DocLine) {
	e.Doc.Lines = slices.Insert(e.Doc.Lines, at, l)
}

func (e *Editor) enter() {
	l := e.line()
	if t := l.Table; t != nil {
		// The row below; past the last, a new one.
		if e.Cur.Row == len(t.Rows)-1 {
			e.change(false)
			t.Rows = append(t.Rows, settings.DocRow{Cells: make([]string, t.Cols)})
		}
		e.Cur.Row++
		e.Cur.Off = runes(e.text())
		return
	}
	e.change(false)
	blk := Block(l.Style)
	continues := blk == "bullet" || blk == "todo" || blk == "done" || blk == "quote" || blk == "code"
	if continues && blk != "code" && strings.TrimSpace(l.Text) == "" {
		l.Style = SetBlock(l.Style, "") // Enter on an empty item ends the list
		return
	}
	a, b := splitAt(l.Text, e.Cur.Off)
	l.Text = a
	next := settings.DocLine{Text: b}
	if continues {
		next.Style = blk
		if blk == "done" {
			next.Style = "todo"
		}
	}
	e.insertLine(e.Cur.Line+1, next)
	e.Cur = Pos{Line: e.Cur.Line + 1}
}

func (e *Editor) tab(back bool) {
	if t := e.line().Table; t != nil {
		if back {
			if e.Cur.Col > 0 {
				e.Cur.Col--
			} else if e.Cur.Row > 0 {
				e.Cur.Row, e.Cur.Col = e.Cur.Row-1, t.Cols-1
			}
		} else if e.Cur.Col < t.Cols-1 {
			e.Cur.Col++
		} else {
			if e.Cur.Row == len(t.Rows)-1 {
				e.change(false)
				t.Rows = append(t.Rows, settings.DocRow{Cells: make([]string, t.Cols)})
			}
			e.Cur.Row, e.Cur.Col = e.Cur.Row+1, 0
		}
		e.Cur.Off = runes(e.text())
		return
	}
	e.change(false)
	if back {
		n := len(e.line().Text) - len(strings.TrimLeft(e.line().Text, " "))
		n = min(n, 4)
		e.line().Text = e.line().Text[n:]
		e.Cur.Off = max(0, e.Cur.Off-n)
		return
	}
	a, b := splitAt(e.text(), e.Cur.Off)
	e.setText(a + "    " + b)
	e.Cur.Off += 4
}

func (e *Editor) backspace() {
	if e.Cur.Off > 0 {
		e.change(false)
		a, b := splitAt(e.text(), e.Cur.Off)
		r := []rune(a)
		e.setText(string(r[:len(r)-1]) + b)
		e.Cur.Off--
		return
	}
	l := e.line()
	if t := l.Table; t != nil {
		row := t.Rows[e.Cur.Row]
		empty := strings.Join(row.Cells, "") == ""
		switch {
		case empty && len(t.Rows) > 1:
			e.change(false)
			t.Rows = slices.Delete(t.Rows, e.Cur.Row, e.Cur.Row+1)
			if e.Cur.Row > 0 {
				e.Cur.Row--
				e.Cur.Col = t.Cols - 1
			} else {
				e.Cur.Col = 0
			}
			e.Cur.Off = runes(e.text())
		case empty && len(t.Rows) == 1:
			e.change(false)
			*l = settings.DocLine{} // the table's last, empty row: back to a line
			e.Cur = Pos{Line: e.Cur.Line}
		case e.Cur.Col > 0:
			e.Cur.Col--
			e.Cur.Off = runes(e.text())
		case e.Cur.Row > 0:
			e.Cur.Row, e.Cur.Col = e.Cur.Row-1, t.Cols-1
			e.Cur.Off = runes(e.text())
		default:
			e.toLineEnd(e.Cur.Line - 1)
		}
		return
	}
	if l.Style != "" {
		e.change(false)
		if Block(l.Style) != "" {
			l.Style = SetBlock(l.Style, "") // the style goes first
		} else {
			l.Style = ""
		}
		return
	}
	if e.Cur.Line == 0 {
		return
	}
	prev := &e.Doc.Lines[e.Cur.Line-1]
	if prev.Table != nil {
		e.change(false)
		if l.Text == "" {
			e.Doc.Lines = slices.Delete(e.Doc.Lines, e.Cur.Line, e.Cur.Line+1)
		}
		e.toLineEnd(e.Cur.Line - 1)
		return
	}
	e.change(false)
	off := runes(prev.Text)
	prev.Text += l.Text
	e.Doc.Lines = slices.Delete(e.Doc.Lines, e.Cur.Line, e.Cur.Line+1)
	e.Cur = Pos{Line: e.Cur.Line - 1, Off: off}
}

// toLineEnd moves to the end of line i (a table's last cell).
func (e *Editor) toLineEnd(i int) {
	if i < 0 {
		return
	}
	e.Cur.Line = i
	if t := e.line().Table; t != nil {
		e.Cur.Row, e.Cur.Col = len(t.Rows)-1, t.Cols-1
	} else {
		e.Cur.Row, e.Cur.Col = 0, 0
	}
	e.Cur.Off = runes(e.text())
}

func (e *Editor) del() {
	if e.Cur.Off < runes(e.text()) {
		e.change(false)
		a, b := splitAt(e.text(), e.Cur.Off)
		e.setText(a + string([]rune(b)[1:]))
		return
	}
	if e.inTable() || e.Cur.Line == len(e.Doc.Lines)-1 {
		return
	}
	next := e.Doc.Lines[e.Cur.Line+1]
	e.change(false)
	if next.Table != nil {
		if e.line().Text == "" {
			e.Doc.Lines = slices.Delete(e.Doc.Lines, e.Cur.Line, e.Cur.Line+1)
			e.Cur = Pos{Line: e.Cur.Line}
		}
		return
	}
	e.line().Text += next.Text
	e.Doc.Lines = slices.Delete(e.Doc.Lines, e.Cur.Line+1, e.Cur.Line+2)
}

func (e *Editor) wordBackspace() {
	if e.Cur.Off == 0 {
		e.backspace()
		return
	}
	end := e.Cur.Off
	e.wordLeft()
	e.change(false)
	a, _ := splitAt(e.text(), e.Cur.Off)
	_, b := splitAt(e.text(), end)
	e.setText(a + b)
}

// --- moving ---

func (e *Editor) left() {
	if e.Cur.Off > 0 {
		e.Cur.Off--
		return
	}
	if t := e.line().Table; t != nil {
		switch {
		case e.Cur.Col > 0:
			e.Cur.Col--
		case e.Cur.Row > 0:
			e.Cur.Row, e.Cur.Col = e.Cur.Row-1, t.Cols-1
		default:
			e.toLineEnd(e.Cur.Line - 1)
			return
		}
		e.Cur.Off = runes(e.text())
		return
	}
	e.toLineEnd(e.Cur.Line - 1)
}

func (e *Editor) right() {
	if e.Cur.Off < runes(e.text()) {
		e.Cur.Off++
		return
	}
	if t := e.line().Table; t != nil {
		switch {
		case e.Cur.Col < t.Cols-1:
			e.Cur.Col++
		case e.Cur.Row < len(t.Rows)-1:
			e.Cur.Row, e.Cur.Col = e.Cur.Row+1, 0
		default:
			e.toLineStart(e.Cur.Line + 1)
			return
		}
		e.Cur.Off = 0
		return
	}
	e.toLineStart(e.Cur.Line + 1)
}

func (e *Editor) toLineStart(i int) {
	if i >= len(e.Doc.Lines) {
		return
	}
	e.Cur = Pos{Line: i}
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

func (e *Editor) wordLeft() {
	r := []rune(e.text())
	i := min(e.Cur.Off, len(r))
	for i > 0 && !isWord(r[i-1]) {
		i--
	}
	for i > 0 && isWord(r[i-1]) {
		i--
	}
	e.Cur.Off = i
}

func (e *Editor) wordRight() {
	r := []rune(e.text())
	i := e.Cur.Off
	for i < len(r) && !isWord(r[i]) {
		i++
	}
	for i < len(r) && isWord(r[i]) {
		i++
	}
	e.Cur.Off = i
}

func (e *Editor) up() {
	if e.inTable() && e.Cur.Row > 0 {
		e.Cur.Row--
		e.Cur.Off = min(e.goal, runes(e.text()))
		return
	}
	if e.Cur.Line == 0 {
		e.Cur.Off = 0
		return
	}
	col := e.Cur.Col
	e.Cur.Line--
	if t := e.line().Table; t != nil {
		e.Cur.Row, e.Cur.Col = len(t.Rows)-1, min(col, t.Cols-1)
	} else {
		e.Cur.Row, e.Cur.Col = 0, 0
	}
	e.Cur.Off = min(e.goal, runes(e.text()))
}

func (e *Editor) down() {
	if t := e.line().Table; t != nil && e.Cur.Row < len(t.Rows)-1 {
		e.Cur.Row++
		e.Cur.Off = min(e.goal, runes(e.text()))
		return
	}
	if e.Cur.Line == len(e.Doc.Lines)-1 {
		if e.inTable() { // below a table at the end: a line to type on
			e.change(false)
			e.Doc.Lines = append(e.Doc.Lines, settings.DocLine{})
			e.Cur = Pos{Line: e.Cur.Line + 1}
			return
		}
		e.Cur.Off = runes(e.text())
		return
	}
	col := e.Cur.Col
	e.Cur.Line++
	if t := e.line().Table; t != nil {
		e.Cur.Row, e.Cur.Col = 0, min(col, t.Cols-1)
	} else {
		e.Cur.Row, e.Cur.Col = 0, 0
	}
	e.Cur.Off = min(e.goal, runes(e.text()))
}

// --- lines and rows ---

// moveLine swaps the cursor's line (or table row) with the one above or below.
func (e *Editor) moveLine(d int) {
	if t := e.line().Table; t != nil {
		j := e.Cur.Row + d
		if j < 0 || j >= len(t.Rows) {
			return
		}
		e.change(false)
		t.Rows[e.Cur.Row], t.Rows[j] = t.Rows[j], t.Rows[e.Cur.Row]
		e.Cur.Row = j
		return
	}
	j := e.Cur.Line + d
	if j < 0 || j >= len(e.Doc.Lines) {
		return
	}
	e.change(false)
	e.Doc.Lines[e.Cur.Line], e.Doc.Lines[j] = e.Doc.Lines[j], e.Doc.Lines[e.Cur.Line]
	e.Cur.Line = j
}

func (e *Editor) deleteLine() {
	e.change(false)
	if t := e.line().Table; t != nil {
		if len(t.Rows) > 1 {
			t.Rows = slices.Delete(t.Rows, e.Cur.Row, e.Cur.Row+1)
			return
		}
	}
	if len(e.Doc.Lines) == 1 {
		e.Doc.Lines[0] = settings.DocLine{}
		e.Cur = Pos{}
		return
	}
	e.Doc.Lines = slices.Delete(e.Doc.Lines, e.Cur.Line, e.Cur.Line+1)
	e.Cur = Pos{Line: e.Cur.Line}
	e.clamp()
	e.Cur.Off = min(e.goal, runes(e.text()))
}

func (e *Editor) duplicate() {
	e.change(false)
	if t := e.line().Table; t != nil {
		r := t.Rows[e.Cur.Row]
		t.Rows = slices.Insert(t.Rows, e.Cur.Row+1, settings.DocRow{Style: r.Style, Cells: slices.Clone(r.Cells)})
		e.Cur.Row++
		return
	}
	e.insertLine(e.Cur.Line+1, *e.line())
	e.Cur.Line++
}

// --- styles ---

// Styles a line (or table row) can have: one block, any flags.
var (
	Blocks = []string{"h1", "h2", "h3", "bullet", "todo", "done", "quote", "code"}
	Flags  = []string{"bold", "italic"}
)

// Block is the style's block kind ("" for a plain line).
func Block(style string) string {
	for _, f := range strings.Fields(style) {
		if slices.Contains(Blocks, f) {
			return f
		}
	}
	return ""
}

// Has reports whether style has flag.
func Has(style, flag string) bool { return slices.Contains(strings.Fields(style), flag) }

// SetBlock is style with its block replaced ("": none), in the one order
// godeep writes: block first, then flags.
func SetBlock(style, block string) string {
	return canon(block, flagsOf(style))
}

func flagsOf(style string) []string {
	var out []string
	for _, f := range strings.Fields(style) {
		if slices.Contains(Flags, f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func canon(block string, flags []string) string {
	var out []string
	if block != "" {
		out = append(out, block)
	}
	for _, f := range Flags { // a fixed order
		if slices.Contains(flags, f) {
			out = append(out, f)
		}
	}
	return strings.Join(out, " ")
}

func (e *Editor) setBlock(b string) {
	if e.inTable() && b != "" && b != "h1" && b != "h2" && b != "h3" {
		e.Note = "a table row can be a heading, bold or italic"
		return
	}
	e.change(false)
	*e.style() = SetBlock(*e.style(), b)
}

func (e *Editor) toggleBlock(b string) {
	if Block(*e.style()) == b {
		e.setBlock("")
	} else {
		e.setBlock(b)
	}
}

func (e *Editor) toggleTodo() {
	switch Block(*e.style()) {
	case "todo":
		e.setBlock("done")
	case "done":
		e.setBlock("todo")
	default:
		e.setBlock("todo")
	}
}

func (e *Editor) toggleFlag(f string) {
	e.change(false)
	s := e.style()
	fl := flagsOf(*s)
	if i := slices.Index(fl, f); i >= 0 {
		fl = slices.Delete(fl, i, i+1)
	} else {
		fl = append(fl, f)
	}
	*s = canon(Block(*s), fl)
}

// --- tables ---

// makeTable turns the line into a table ("a | b" or tab-separated text
// gives the first row's cells), or puts an empty 2x2 table after it.
func (e *Editor) makeTable() {
	if e.inTable() {
		e.Note = "tables don't go inside tables"
		return
	}
	e.change(false)
	l := e.line()
	cells := splitCells(l.Text)
	if len(cells) >= settings.MinTableCols {
		n := min(len(cells), settings.MaxTableCols)
		*l = settings.DocLine{Table: &settings.DocTable{Cols: n, Rows: []settings.DocRow{
			{Style: l.Style, Cells: cells[:n]}, {Cells: make([]string, n)},
		}}}
		e.Cur = Pos{Line: e.Cur.Line, Row: 1}
		return
	}
	t := settings.DocLine{Table: &settings.DocTable{Cols: 2, Rows: []settings.DocRow{
		{Cells: make([]string, 2)}, {Cells: make([]string, 2)},
	}}}
	if strings.TrimSpace(l.Text) == "" && l.Style == "" {
		*l = t
		e.Cur = Pos{Line: e.Cur.Line}
		return
	}
	e.insertLine(e.Cur.Line+1, t)
	e.Cur = Pos{Line: e.Cur.Line + 1}
}

func splitCells(s string) []string {
	sep := "\t"
	if !strings.Contains(s, sep) {
		sep = "|"
	}
	s = strings.TrimSpace(s)
	if sep == "|" {
		s = strings.TrimSuffix(strings.TrimPrefix(s, "|"), "|")
	}
	parts := strings.Split(s, sep)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func (e *Editor) tableKey(k Key) {
	t := e.line().Table
	if t == nil {
		if k.Name == "Backspace" {
			e.wordBackspace()
		}
		return
	}
	switch k.Name {
	case "Right", "Left":
		if t.Cols >= settings.MaxTableCols {
			e.Note = "a table has at most 64 columns"
			return
		}
		e.change(false)
		at := e.Cur.Col
		if k.Name == "Right" {
			at++
		}
		for i := range t.Rows {
			t.Rows[i].Cells = slices.Insert(t.Rows[i].Cells, at, "")
		}
		t.Cols++
		e.Cur.Col, e.Cur.Off = at, 0
	case "Down", "Up":
		e.change(false)
		at := e.Cur.Row
		if k.Name == "Down" {
			at++
		}
		t.Rows = slices.Insert(t.Rows, at, settings.DocRow{Cells: make([]string, t.Cols)})
		e.Cur.Row, e.Cur.Off = at, 0
	case "Backspace":
		e.change(false)
		for i := range t.Rows {
			t.Rows[i].Cells = slices.Delete(t.Rows[i].Cells, e.Cur.Col, e.Cur.Col+1)
		}
		t.Cols--
		if t.Cols < settings.MinTableCols {
			e.dissolve()
			return
		}
		e.Cur.Col = min(e.Cur.Col, t.Cols-1)
		e.Cur.Off = runes(e.text())
	}
}

// dissolve turns a one-column table back into lines: a SQLite table is
// only for more than one column.
func (e *Editor) dissolve() {
	t := e.line().Table
	var lines []settings.DocLine
	for _, r := range t.Rows {
		lines = append(lines, settings.DocLine{Text: strings.Join(r.Cells, ""), Style: r.Style})
	}
	at := e.Cur.Line + e.Cur.Row
	e.Doc.Lines = slices.Replace(e.Doc.Lines, e.Cur.Line, e.Cur.Line+1, lines...)
	e.Cur = Pos{Line: at}
	e.Note = "one column left: the table is lines again"
}
