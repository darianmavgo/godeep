package css

import (
	"strings"
	"testing"
)

// What Chromium 162 answered in a window of 1264×900 with a pixel of the screen for
// each CSS pixel: the query, how it writes it, and whether it holds.
var mediaAnswers = []struct {
	query, text string
	holds       bool
}{
	{"", "", true},
	{" ,", "not all, not all", false},
	{"screen, tv ,, #x", "screen, tv, not all, not all", true},
	{"all and", "not all", false},
	{"layer", "not all", false},
	{"screen and(color)", "not all", false},
	{"NOT screen AND (min-width: 10PX)", "not screen and (min-width: 10px)", false},
	{"(min-width:100px", "(min-width: 100px)", true},
	{"( 10px<width<=9000px )", "(10px < width <= 9000px)", true},
	{"(10px < width > 5px)", "(10px < width > 5px)", false},
	{"(width: calc(10px + 5px))", "(width: calc(15px))", false},
	{"(foo)", "(foo)", false},
	{"not (foo)", "not (foo)", false},
	{"(foo) or (color)", "(foo) or (color)", true},
	{"(foo) and (color)", "(foo) and (color)", false},
	{"((color))", "((color))", true},
	{"f(x)", "f(x)", false},
	{"(min-aspect-ratio:1)", "(min-aspect-ratio: 1 / 1)", true},
	{"(resolution < 3dpcm)", "(resolution < 3dpcm)", false},
	{"(-webkit-device-pixel-ratio:1)", "(-webkit-device-pixel-ratio: 1)", true},
	{"(min-color)", "(min-color)", false},
	{"(grid:0)", "(grid: 0)", true},
	{"(width: 100)", "(width: 100)", false},
	{"(width>-1px)", "(width > -1px)", true},
	{"(min-width: 1.50px)", "(min-width: 1.5px)", true},
	{"(width) /* x */ and (height)", "(width) and (height)", true},
	{"(width) and (height) or (color)", "not all", false},
	{"all and (max-width: 1e3px)", "(max-width: 1000px)", false},
	{"(scan)", "(scan)", false},
}

func TestMediaAsChromium(t *testing.T) {
	on := Screen{W: 1264, H: 900, Ratio: 1}
	for _, c := range mediaAnswers {
		if holds, text := on.Media(c.query); holds != c.holds || text != c.text {
			t.Errorf("%q: %q %v, want %q %v", c.query, text, holds, c.text, c.holds)
		}
	}
}

func TestSizes(t *testing.T) {
	on := Screen{W: 1000, H: 700, Ratio: 1}
	for in, want := range map[string]float64{
		"": 1000, "50vw": 500, "10px, 20px": 10, "(max-width: 600px) 480px, 800px": 800, "(min-width: 600px) 480px, 800px": 480, "10%, 30px": 30, "-1px, 30px": 30,
		"0": 0, "5, 30px": 30, "calc(10px + 1vw)": 20, "min(-100px, 1px)": 0, "(foo) 10px, 30px": 30, "not (foo) 10px, 30px": 30, "10px 20px, 30px": 30,
		"(width) and (height) 10px": 10, "auto, 20px": 20, "max(1em, 2px) ": 16, "calc(1px / 0), 5px": 5, "(min-width:1px)10px": 10,
	} {
		if got := on.Sizes(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func FuzzMedia(f *testing.F) {
	for _, c := range mediaAnswers {
		f.Add(c.query)
	}
	f.Fuzz(func(t *testing.T, s string) {
		on := Screen{W: 1000, H: 700, Ratio: 1}
		on.Sizes(s)
		if _, text := on.Media(s); strings.Count(text, "(") < 1000 {
			on.Media(text)
		}
	})
}
