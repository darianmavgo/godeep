package css

import "testing"

func TestScreenRatio(t *testing.T) {
	two := Screen{W: 1280, H: 800, Ratio: 2}
	one := Screen{W: 1280, H: 800}
	for q, want := range map[string][2]bool{ // at 1 and at 2
		"(-webkit-min-device-pixel-ratio: 1.5)":                         {false, true},
		"(-webkit-min-device-pixel-ratio: 3/2)":                         {false, true},
		"(-webkit-max-device-pixel-ratio: 1.5)":                         {true, false},
		"only screen and (min-resolution: 192dpi)":                      {false, true},
		"(resolution > 1.5dppx)":                                        {false, true},
		"(1x <= resolution < 2x)":                                       {true, false},
		"(resolution: 96dpi)":                                           {true, false},
		"(max-resolution: 1x)":                                          {true, false},
		"(min-width: 700px) and (min-resolution: 1.25x)":                {false, true},
		"(-webkit-min-device-pixel-ratio: 2), (min-resolution: 192dpi)": {false, true},
	} {
		if got := [2]bool{one.Matches(q), two.Matches(q)}; got != want {
			t.Errorf("%s: %v, want %v", q, got, want)
		}
	}
}

func TestImageSet(t *testing.T) {
	for _, c := range []struct {
		css     string
		ratio   float64
		picture string
		density float64
	}{
		{`image-set("a.png" 1x, "b.png" 2x)`, 1, `url("a.png")`, 1},
		{`image-set("a.png" 1x, "b.png" 2x)`, 1.5, `url("b.png")`, 2},
		{`-webkit-image-set(url(a.png) 1x, url(b.png) 3x)`, 2, `url(b.png)`, 3},
		{`image-set(url(b.png) 2x, url(a.png))`, 3, `url(b.png)`, 2},
		{`image-set("a.xyz" type("image/xyz"), "a.png" type("image/png"))`, 1, `url("a.png")`, 1},
	} {
		if p, d, ok := imageSet(c.css, c.ratio); !ok || p != c.picture || d != c.density {
			t.Errorf("%s at %v: %q %v %v", c.css, c.ratio, p, d, ok)
		}
	}
	if _, _, ok := imageSet("url(a.png)", 1); ok {
		t.Error("url() is no image-set()")
	}
}

func TestWholeWidth(t *testing.T) {
	defer SetPixelRatio(1)
	for _, c := range [][3]float64{{1, .3, 1}, {1, 1.75, 1}, {1, 2.6, 2}, {1, 0, 0}, {2, .3, .5}, {2, 1.75, 1.5}, {2, 2.6, 2.5}} {
		SetPixelRatio(c[0])
		if got := wholeWidth(c[1]); got != c[2] {
			t.Errorf("%v at %v: %v, want %v", c[1], c[0], got, c[2])
		}
	}
}

// What a query asks for that this browser doesn't know is not so, as in Chrome:
// Chromium 162 has inverted-colors only behind a flag.
func TestMediaFeaturesOfTheScreen(t *testing.T) {
	on := Screen{1000, 700, 1, false}
	for q, want := range map[string]bool{
		"(inverted-colors)": false, "(inverted-colors: inverted)": false, "(inverted-colors: none)": false,
		"(-ms-high-contrast: none), (-ms-high-contrast: active)": false, "(-moz-touch-enabled: 0)": false, "(foo)": false, "(foo: bar)": false,
		"(color)": true, "(monochrome)": false, "(hover)": true, "(scripting: none)": false, "(scripting: enabled)": true, "(update: slow)": false,
		"(color-gamut: p3)": false, "(color-gamut: srgb)": true, "(dynamic-range: high)": false, "(display-mode: standalone)": false, "(display-mode: browser)": true,
		"(prefers-reduced-transparency: reduce)": false, "(prefers-contrast)": false, "(prefers-contrast: more)": false, "(forced-colors: active)": false, "(forced-colors)": false,
		"(min-color: 8)": true, "(orientation)": true, "screen and (width)": true, "not (inverted-colors)": true, "(-webkit-transform-3d)": true,
	} {
		if got := on.Matches(q); got != want {
			t.Errorf("%s: %v, want %v", q, got, want)
		}
	}
}

func TestNumbersFromCalc(t *testing.T) {
	st := styleOf(t, "font-size: 20px; line-height: calc(1.75/1.25); opacity: 40%; z-index: calc(2 + 3); position: relative; order: calc(-1 * 2); flex-grow: calc(1/2)")
	if st.LineHeight.Unit != UnitNumber || st.LineHeight.Value != 1.4 || st.Opacity != 0.4 || st.ZIndex != 5 || st.Order != -2 || st.FlexGrow != 0.5 {
		t.Errorf("line-height %v, opacity %v, z-index %d, order %d, flex-grow %v", st.LineHeight, st.Opacity, st.ZIndex, st.Order, st.FlexGrow)
	}
	for in, px := range map[string]float64{"calc(.25rem*7)": 28, "calc(1em + 4px)": 24, "calc(100% + 1px)": 21, "max(1em, 30px)": 30} {
		if l := styleOf(t, "font-size: 20px; line-height: "+in).LineHeight; l.Unit != UnitPx || l.Value != px {
			t.Errorf("line-height: %s is %v, want %v px", in, l, px)
		}
	}
}
