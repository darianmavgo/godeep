package notes

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"godeep/apps/edit"
)

var t0 = time.Date(2026, 12, 8, 22, 40, 0, 0, time.Local)

func typeText(a *App, s string, at time.Time) {
	for _, r := range s {
		if r == '\n' {
			a.Key(edit.Key{Code: edit.Enter}, at)
		} else {
			a.Key(edit.Key{Rune: r}, at)
		}
	}
}

func key(c edit.Code) edit.Key { return edit.Key{Code: c} }

func TestTitleAndPreview(t *testing.T) {
	n := Note{Text: "\n  # Groceries \n\nmilk, eggs\nbread"}
	if n.Title() != "Groceries" || n.Preview() != "milk, eggs" {
		t.Fatalf("title %q preview %q", n.Title(), n.Preview())
	}
	if (Note{Text: " \n"}).Title() != "New note" {
		t.Fatal("blank note's title")
	}
}

// A first start has one empty note open; typing saves it a second after
// the last key, not before.
func TestAutosave(t *testing.T) {
	a := New(nil, 100, 30, t0)
	typeText(a, "Plan\nship the desktop", t0)
	a.Tick(t0.Add(AutosaveAfter / 2))
	if s, _ := a.Pending(); len(s) != 0 {
		t.Fatalf("saved too soon: %v", s)
	}
	a.Tick(t0.Add(AutosaveAfter))
	s, d := a.Pending()
	if len(s) != 1 || s[0].Text != "Plan\nship the desktop" || len(d) != 0 {
		t.Fatalf("save %v delete %v", s, d)
	}
	a.Tick(t0.Add(5 * AutosaveAfter))
	if s, _ := a.Pending(); len(s) != 0 {
		t.Fatalf("saved again with no change: %v", s)
	}
}

// An empty note is dropped when you leave it, and never stored.
func TestEmptyNoteDropped(t *testing.T) {
	old := Note{ID: "a", Text: "old", Updated: t0.Add(-time.Hour)}
	a := New([]Note{old}, 100, 30, t0)
	a.Key(key(edit.CtrlN), t0)
	if len(a.Notes()) != 2 {
		t.Fatalf("^N: %d notes", len(a.Notes()))
	}
	a.Key(key(edit.Escape), t0)
	a.Key(key(edit.Down), t0) // to "old": leaves the empty one
	if n := a.Notes(); len(n) != 1 || n[0].ID != "a" {
		t.Fatalf("notes %+v", n)
	}
	if s, d := a.Pending(); len(s)+len(d) != 0 {
		t.Fatalf("save %v delete %v", s, d)
	}
}

// The note changed last goes to the top; ^Q commits what's typed.
func TestOrderAndQuit(t *testing.T) {
	a := New([]Note{
		{ID: "x", Text: "first", Updated: t0.Add(-2 * time.Hour)},
		{ID: "y", Text: "second", Updated: t0.Add(-time.Hour)},
	}, 100, 30, t0)
	if a.Notes()[0].ID != "y" {
		t.Fatal("not newest first")
	}
	a.Key(key(edit.Down), t0) // select x
	a.Key(key(edit.Enter), t0)
	a.Key(key(edit.End), t0)
	typeText(a, "!", t0)
	if !a.Key(key(edit.CtrlQ), t0.Add(time.Millisecond)) {
		t.Fatal("^Q didn't quit")
	}
	s, _ := a.Pending()
	if len(s) != 1 || s[0].ID != "x" || s[0].Text != "first!" {
		t.Fatalf("save %+v", s)
	}
	if a.Notes()[0].ID != "x" {
		t.Fatal("changed note not on top")
	}
}

// ^D asks, a second ^D deletes; any other key in between cancels.
func TestDelete(t *testing.T) {
	a := New([]Note{{ID: "a", Text: "one", Updated: t0}, {ID: "b", Text: "two", Updated: t0.Add(-time.Minute)}}, 100, 30, t0)
	a.Key(key(edit.CtrlD), t0)
	a.Key(key(edit.Down), t0)
	a.Key(key(edit.Up), t0)
	a.Key(key(edit.CtrlD), t0)
	if len(a.Notes()) != 2 {
		t.Fatal("deleted without a second ^D in a row")
	}
	a.Key(key(edit.CtrlD), t0)
	_, d := a.Pending()
	if len(d) != 1 || d[0] != "a" || len(a.Notes()) != 1 || a.Notes()[0].ID != "b" {
		t.Fatalf("delete %v notes %+v", d, a.Notes())
	}
	a.Key(key(edit.CtrlD), t0)
	a.Key(key(edit.CtrlD), t0)
	_, d = a.Pending()
	if len(d) != 1 || len(a.Notes()) != 1 || a.Notes()[0].Text != "" {
		t.Fatalf("deleting the last note: delete %v notes %+v", d, a.Notes())
	}
}

// Typing in the list starts editing the selected note, and the list shows
// the title as it's typed.
func TestTypeFromListAndLiveTitle(t *testing.T) {
	a := New([]Note{{ID: "a", Text: "x", Updated: t0}}, 100, 30, t0)
	a.Key(key(edit.Escape), t0)
	a.Key(key(edit.CtrlN), t0)
	a.Key(key(edit.Escape), t0)
	typeText(a, "Hello", t0)
	rows, _, _, show := a.Screen()
	if !show || !strings.Contains(rows[1], "Hello") {
		t.Fatalf("cursor %v, row 1 %q", show, rows[1])
	}
}

var esc = regexp.MustCompile("\x1b\\[[0-9;]*m")

// Every row is exactly the terminal's width, whatever the size and text.
func TestScreenWidths(t *testing.T) {
	long := strings.Repeat("wide ✓ text ", 40)
	for _, sz := range [][2]int{{30, 6}, {80, 24}, {187, 53}, {40, 10}} {
		a := New([]Note{{ID: "a", Text: long + "\n" + long, Updated: t0}, {ID: "b", Text: "b", Updated: t0.AddDate(-1, 0, 0)}}, sz[0], sz[1], t0)
		for _, k := range []edit.Key{{}, key(edit.Escape), key(edit.CtrlD), key(edit.CtrlN)} {
			a.Key(k, t0)
			rows, r, c, _ := a.Screen()
			if len(rows) != sz[1] {
				t.Fatalf("%v: %d rows", sz, len(rows))
			}
			for i, row := range rows {
				if w := width(esc.ReplaceAllString(row, "")); w != sz[0] {
					t.Fatalf("%v row %d: width %d: %q", sz, i, w, row)
				}
			}
			if r < 0 || r >= sz[1] || c < 0 || c >= sz[0] {
				t.Fatalf("%v: cursor %d,%d", sz, r, c)
			}
		}
	}
}
