package content

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// TestNavigation shows the pages testdata/navigation*.html, which go to and fro
// in their own documents and in a frame, and compares what they hear of it with
// what Chromium 162 tells them (the .txt of each).
func TestNavigation(t *testing.T) {
	for _, c := range []struct {
		name string
		but  map[int][2]string // lines that differ: Chromium's part, ours
	}{
		{"navigation", map[int][2]string{
			1:   {`["replace"`, `["push"`}, // Chromium was started with the address
			164: {"other.html?z#link", "navigation.html"},
		}},
		{"navigation-frames", map[int][2]string{
			24: {"traverse navigation2.html?r", "traverse navigation0.html?s"},
		}},
		{"navigation-left", nil},
	} {
		t.Run(c.name, func(t *testing.T) { asChromium(t, c.name, c.but) })
	}
}

// asChromium shows testdata/NAME.html, which ends with the line "end" in #o, and
// compares that with NAME.txt, what the page says in Chromium 162. but is lines
// that differ: Chromium's part, ours.
func asChromium(t *testing.T, name string, but map[int][2]string) {
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	defer srv.Close()
	b, err := os.ReadFile("testdata/" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(string(b)), "\r", ""), "http://127.0.0.1:8137", srv.URL)
	p, err := LoadWithOptions(t.Context(), srv.URL+"/"+name+".html", Options{Fetcher: fetch.New(), WallClock: true, Settle: time.Millisecond, ViewportWidth: 1000, ViewportHeight: 700})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(time.Minute); time.Now().Before(end) && !strings.HasSuffix(got, "\nend"); time.Sleep(3 * time.Millisecond) {
		p.LayoutBox(1000, nil)
		p.Tick()
		if got, err = p.EvalV8(t.Context(), `document.getElementById("o").textContent`); err != nil {
			t.Fatal(err)
		}
	}
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) {
			t.Fatalf("%d lines, Chromium has %d:\n%s\n%v", len(g), len(w), got, p.Console)
		}
		if b, ok := but[i+1]; ok {
			w[i] = strings.Replace(w[i], b[0], b[1], 1)
		}
		if g[i] != w[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, g[i], w[i])
		}
	}
}

// TestFocus: what a script can give the focus to, how far that scrolls, and what
// :disabled matches.
func TestFocus(t *testing.T) { asChromium(t, "focus", nil) }
