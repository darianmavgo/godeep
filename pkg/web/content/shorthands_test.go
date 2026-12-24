package content

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestComputedShorthands asks getComputedStyle for shorthands. The answers in
// testdata are Chromium 149's.
func TestComputedShorthands(t *testing.T) {
	page, err := os.ReadFile("testdata/shorthands.html")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/shorthands.txt")
	if err != nil {
		t.Fatal(err)
	}
	var asks, wants []string
	for line := range strings.Lines(string(data)) {
		if ask, want, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "="); ok {
			asks, wants = append(asks, ask), append(wants, want)
		}
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", string(page), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	list, _ := json.Marshal(asks)
	said, err := p.EvalV8(t.Context(), string(list)+`.map(a=>{const [id,p]=a.split(" ");return getComputedStyle(document.getElementById(id)).getPropertyValue(p)}).join("\n")`)
	got := strings.Split(said, "\n")
	if err != nil || len(got) != len(wants) || len(got) < 170 {
		t.Fatal(len(got), len(wants), err)
	}
	open := []string{"c offset"} // not as in Chromium yet: the path's text isn't put in order
	for i, want := range wants {
		if at := slices.Index(open, asks[i]); at >= 0 != (got[i] != want) {
			t.Errorf("%s is %q, want %q", asks[i], got[i], want)
		}
	}
}
