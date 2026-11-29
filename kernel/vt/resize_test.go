package vt

import (
	"strings"
	"testing"
)

func TestResize(t *testing.T) {
	term := New(10, 4)
	term.Write([]byte("line1\r\nline2\r\nline3\r\nlong-line-x"))
	// wider and taller: text stays, cursor stays
	term.Resize(20, 6)
	if c, r := term.Size(); c != 20 || r != 6 {
		t.Fatalf("size %dx%d", c, r)
	}
	if got := text(term); got != "line2\nline3\nlong-line-\nx" {
		t.Fatalf("after growing: %q", got)
	}
	// shorter than the cursor row: top lines scroll into history
	term.Resize(6, 2)
	if got := text(term); got != "long-l\nx" {
		t.Fatalf("after shrinking: %q", got)
	}
	if n := term.Scrollback(); n != 3 { // line1 (scrolled before), line2, line3
		t.Fatalf("scrollback %d, want 3", n)
	}
	term.View(0, func(s Screen) {
		if s.CursorY != 1 || len(s.Rows) != 2 || len(s.Rows[0]) != 6 || len(s.Dirty) != 2 || !s.Dirty[0] {
			t.Fatalf("screen %+v", s)
		}
	})
	// writing after a resize wraps at the new width
	term.Write([]byte("\r\nabcdefgh"))
	if got := text(term); got != "abcdef\ngh" {
		t.Fatalf("wrap at new width: %q", got)
	}
	term.Resize(0, 0) // clamped to 1x1
	if c, r := term.Size(); c != 1 || r != 1 {
		t.Fatalf("size %dx%d", c, r)
	}
}

func text(t *Term) string { return strings.TrimRight(t.Text(), "\n") }
