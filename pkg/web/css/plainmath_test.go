package css

import "testing"

func TestPlainMath(t *testing.T) {
	for _, c := range [][3]string{
		{"flex", "calc(1 + 1) 0 calc(100% - 10px)", "2 0 calc(100% - 10px)"}, // a length stays
		{"transform", "translate(calc(50% - 10px), 2px) rotate(calc(90deg / 2))", "translate(calc(50% - 10px), 2px) rotate(45deg)"},
		{"background-image", `url(calc(1).png), url("min(1, 2)")`, `url(calc(1).png), url("min(1, 2)")`},
		{"color", "rgb(from red calc(r / 2) g b)", "rgb(from red calc(r / 2) g b)"},
		{"width", "calc(10px * calc(1 + 1))", "calc(10px * calc(1 + 1))"},
		{"font-weight", "clamp(400, 1200, 5000)", "1000"}, {"opacity", "calc(50% * 3)", "100%"},
		{"z-index", "calc(-2.5)", "-2"}, {"z-index", "calc(infinity)", "2147483647"},
		{"opacity", "calc(1+1)", "calc(1+1)"}, // which is wrong without the spaces
		{"opacity", "calc(.1 + .2)", "0.3"}, {"opacity", "calc(10px / 40px)", "0.25"}, {"rotate", "atan2(1px, 1px)", "45deg"},
		{"transition-duration", "calc(100ms + .4s)", "0.5s"}, {"opacity", "calc(1", "calc(1"},
	} {
		if got := plainMath(c[0], c[1]); got != c[2] {
			t.Errorf("%s: %s becomes %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func FuzzPlainMath(f *testing.F) {
	f.Add("calc(1 + 2 * (3 - 1)) round(up, 1.5, 1) url(x) 'a\\")
	f.Fuzz(func(t *testing.T, s string) { plainMath("opacity", s) })
}
