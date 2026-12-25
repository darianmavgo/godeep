package content

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// What a page hears when it changes under a mouse that rests, and what is
// :hover then. testdata/hover.txt is what Chromium 162 says for hover.html.
func TestHoverUnderRestingMouse(t *testing.T) {
	src, err := os.ReadFile("testdata/hover.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/hover.txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", string(src), Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.ShowMotion()
	p.LayoutBox(800, nil)
	p.MouseMove(10, 10)
	p.MouseMove(50, 270)
	got := ""
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "DONE"); time.Sleep(2 * time.Millisecond) {
		if dirty, _, _ := p.Tick(); dirty {
			p.LayoutBox(800, nil)
		}
		v, err := p.EvalV8(t.Context(), "log.join('\\n')")
		if err != nil {
			t.Fatal(err)
		}
		got = fmt.Sprint(v)
	}
	g, w := strings.Split(got, "\n"), strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n")
	for i := range max(len(g), len(w)) {
		a, b := "", ""
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Fatalf("line %d:\n%s\nChromium:\n%s\nall:\n%s", i+1, a, b, got)
		}
	}
	if !p.TakeUnder() {
		t.Error("TakeUnder says that nothing has changed")
	}
}
