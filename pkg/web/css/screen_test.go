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
