package css

import "testing"

func TestCornerShape(t *testing.T) {
	for _, c := range [][3]string{
		{"corner-shape:squircle", "corner-top-left-shape", "superellipse(2)"},
		{"corner-shape:bevel round", "corner-bottom-left-shape", "superellipse(1)"},
		{"corner-shape:bevel round scoop", "corner-bottom-right-shape", "superellipse(-1)"},
		{"corner-shape:superellipse(calc(1 / 2)) notch", "corner-bottom-right-shape", "superellipse(0.5)"},
		{"corner-shape:notch", "corner-top-right-shape", "superellipse(-infinity)"},
		{"corner-top-shape:bevel scoop", "corner-top-right-shape", "superellipse(-1)"},
		{"corner-shape:bevel;corner-shape:oval", "corner-top-right-shape", "superellipse(0)"},
		{"--s:scoop;corner-shape:var(--s)", "corner-bottom-left-shape", "superellipse(-1)"},
		{"corner-end-end-shape:square", "corner-bottom-right-shape", "superellipse(infinity)"},
	} {
		if got := styleOf(t, c[0]).Computed(c[1], nil); got != c[2] {
			t.Errorf("%s: %s is %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
