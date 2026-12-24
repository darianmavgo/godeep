package css

import (
	"image/color"
	"testing"
)

func TestTextStroke(t *testing.T) {
	red := color.NRGBA{R: 255, A: 255}
	for val, want := range map[string]TextStroke{
		"-webkit-text-stroke:2px red":                             {2, red, true},
		"-webkit-text-stroke:red 2px":                             {2, red, true},
		"-webkit-text-stroke:3px":                                 {Width: 3},
		"-webkit-text-stroke:red":                                 {0, red, true},
		"--a:2px red;-webkit-text-stroke:var(--a)":                {2, red, true},
		"-webkit-text-stroke-width:.1em":                          {Width: 2},
		"-webkit-text-stroke:2px red;-webkit-text-stroke:inherit": {},
	} {
		if got := styleOf(t, "font-size:20px;"+val).TextStroke; got != want {
			t.Errorf("%s: %v, want %v", val, got, want)
		}
	}
}
