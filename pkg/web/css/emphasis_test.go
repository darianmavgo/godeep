package css

import "testing"

func TestEmphasisMark(t *testing.T) {
	for val, want := range map[string]string{
		"none": "", "filled": "•", "open": "◦", "open circle": "○", "triangle open": "△", "sesame": "﹅", "filled double-circle": "◉",
		`"xy"`: "x", `'\25CF'`: "●", `""`: "", "red": "", "dot red": "•",
	} {
		if got := emphasisMark(val); got != want {
			t.Errorf("%s: %q, want %q", val, got, want)
		}
	}
}
