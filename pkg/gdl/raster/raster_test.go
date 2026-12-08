package raster

import (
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
