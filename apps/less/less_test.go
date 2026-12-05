package less

import (
	"fmt"
	"strings"
	"testing"
)

func makeLines(n int) []byte {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	return []byte(b.String())
}

func feedString(p *Pager, s string) Action {
	var dec Decoder
	var act Action
	for i := 0; i < len(s); i++ {
		for _, k := range dec.Feed(s[i]) {
			act = p.Key(k)
			if act == Quit {
				return act
			}
		}
	}
	return act
}

func TestNavigation(t *testing.T) {
	p := New([]Doc{{Name: "test.txt", Text: makeLines(50)}}, Options{}, 40, 11) // 10 body rows

	rows, _, _ := p.Screen()
	if rows[0] != "line 001" || rows[9] != "line 010" {
		t.Fatalf("initial screen: got %q .. %q", rows[0], rows[9])
	}

	// Space: page down 10 lines -> line 011..020
	feedString(p, " ")
	rows, _, _ = p.Screen()
	if rows[0] != "line 011" {
		t.Fatalf("after space: got %q, want line 011", rows[0])
	}

	// b: page up 10 lines -> line 001
	feedString(p, "b")
	rows, _, _ = p.Screen()
	if rows[0] != "line 001" {
		t.Fatalf("after b: got %q, want line 001", rows[0])
	}

	// 5j: down 5 lines -> line 006
	feedString(p, "5j")
	rows, _, _ = p.Screen()
	if rows[0] != "line 006" {
		t.Fatalf("after 5j: got %q, want line 006", rows[0])
	}

	// G: jump to bottom -> line 041..050
	feedString(p, "G")
	rows, _, _ = p.Screen()
	if rows[0] != "line 041" || rows[9] != "line 050" {
		t.Fatalf("after G: got %q .. %q", rows[0], rows[9])
	}
	if !strings.Contains(rows[10], "(END)") {
		t.Fatalf("expected (END) status, got %q", rows[10])
	}

	// 25g: jump to line 25
	feedString(p, "25g")
	rows, _, _ = p.Screen()
	if rows[0] != "line 025" {
		t.Fatalf("after 25g: got %q, want line 025", rows[0])
	}

	// g: jump to top
	feedString(p, "g")
	rows, _, _ = p.Screen()
	if rows[0] != "line 001" {
		t.Fatalf("after g: got %q, want line 001", rows[0])
	}

	// q: quit
	if act := feedString(p, "q"); act != Quit {
		t.Fatalf("after q: got %v, want Quit", act)
	}
}

func TestSearchAndSmartCase(t *testing.T) {
	text := "alpha\nBeta\ngamma\nALPHA\ndelta\n"
	p := New([]Doc{{Name: "s.txt", Text: []byte(text)}}, Options{IgnoreCase: true}, 40, 4) // 3 body rows

	// Lowercase search with -i is case-insensitive -> matches "Beta"
	feedString(p, "/beta\r")
	rows, _, _ := p.Screen()
	if !strings.Contains(rows[0], "Beta") {
		t.Fatalf("expected Beta at top, got %q", rows[0])
	}

	// Forward search for alpha -> matches line 1 or 4; from row 1 ("Beta") it finds "ALPHA"
	feedString(p, "/alpha\r")
	rows, _, _ = p.Screen()
	if !strings.Contains(rows[0], "ALPHA") && !strings.Contains(rows[1], "ALPHA") {
		t.Fatalf("expected ALPHA visible, got %v", rows[:3])
	}

	// Reverse search with ?
	feedString(p, "?alpha\r")
	rows, _, _ = p.Screen()
	if !strings.Contains(rows[0], "alpha") {
		t.Fatalf("expected alpha at top after ?alpha, got %q", rows[0])
	}
}

func TestLineNumbersAndChop(t *testing.T) {
	long := "0123456789abcdefghij\nshort\n"
	p := New([]Doc{{Name: "w.txt", Text: []byte(long)}}, Options{LineNumbers: true, ChopLongLines: true}, 15, 5)

	rows, _, _ := p.Screen()
	// Gutter is "   1 " (5 cols), textW = 10 -> "0123456789"
	if rows[0] != "   1 0123456789" {
		t.Fatalf("chopped row 0: got %q", rows[0])
	}

	// Scroll right
	feedString(p, "l")
	rows, _, _ = p.Screen()
	if !strings.Contains(rows[0], "89abcdefgh") {
		t.Fatalf("after scroll right: got %q", rows[0])
	}

	// Toggle -S off (wrap mode)
	feedString(p, "-S")
	rows, _, _ = p.Screen()
	if rows[0] != "   1 0123456789" || rows[1] != "     abcdefghij" {
		t.Fatalf("wrapped rows: got %q and %q", rows[0], rows[1])
	}
}

func TestMultiFileAndHelp(t *testing.T) {
	docs := []Doc{
		{Name: "a.txt", Text: []byte("first file\n")},
		{Name: "b.txt", Text: []byte("second file\n")},
	}
	p := New(docs, Options{}, 60, 6)

	rows, _, _ := p.Screen()
	if rows[0] != "first file" {
		t.Fatalf("doc 0: got %q", rows[0])
	}

	feedString(p, ":n")
	rows, _, _ = p.Screen()
	if rows[0] != "second file" {
		t.Fatalf("after :n: got %q", rows[0])
	}

	feedString(p, ":p")
	rows, _, _ = p.Screen()
	if rows[0] != "first file" {
		t.Fatalf("after :p: got %q", rows[0])
	}

	// Open help and close it without quitting the pager.
	if act := feedString(p, "h"); act != Continue {
		t.Fatalf("h returned %v", act)
	}
	rows, _, _ = p.Screen()
	if !strings.Contains(rows[0], "SUMMARY OF LESS COMMANDS") {
		t.Fatalf("expected help header, got %q", rows[0])
	}
	if act := feedString(p, "q"); act != Continue {
		t.Fatalf("q in help should return Continue, got %v", act)
	}
	rows, _, _ = p.Screen()
	if rows[0] != "first file" {
		t.Fatalf("after leaving help: got %q", rows[0])
	}
}

func TestRawControlANSI(t *testing.T) {
	ansi := "\x1b[31mred\x1b[0m text\n"
	p := New([]Doc{{Name: "c.txt", Text: []byte(ansi)}}, Options{RawControl: true}, 40, 5)
	rows, _, _ := p.Screen()
	if !strings.Contains(rows[0], "\x1b[31mred\x1b[0m text") {
		t.Fatalf("expected ANSI preserved with -R, got %q", rows[0])
	}

	p2 := New([]Doc{{Name: "c.txt", Text: []byte(ansi)}}, Options{RawControl: false}, 40, 5)
	rows2, _, _ := p2.Screen()
	if rows2[0] != "red text" {
		t.Fatalf("expected ANSI stripped without -R, got %q", rows2[0])
	}
}

func TestParseArgs(t *testing.T) {
	opts, files, help, err := ParseArgs([]string{"-NRi", "+42", "--chop-long-lines", "--", "-file.txt"})
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}
	if help {
		t.Fatalf("unexpected help")
	}
	if !opts.LineNumbers || !opts.RawControl || !opts.IgnoreCase || !opts.ChopLongLines || opts.StartLine != 42 {
		t.Fatalf("unexpected opts: %+v", opts)
	}
	if len(files) != 1 || files[0] != "-file.txt" {
		t.Fatalf("unexpected files: %v", files)
	}

	_, _, help, err = ParseArgs([]string{"--help"})
	if err != nil || !help {
		t.Fatalf("expected help=true, err=nil; got %v, %v", help, err)
	}
}

func TestDecoderCSI(t *testing.T) {
	var d Decoder
	var got []Key
	for _, b := range []byte("\x1b[A\x1b[B\x1b[5~\x1b[6~\x1b[H\x1b[F") {
		got = append(got, d.Feed(b)...)
	}
	want := []Code{Up, Down, PageUp, PageDown, Home, End}
	if len(got) != len(want) {
		t.Fatalf("got %d keys, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Code != w {
			t.Fatalf("key %d: got %v, want %v", i, got[i].Code, w)
		}
	}
}
