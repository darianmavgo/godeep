package content

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestCalculatedNumbers has calculations in properties that take plain
// numbers, angles, times and percentages, with Chromium 149's computed values.
func TestCalculatedNumbers(t *testing.T) {
	data, err := os.ReadFile("testdata/calcnumbers.txt")
	if err != nil {
		t.Fatal(err)
	}
	var asks [][2]string
	var wants []string
	for line := range strings.Lines(string(data)) {
		decl, want, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if prop, val, good := strings.Cut(decl, ": "); ok && good {
			asks, wants = append(asks, [2]string{prop, val}), append(wants, want)
		}
	}
	list, _ := json.Marshal(asks)
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>:root{--w:700;--n:2}</style><div id=p style="display:flex"><div id=d>x</div></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	said, err := p.EvalV8(t.Context(), string(list)+`.map(([p,v])=>{d.removeAttribute('style');d.style.position='relative';d.style.setProperty(p,v);return getComputedStyle(d).getPropertyValue(p)}).join('\n')`)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(said, "\n")
	if len(got) != len(wants) || len(got) < 80 {
		t.Fatalf("%d answers to %d", len(got), len(wants))
	}
	// What isn't as in Chromium yet, for reasons of its own.
	open := map[string]string{
		"flex: calc(1 + 1) 0 0px": "shorthands have no computed value", "flex: calc(1 + 1)": "shorthands have no computed value",
		"grid-column: span calc(var(--n))": "shorthands have no computed value", "grid-column: calc(var(--n) + 1) / span max(1,2)": "shorthands have no computed value",
		"background-color: oklch(calc(.5) .1 calc(10 * 3))": "colors are kept as sRGB",
		"animation-delay: calc(-1 * .5s)":                   "times without an animation's name aren't kept",
		"stroke-width: calc(1 + 1)":                         "it is written as 2px, not calc(2px)",
	}
	for i, want := range wants {
		if why := open[asks[i][0]+": "+asks[i][1]]; why != "" {
			if got[i] == want {
				t.Errorf("%s: %s is right now, though noted as open: %s", asks[i][0], asks[i][1], why)
			}
			continue
		}
		if got[i] != want {
			t.Errorf("%s: %s is %q, want %q", asks[i][0], asks[i][1], got[i], want)
		}
	}
}
