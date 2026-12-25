package css

import (
	"image/color"
	"testing"
)

func TestProgressAndOpenClamp(t *testing.T) {
	for in, want := range map[string]string{
		"calc(progress(1, 0, 4) * 8)": "2", "progress(5, 0, 1)": "1", "progress(no-clamp 5, 0, 1)": "5", "progress(3, 3, 3)": "0", "progress(4, 3, 3)": "1",
		"clamp(none, 30, 20)": "20", "clamp(40, 30, none)": "40", "clamp(none, 5, none)": "5",
	} {
		if got := plainMath("flex-grow", in); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]float64{"clamp(none, 30px, 20px)": 20, "calc(progress(10px, 0px, 40px) * 100px)": 25, "clamp(1em, 2px, none)": 16} {
		if got, ok := evalMathFuncVP(in, 16, 0, 800, 600); !ok || got != want {
			t.Errorf("%s = %g %v, want %g", in, got, ok, want)
		}
	}
	if c, _, ok := ParseColor("rgb(from red clamp(3, r, none) g 7)"); !ok || c != (color.NRGBA{255, 0, 7, 255}) {
		t.Errorf("clamp in a color = %v %v", c, ok)
	}
	if l, ok := parseLen("1e9px"); !ok || l.Value != widest {
		t.Errorf("1e9px = %v %v", l, ok)
	}
}
