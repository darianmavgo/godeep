package content

import (
	"os"
	"strings"
	"testing"
)

// ElementInternals and custom elements in forms. testdata/internals.txt is what
// Chromium 162 says for internals.js.
func TestElementInternals(t *testing.T) { asInChromium(t, "internals") }

// TestFieldsMoved: which form custom elements are told of, and whether they are disabled,
// when they or what they are in is put in, moved or replaced, also in fragments.
func TestFieldsMoved(t *testing.T) { asInChromium(t, "fieldsmoved") }

func asInChromium(t *testing.T, name string) {
	t.Helper()
	src, err := os.ReadFile("testdata/" + name + ".js")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	p := loadHTML(t, "<!doctype html><body></body>")
	v, err := p.EvalV8(t.Context(), string(src))
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(strings.TrimSpace(v), "\n"), strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n")
	for i := range max(len(g), len(w)) {
		a, b := "nothing", "nothing"
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if strings.TrimSpace(a) != strings.TrimSpace(b) {
			t.Fatalf("%d: %q, but %q in Chromium", i, a, b)
		}
	}
}
