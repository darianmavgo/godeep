package content

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// What types a module may have, as import(), in an import, as an element, a worker
// and a worklet, from blob: and data: addresses. testdata/moduletype.txt is what
// Chromium 162 says for moduletype.html.
// The limit in the page is only for what never answers: on a busy computer a worker
// or worklet has taken 4 s to start.
func TestModuleTypes(t *testing.T) {
	src, err := os.ReadFile("testdata/moduletype.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/moduletype.txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", string(src), Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "DONE"); time.Sleep(time.Millisecond) {
		p.Tick()
		v, err := p.EvalV8(t.Context(), "log.join('\\n')")
		if err != nil {
			t.Fatal(err)
		}
		got = fmt.Sprint(v)
	}
	said := map[string]bool{}
	for _, l := range strings.Split(got, "\n") {
		said[l] = true
	}
	for _, l := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n") {
		if !said[l] {
			k, v, _ := strings.Cut(l, "\t")
			other := "nothing"
			for g := range said {
				if strings.HasPrefix(g, k+"\t") {
					other = g[len(k)+1:]
				}
			}
			t.Errorf("%s: %s, but %s in Chromium", k, other, v)
		}
	}
	const say = `Failed to load module script: Expected a JSON module script but the server responded with a MIME type of "text/css". Strict MIME type checking is enforced for module scripts per HTML spec.`
	heard := false
	for _, c := range p.ConsoleSnapshot() {
		heard = heard || c.Level == "error" && strings.Contains(c.Text, say)
	}
	if !heard {
		t.Error("the console doesn't say why")
	}
}
