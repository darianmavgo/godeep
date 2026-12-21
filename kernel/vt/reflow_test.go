package vt

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestReflowNarrow(t *testing.T) {
	term := New(80, 10)
	long := strings.Repeat("abcdefghij", 6) // 60 chars
	write(term, "\x1b[32m"+long+"\x1b[0m")

	term.Resize(40, 10)
	want := long[:40] + "\n" + long[40:]
	if got := term.Text(); got != want {
		t.Fatalf("after 80->40:\ngot:  %q\nwant: %q", got, want)
	}
	// Attributes must follow cells across the wrap boundary.
	if c := cell(term, 0, 1); c.R != 'a' || c.FG != 2 {
		t.Fatalf("row 1 col 0 cell = %+v, want 'a' with FG=2", c)
	}
	if x, y := cursor(term); x != 20 || y != 1 {
		t.Fatalf("cursor after narrow = (%d,%d), want (20,1)", x, y)
	}

	// Narrow further to 20 cols: 3 rows of 20 chars, cursor at deferred wrap on row 2.
	term.Resize(20, 10)
	want = long[:20] + "\n" + long[20:40] + "\n" + long[40:60]
	if got := term.Text(); got != want {
		t.Fatalf("after 40->20:\ngot:  %q\nwant: %q", got, want)
	}
	if x, y := cursor(term); x != 19 || y != 2 {
		t.Fatalf("cursor after 20-col narrow = (%d,%d), want (19,2)", x, y)
	}
	// Next character wraps onto row 3 without overwriting the last char of row 2.
	write(term, "Z")
	if got := term.Text(); got != want+"\nZ" {
		t.Fatalf("after typing Z: %q", got)
	}
}

func TestReflowWidenAndHardNewlines(t *testing.T) {
	term := New(40, 10)
	p1 := "The quick brown fox jumps over the lazy dog and keeps running past forty columns."
	exact40 := strings.Repeat("X", 40)
	write(term, p1+"\n"+exact40+"\nafter-hard-break\nshort")

	// At 40 cols, p1 occupies 3 rows (40+40+1), exact40 occupies 1 row with a hard break.
	term.Resize(80, 10)
	want := p1[:80] + "\n" + p1[80:] + "\n" + exact40 + "\nafter-hard-break\nshort"
	if got := term.Text(); got != want {
		t.Fatalf("after 40->80:\ngot:  %q\nwant: %q", got, want)
	}

	// Widen to 100 cols: p1 becomes a single line, exact40 still does NOT merge with after-hard-break.
	term.Resize(100, 10)
	want = p1 + "\n" + exact40 + "\nafter-hard-break\nshort"
	if got := term.Text(); got != want {
		t.Fatalf("after 80->100:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestReflowCursorRoundTrip(t *testing.T) {
	// 1. Mid-line cursor round-trip: 80 -> 10 -> 80.
	term := New(80, 10)
	line := "0123456789abcdefghijklmnopqrstuvwxyz" // 36 chars
	write(term, "header\n"+line)
	// Move cursor to index 23 ('n') on row 1.
	write(term, "\x1b[2;24H")
	if x, y := cursor(term); x != 23 || y != 1 {
		t.Fatalf("initial cursor = (%d,%d), want (23,1)", x, y)
	}

	term.Resize(10, 10)
	// Row 0: header, Row 1: 0..9, Row 2: a..j, Row 3: k..t (index 23 is col 3 on row 3).
	if x, y := cursor(term); x != 3 || y != 3 {
		t.Fatalf("narrow cursor = (%d,%d), want (3,3)", x, y)
	}

	term.Resize(80, 10)
	if x, y := cursor(term); x != 23 || y != 1 {
		t.Fatalf("restored cursor = (%d,%d), want (23,1)", x, y)
	}
	if got := term.Text(); got != "header\n"+line {
		t.Fatalf("round-trip text = %q", got)
	}

	// 2. Prompt with trailing space ("$ ") preserves cursor column after round-trip.
	pterm := New(40, 5)
	write(pterm, "$ ")
	pterm.Resize(20, 5)
	if x, y := cursor(pterm); x != 2 || y != 0 {
		t.Fatalf("prompt narrow cursor = (%d,%d), want (2,0)", x, y)
	}
	pterm.Resize(40, 5)
	if x, y := cursor(pterm); x != 2 || y != 0 {
		t.Fatalf("prompt widen cursor = (%d,%d), want (2,0)", x, y)
	}
	write(pterm, "ls")
	if got := pterm.Text(); got != "$ ls" {
		t.Fatalf("prompt text = %q, want %q", got, "$ ls")
	}

	// 3. Deferred-wrap cursor at exact right margin widens without overwriting last char.
	wterm := New(4, 4)
	write(wterm, "abcd")
	if x, y := cursor(wterm); x != 3 || y != 0 {
		t.Fatalf("before widen cursor = (%d,%d), want (3,0)", x, y)
	}
	wterm.Resize(10, 4)
	if x, y := cursor(wterm); x != 4 || y != 0 {
		t.Fatalf("after widen cursor = (%d,%d), want (4,0)", x, y)
	}
	write(wterm, "ef")
	if got := wterm.Text(); got != "abcdef" {
		t.Fatalf("after typing ef = %q, want %q", got, "abcdef")
	}
}

func TestReflowScrollback(t *testing.T) {
	term := New(10, 4)
	write(term, "0123456789\nabcdefghij\nklmnopqrst\nuvwxyz")
	if sb := term.Scrollback(); sb != 0 {
		t.Fatalf("initial scrollback = %d, want 0", sb)
	}

	// Narrow 10 -> 5 (height stays 4): 4 lines become 8 rows; top 4 move to scrollback.
	term.Resize(5, 4)
	if sb := term.Scrollback(); sb != 4 {
		t.Fatalf("scrollback after narrow = %d, want 4", sb)
	}
	if got := term.Text(); got != "klmno\npqrst\nuvwxy\nz" {
		t.Fatalf("live screen after narrow = %q", got)
	}
	if x, y := cursor(term); x != 1 || y != 3 {
		t.Fatalf("cursor after narrow = (%d,%d), want (1,3)", x, y)
	}

	// Verify scrollback rows via View(back) have the new width (5) and right text.
	term.View(4, func(s Screen) {
		if len(s.Rows) != 4 || len(s.Rows[0]) != 5 {
			t.Fatalf("scrolled view dims = %dx%d", len(s.Rows[0]), len(s.Rows))
		}
		if got := string(runes(s.Rows[0])); got != "01234" {
			t.Fatalf("scrollback row 0 = %q, want 01234", got)
		}
		if got := string(runes(s.Rows[1])); got != "56789" {
			t.Fatalf("scrollback row 1 = %q, want 56789", got)
		}
	})

	// Widen 5 -> 10 (height stays 4): all 4 logical lines come back onto the screen!
	term.Resize(10, 4)
	if sb := term.Scrollback(); sb != 0 {
		t.Fatalf("scrollback after widen = %d, want 0", sb)
	}
	want := "0123456789\nabcdefghij\nklmnopqrst\nuvwxyz"
	if got := term.Text(); got != want {
		t.Fatalf("live screen after widen:\ngot:  %q\nwant: %q", got, want)
	}
	if x, y := cursor(term); x != 6 || y != 3 {
		t.Fatalf("cursor after widen = (%d,%d), want (6,3)", x, y)
	}

	// View with stale large scrollOffset clamps safely without panicking.
	term.View(999, func(s Screen) {
		if len(s.Rows) != 4 {
			t.Fatalf("clamped view rows = %d, want 4", len(s.Rows))
		}
	})
}

func TestReflowScrollbackHistoryCap(t *testing.T) {
	term := New(80, 10)
	// Write enough long lines so narrowing to 20 cols exceeds History (2000).
	line := strings.Repeat("a", 60)
	for i := 0; i < 800; i++ {
		fmt.Fprintf(term, "%04d-%s\n", i, line)
	}
	term.Resize(20, 10)
	if sb := term.Scrollback(); sb > History {
		t.Fatalf("scrollback %d exceeded History %d", sb, History)
	}
	if sb := term.Scrollback(); sb != History {
		t.Fatalf("scrollback = %d, want %d", sb, History)
	}
	term.View(History, func(s Screen) {
		for i, r := range s.Rows {
			if len(r) != 20 {
				t.Fatalf("row %d len = %d, want 20", i, len(r))
			}
		}
	})
}

func TestReflowAltScreenDoesNotReflow(t *testing.T) {
	term := New(20, 4)
	write(term, "primary-long-line-12345") // wraps on primary screen: 20 + 3
	// Enter alternate screen (?1049h saves primary cursor).
	write(term, "\x1b[?1049h\x1b[H0123456789abcdefghij\nsecond-alt-line")

	// Narrow to 10 cols in alt screen: alt screen must crop, NOT reflow!
	term.Resize(10, 4)
	if got := term.Text(); got != "0123456789\nsecond-alt" {
		t.Fatalf("alt screen narrowed:\ngot:  %q\nwant: %q", got, "0123456789\nsecond-alt")
	}

	// Widen back to 20 cols in alt screen: cropped characters stay cropped (standard alt behavior).
	term.Resize(20, 4)
	if got := term.Text(); got != "0123456789\nsecond-alt" {
		t.Fatalf("alt screen widened:\ngot:  %q\nwant: %q", got, "0123456789\nsecond-alt")
	}

	// Exit alternate screen: primary screen was reflowed to 20 cols and kept all characters!
	write(term, "\x1b[?1049l")
	if got := term.Text(); got != "primary-long-line-12\n345" {
		t.Fatalf("primary after alt exit:\ngot:  %q\nwant: %q", got, "primary-long-line-12\n345")
	}
	// Now widen primary to 30 cols: primary reflows to one line.
	term.Resize(30, 4)
	if got := term.Text(); got != "primary-long-line-12345" {
		t.Fatalf("primary widened to 30:\ngot:  %q", got)
	}
}

func TestReflowSpacesAcrossWrap(t *testing.T) {
	term := New(10, 4)
	write(term, "hello     world")
	if got := term.Text(); got != "hello\nworld" {
		t.Fatalf("initial wrapped text = %q", got)
	}
	term.Resize(20, 4)
	if got := term.Text(); got != "hello     world" {
		t.Fatalf("widened text = %q, want %q", got, "hello     world")
	}
	term.Resize(10, 4)
	if got := term.Text(); got != "hello\nworld" {
		t.Fatalf("re-narrowed text = %q", got)
	}
}

func TestReflowConcurrentResizeAndWrite(t *testing.T) {
	term := New(40, 10)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			fmt.Fprintf(term, "line %d %s\n", i, strings.Repeat("x", 50))
		}
	}()
	go func() {
		defer wg.Done()
		widths := []int{20, 80, 15, 60, 40, 10}
		heights := []int{5, 12, 8, 20, 3, 10}
		for i := 0; i < 100; i++ {
			term.Resize(widths[i%len(widths)], heights[i%len(heights)])
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			term.View(i%15, func(s Screen) {
				if len(s.Rows) == 0 {
					return
				}
				w := len(s.Rows[0])
				for _, r := range s.Rows {
					if len(r) != w {
						t.Errorf("inconsistent row width %d != %d", len(r), w)
					}
				}
				if s.CursorX < 0 || s.CursorX >= w || s.CursorY < 0 || s.CursorY >= len(s.Rows) {
					t.Errorf("cursor out of bounds (%d,%d) for %dx%d", s.CursorX, s.CursorY, w, len(s.Rows))
				}
			})
		}
	}()
	wg.Wait()
}
