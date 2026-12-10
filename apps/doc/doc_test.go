package doc

import (
	"strings"
	"testing"

	"godeep/pkg/settings"
)

func newEd() *Editor { return New(&settings.Doc{ID: 1, Title: "t", Lines: []settings.DocLine{{}}}) }

func typ(e *Editor, s string) {
	for _, r := range s {
		e.Key(Key{Rune: r})
	}
}

func keys(e *Editor, names ...string) {
	for _, n := range names {
		e.Key(Key{Name: n})
	}
}

func texts(e *Editor) string {
	var out []string
	for _, l := range e.Doc.Lines {
		if l.Table != nil {
			var rows []string
			for _, r := range l.Table.Rows {
				rows = append(rows, strings.Join(r.Cells, "|"))
			}
			out = append(out, "["+strings.Join(rows, "/")+"]")
		} else {
			out = append(out, l.Style+":"+l.Text)
		}
	}
	return strings.Join(out, "\n")
}

// Enter makes a row per line; Backspace at a start joins them back.
func TestLinesAreRows(t *testing.T) {
	e := newEd()
	typ(e, "hello world")
	keys(e, "Left", "Left", "Left", "Left", "Left", "Enter")
	if got := texts(e); got != ":hello \n:world" || e.Cur != (Pos{Line: 1}) {
		t.Fatalf("split %q %+v", got, e.Cur)
	}
	keys(e, "Backspace")
	if got := texts(e); got != ":hello world" || e.Cur.Off != 6 {
		t.Fatalf("join %q %+v", got, e.Cur)
	}
	keys(e, "End", "Enter")
	typ(e, "two")
	keys(e, "Up")
	if e.Cur.Line != 0 || e.Cur.Off != 3 {
		t.Fatalf("up keeps the column: %+v", e.Cur)
	}
	if !e.Dirty {
		t.Fatal("not dirty")
	}
}

// Markdown marks become the hidden style; lists continue and end.
func TestStyles(t *testing.T) {
	e := newEd()
	typ(e, "# Title")
	if l := e.Doc.Lines[0]; l.Style != "h1" || l.Text != "Title" {
		t.Fatalf("heading %+v", l)
	}
	keys(e, "Enter")
	typ(e, "- one")
	keys(e, "Enter")
	typ(e, "two")
	keys(e, "Enter", "Enter") // empty item: ends the list
	typ(e, "after")
	if got := texts(e); got != "h1:Title\nbullet:one\nbullet:two\n:after" {
		t.Fatalf("list %q", got)
	}
	e.Key(Key{Rune: 'b', Ctrl: true})
	e.Key(Key{Rune: '2', Ctrl: true})
	if e.Doc.Lines[3].Style != "h2 bold" {
		t.Fatalf("style %q", e.Doc.Lines[3].Style)
	}
	keys(e, "Home", "Backspace") // the block goes first, then the flags
	if e.Doc.Lines[3].Style != "bold" {
		t.Fatalf("after backspace %q", e.Doc.Lines[3].Style)
	}
	if SetBlock("italic bold h3", "quote") != "quote bold italic" || Block("bold todo") != "todo" || !Has("h1 italic", "italic") {
		t.Fatal("style helpers")
	}
}

// Tables: Enter goes down a row (a new one at the end), Tab across cells,
// one column left makes lines again.
func TestTables(t *testing.T) {
	e := newEd()
	typ(e, "name | when")
	e.Key(Key{Rune: 't', Ctrl: true})
	if tb := e.Doc.Lines[0].Table; tb == nil || tb.Cols != 2 || tb.Rows[0].Cells[1] != "when" || e.Cur.Row != 1 {
		t.Fatalf("table from text: %q %+v", texts(e), e.Cur)
	}
	typ(e, "ship")
	keys(e, "Tab")
	typ(e, "friday")
	keys(e, "Tab") // past the last cell: a new row
	typ(e, "test")
	keys(e, "Up", "Enter") // the existing row below
	if e.Cur.Row != 2 {
		t.Fatalf("enter moved to %+v", e.Cur)
	}
	keys(e, "Enter") // past the last row: a new one
	if got := texts(e); got != "[name|when/ship|friday/test|/|]" {
		t.Fatalf("rows %q", got)
	}
	e.Key(Key{Name: "Right", Ctrl: true, Alt: true})
	if e.Doc.Lines[0].Table.Cols != 3 || e.Cur.Col != 1 {
		t.Fatalf("add column %+v", e.Cur)
	}
	e.Key(Key{Name: "Enter", Shift: true})
	typ(e, "below")
	if len(e.Doc.Lines) != 2 || e.Doc.Lines[1].Text != "below" {
		t.Fatalf("shift+enter %q", texts(e))
	}
	keys(e, "Up") // the table's last row, first column
	e.Key(Key{Name: "Backspace", Ctrl: true, Alt: true})
	e.Key(Key{Name: "Backspace", Ctrl: true, Alt: true})
	if got := texts(e); got != ":when\n:friday\n:\n:\n:below" {
		t.Fatalf("dissolve %q", got)
	}
	e.Key(Key{Rune: 't', Ctrl: true}) // on a line with words: a table after it
	e.Key(Key{Rune: 't', Ctrl: true}) // in a table: refused
	if e.Note == "" || e.Doc.Lines[e.Cur.Line].Table == nil {
		t.Fatalf("nested table: %q", e.Note)
	}
}

func TestUndo(t *testing.T) {
	e := newEd()
	typ(e, "abc")
	keys(e, "Enter")
	typ(e, "def")
	e.Key(Key{Rune: 'z', Ctrl: true})
	if texts(e) != ":abc\n:" {
		t.Fatalf("undo typing %q", texts(e))
	}
	e.Key(Key{Rune: 'z', Ctrl: true})
	if texts(e) != ":abc" {
		t.Fatalf("undo enter %q", texts(e))
	}
	e.Key(Key{Rune: 'z', Ctrl: true, Shift: true})
	e.Key(Key{Rune: 'y', Ctrl: true})
	if texts(e) != ":abc\n:def" {
		t.Fatalf("redo %q", texts(e))
	}
}

func TestPaste(t *testing.T) {
	e := newEd()
	e.Insert("# Pasted title\n- item\nplain # not")
	if got := texts(e); got != "h1:Pasted title\nbullet:item\nbullet:plain # not" {
		t.Fatalf("pasted marks %q", got)
	}
	e = newEd()
	e.Insert("one\r\ntwo\nthree")
	if texts(e) != ":one\n:two\n:three" || e.Cur != (Pos{Line: 2, Off: 5}) {
		t.Fatalf("%q %+v", texts(e), e.Cur)
	}
	keys(e, "Enter")
	e.Key(Key{Rune: 't', Ctrl: true})
	e.Insert("a\tb\nc\td")
	if got := texts(e); got != ":one\n:two\n:three\n[a|b/c|d]" {
		t.Fatalf("paste into table %q", got)
	}
}

func TestLayoutAndClick(t *testing.T) {
	e := newEd()
	typ(e, "- the quick brown fox")
	keys(e, "Enter", "Enter")
	e.Key(Key{Rune: 't', Ctrl: true})
	typ(e, "a")
	keys(e, "Tab")
	typ(e, "longer cell")
	v := e.Layout(func(string) int { return 12 })
	var got []string
	for _, r := range v.Rows {
		got = append(got, r.Text)
	}
	want := []string{"• the quick ", "  brown fox", "a     longer cell", ""}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows %q", got)
	}
	if v.CurRow != 2 || v.CurColumn != 6+11 {
		t.Fatalf("cursor %d,%d", v.CurRow, v.CurColumn)
	}
	e.Click(v, 1, 4) // "br|own": the row starts at rune 10
	if e.Cur != (Pos{Line: 0, Off: 12}) {
		t.Fatalf("click text %+v", e.Cur)
	}
	e.Click(v, 2, 8)
	if e.Cur != (Pos{Line: 1, Col: 1, Off: 2}) {
		t.Fatalf("click cell %+v", e.Cur)
	}
	e.Grid = true
	v = e.Layout(func(string) int { return 80 })
	if v.Rows[1].Text != "┌─────┬─────────────┐" || v.Rows[2].Text != "│ a   │ longer cell │" || !v.Rows[3].Border {
		t.Fatalf("grid %q", []string{v.Rows[1].Text, v.Rows[2].Text})
	}
}

func TestTitle(t *testing.T) {
	e := newEd()
	if e.Title() != "t" {
		t.Fatal(e.Title())
	}
	typ(e, "  My plans  ")
	if e.Title() != "My plans" {
		t.Fatal(e.Title())
	}
}

// No key sequence leaves the cursor outside the document.
func FuzzKeys(f *testing.F) {
	f.Add([]byte("ab\x01\x02t\x03\x04\x05"))
	f.Fuzz(func(t *testing.T, b []byte) {
		e := newEd()
		names := []string{"Enter", "Backspace", "Delete", "Left", "Right", "Up", "Down", "Home", "End", "Tab", "PageUp", "PageDown"}
		for i, c := range b {
			k := Key{}
			switch {
			case c < 16:
				k.Name = names[int(c)%len(names)]
			case c < 32:
				k.Rune = rune("tzyb0123lqcxkdgi"[c-16])
				k.Ctrl = true
				k.Shift = i%3 == 0
			case c < 40:
				k.Name = []string{"Left", "Right", "Up", "Down", "Backspace"}[int(c-32)%5]
				k.Ctrl, k.Alt = true, true
			default:
				k.Rune = rune(c)
			}
			e.Key(k)
			if err := settings.CheckDoc(e.Doc); err != nil {
				t.Fatalf("after %+v: %v", k, err)
			}
			e.Layout(func(string) int { return 10 })
		}
	})
}
