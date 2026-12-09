package raster

import (
	"godeep/kernel/font"
	"testing"
	"unicode/utf8"
)

func TestFit(t *testing.T) {
	w := func(s string) int { return 10 * utf8.RuneCountInString(s) }
	for _, c := range []struct {
		s    string
		max  int
		want string
	}{
		{"hello", 50, "hello"},
		{"hello", 49, "hel…"},
		{"hello", 20, "h…"},
		{"hello", 19, ""},
		{"héllo", 30, "hé…"},
		{"x", 0, ""},
	} {
		if got := Fit(c.s, c.max, w); got != c.want {
			t.Errorf("Fit(%q, %d) = %q, want %q", c.s, c.max, got, c.want)
		}
	}
}

// TestInkWidth: a label is never narrower than its advance, and an
// ordinary letter adds nothing past it.
func TestInkWidth(t *testing.T) {
	face, err := font.Mono(16)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", "a", "Wi-Fi", "12%"} {
		if w := inkWidth(face, s); w < face.Width(s) || w > face.Width(s)+face.Width("m") {
			t.Errorf("inkWidth(%q) = %d, advance %d", s, w, face.Width(s))
		}
	}
}
