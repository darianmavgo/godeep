package css

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The answers are those of Chromium 162 when a script sets the property and reads it
// back: property, value, answer. Those it refuses have "".
func TestCalcText(t *testing.T) {
	b, err := os.ReadFile("testdata/calctext.json")
	if err != nil {
		t.Fatal(err)
	}
	var all [][3]string
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, c := range all {
		if c[2] == "" || strings.Contains(c[1], "var(") || strings.HasPrefix(c[1], "cubic-bezier") {
			continue
		}
		if got := CalcText(c[1]); got != c[2] {
			if bad++; bad <= 40 {
				t.Errorf("%s: %s\n got %s\nwant %s", c[0], c[1], got, c[2])
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(all))
	}
}

func FuzzCalcText(f *testing.F) {
	for _, s := range []string{"calc(1px + 2em)", "clamp(none, 1em, 2px)", "anchor(--a left, calc(1px", "round(up,", "calc(/*", "calc-size(auto, size)"} {
		f.Add(s)
	}
	f.Add("AnChor(\xef")
	f.Fuzz(func(t *testing.T, s string) {
		if a := CalcText(s); len(s) < 100 && CalcText(a) == "" && a != "" {
			t.Errorf("%q", s)
		}
	})
}
