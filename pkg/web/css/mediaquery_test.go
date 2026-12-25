package css

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// What matchMedia says in Chromium 162, headless, in a window a bit under 800 by 600: the query,
// its media and whether it matches.
func TestMediaQueriesAsChromium(t *testing.T) {
	b, err := os.ReadFile("testdata/media_queries.json")
	if err != nil {
		t.Fatal(err)
	}
	var all [][3]any
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	on := Screen{W: 784, H: 490, Ratio: 1}
	for _, c := range all {
		q := c[0].(string)
		if got := MediaText(q); got != c[1] {
			t.Errorf("%q is written %q, not %q", q, got, c[1])
		}
		if got := on.Matches(q); got != c[2] {
			t.Errorf("%q matches: %v", q, got)
		}
	}
}

func FuzzMediaText(f *testing.F) {
	for _, s := range []string{"(width", "not (a) and b", "(1px<width<=2px), x(", "\\", "(\"", "(((a))) or (b)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		Screen{W: 800, H: 600}.Matches(s)
		if text := MediaText(s); len(s) < 100 && !strings.ContainsAny(s, "\"'\\\x00") && MediaText(text) != text {
			t.Errorf("%q is written %q, and that %q", s, text, MediaText(text))
		}
	})
}

// What @container finds in Chromium 162 in a box of 300 by 200: the condition and
// whether it holds.
func TestContainerQueriesAsChromium(t *testing.T) {
	b, err := os.ReadFile("testdata/container_queries.json")
	if err != nil {
		t.Fatal(err)
	}
	var all [][3]any
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		q := parseContainerQuery(c[0].(string))
		if got := !q.bad && q.holds(nil, &record{style: &Style{}, room: &room{w: 300, h: 200, known: true}}); got != c[1] && c[2] != nil {
			t.Errorf("%q holds: %v", c[0], got)
		}
	}
}
