package doc

import (
	"strings"
	"testing"
)

func feed(s string) []Key {
	var d Decoder
	var out []Key
	for i := 0; i < len(s); i++ {
		out = append(out, d.Feed(s[i])...)
	}
	return append(out, d.Flush()...)
}

func TestDecoder(t *testing.T) {
	got := feed("a\r\t\x7f\x13\x1b[A\x1b[1;5C\x1b[1;3B\x1b[1;7D\x1b[3~\x1b[Z\x1bl\x1b2é\x1b")
	want := []Key{{Rune: 'a'}, {Name: "Enter"}, {Name: "Tab"}, {Name: "Backspace"}, {Rune: 's', Ctrl: true},
		{Name: "Up"}, {Name: "Right", Ctrl: true}, {Name: "Down", Alt: true}, {Name: "Left", Ctrl: true, Alt: true},
		{Name: "Delete"}, {Name: "Tab", Shift: true}, {Rune: 'l', Ctrl: true, Shift: true}, {Rune: '2', Ctrl: true},
		{Rune: 'é'}, {Name: "Escape"}}
	if len(got) != len(want) {
		t.Fatalf("%d keys: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestScreen(t *testing.T) {
	e := newEd()
	typ(e, "# Hi")
	keys(e, "Enter")
	typ(e, "body")
	v := e.Layout(func(string) int { return 40 })
	out, r, c := Screen(v, len(e.Doc.Lines), 40, 4, 0, "doc")
	if len(out) != 4 || !strings.Contains(out[0], "\x1b[1;4mHi") || !strings.Contains(out[1], "  2  ") || r != 1 || c != 5+4 {
		t.Fatalf("%q %d %d", out, r, c)
	}
	if Scroll(0, 10, 5, 20) != 6 || Scroll(6, 2, 5, 20) != 2 {
		t.Fatal("scroll")
	}
}

func FuzzDecoder(f *testing.F) {
	f.Add([]byte("\x1b[1;5A\x1b\x1b[99~\xff\xe2\x82"))
	f.Fuzz(func(t *testing.T, b []byte) {
		var d Decoder
		for _, c := range b {
			d.Feed(c)
		}
		d.Flush()
		if len(d.buf) != 0 {
			t.Fatalf("left %q", d.buf)
		}
	})
}
