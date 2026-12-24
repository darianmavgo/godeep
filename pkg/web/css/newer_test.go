package css

import "testing"

// The computed values are Chromium's.
func TestNewerComputed(t *testing.T) {
	for _, c := range [][3]string{
		{"text-indent", "20px hanging", "20px hanging"}, {"text-indent", "each-line hanging 2em", "32px hanging each-line"}, {"text-indent", "10% each-line", "10% each-line"},
		{"empty-cells", "hide", "hide"}, {"field-sizing", "content", "content"}, {"-webkit-text-stroke-width", "thin", "0.333333px"},
		{"-webkit-text-stroke-width", "2px", "2px"}, {"-webkit-text-stroke-width", "medium", "1px"}, {"-webkit-text-stroke-color", "red", "rgb(255, 0, 0)"},
		{"-webkit-text-stroke-color", "initial", "rgb(0, 0, 0)"},
	} {
		if got := styleOf(t, c[0]+":"+c[1]).Computed(c[0], nil); got != c[2] {
			t.Errorf("%s: %s is %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
