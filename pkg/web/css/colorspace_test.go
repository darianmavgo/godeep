package css

import (
	"image/color"
	"math"
	"os"
	"strings"
	"testing"
)

// The colors of testdata/colors.txt are what Chrome makes of them, or "no"
// where it refuses them, on text of rgb(20, 120, 220).
func TestColorsAsInChrome(t *testing.T) {
	file, err := os.ReadFile("testdata/colors.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(file), "\r", "")), "\n") {
		in, want, _ := strings.Cut(line, " => ")
		c, _, ok := parsePlainColor(in, false, color.NRGBA{20, 120, 220, 255})
		if want == "no" {
			if ok {
				t.Errorf("%s is %v, but Chrome refuses it", in, c)
			}
			continue
		}
		ref, isColor := parseTint(want, false, color.NRGBA{})
		r := ref.color()
		if far := func(a, b uint8) bool { return math.Abs(float64(a)-float64(b)) > 1 }; !ok || !isColor || far(c.R, r.R) || far(c.G, r.G) || far(c.B, r.B) || far(c.A, r.A) {
			t.Errorf("%s: %v %v, want %v", in, c, ok, r)
		}
	}
}

// Colors in the places where pages have them, with those that need the
// element's own.
func TestColorFunctionsInDeclarations(t *testing.T) {
	st := styleOf(t, `color: rgb(200 100 0); --half: 50%; background-color: color-mix(in srgb, currentcolor var(--half), white);
		border: 1px solid color-mix(in srgb, currentcolor 10%, transparent); fill: lab(50% 0 0);
		box-shadow: 0 1px 2px color-mix(in srgb, black 50%, transparent); background-image: linear-gradient(in oklab, lab(100% 0 0), color-mix(in srgb, red, blue))`)
	if want := (color.NRGBA{228, 178, 128, 255}); st.Background != want {
		t.Errorf("the background is %v, want %v", st.Background, want)
	}
	if want := (color.NRGBA{200, 100, 0, 26}); st.BorderColors[0] != want {
		t.Errorf("the border is %v, want %v", st.BorderColors[0], want)
	}
	if len(st.BoxShadows) != 1 || st.BoxShadows[0].Color != (color.NRGBA{0, 0, 0, 128}) {
		t.Errorf("the shadow is %v", st.BoxShadows)
	}
}

func FuzzParseColor(f *testing.F) {
	for _, s := range []string{"color-mix(in hsl, lab(1 2 3), red 20%)", "rgb(from red calc(r * 2) g b / alpha)", ")", "color(", "light-dark(red,)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { ParseColor(s) })
}

// The size of a drawing in its attributes can have a unit.
func TestSVGSizeInUnits(t *testing.T) {
	st := sheetStyle(t, "#x { font-size: 20px }", `<svg id=x width="1em" height="50%"></svg>`)
	if st.Width.Unit == UnitAuto || st.Height.Unit != UnitPercent {
		t.Errorf("width %+v and height %+v", st.Width, st.Height)
	}
}
