package paint

import (
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
)

// Round corners cut off whatever is inside, however deep it is and however it
// is placed, and leave the border alone.
func TestRoundCornersClipContent(t *testing.T) {
	teal, red, white := color.NRGBA{0, 128, 128, 255}, color.NRGBA{255, 0, 0, 255}, color.NRGBA{255, 255, 255, 255}
	fill := func(position string) *layout.Box {
		return &layout.Box{X: 10, Y: 10, W: 100, H: 200, Style: &css.Style{Background: teal, HasBG: true, Opacity: 1, Position: position}}
	}
	for _, c := range []struct {
		name    string
		content *layout.Box
	}{
		{"child", fill("static")},
		{"absolute", fill("absolute")},
		{"deeper", &layout.Box{X: 10, Y: 10, W: 100, H: 60, Style: &css.Style{Opacity: 1}, Children: []*layout.Box{fill("static")}}},
	} {
		st := &css.Style{Opacity: 1, Overflow: "hidden", BorderRadius: css.Length{Value: 20, Unit: css.UnitPx}}
		b := &layout.Box{X: 10, Y: 10, W: 100, H: 60, Style: st, Children: []*layout.Box{c.content}}
		img := Paint(&layout.Box{W: 200, H: 100, Children: []*layout.Box{b}}, 200)
		for _, p := range [][2]int{{11, 11}, {108, 11}, {11, 68}, {108, 68}, {60, 75}} {
			if got := img.NRGBAAt(p[0], p[1]); got != white {
				t.Errorf("%s: at %v: %v, want white", c.name, p, got)
			}
		}
		for _, p := range [][2]int{{60, 10}, {10, 40}, {109, 40}, {60, 69}, {17, 17}} {
			if got := img.NRGBAAt(p[0], p[1]); got != teal {
				t.Errorf("%s: at %v: %v, want the content", c.name, p, got)
			}
		}
		b.BorderW = [4]float64{4, 4, 4, 4}
		st.BorderColors = [4]color.NRGBA{red, red, red, red}
		img = Paint(&layout.Box{W: 200, H: 100, Children: []*layout.Box{b}}, 200)
		if got := img.NRGBAAt(17, 17); got != red {
			t.Errorf("%s: the border's corner is %v, want red", c.name, got)
		}
	}
}

// Corners of a calculated size are round, and between a shadow and the opaque
// box on it nothing of what is behind them shows.
func TestCalculatedCornersOnShadow(t *testing.T) {
	yellow, white := color.NRGBA{255, 204, 0, 255}, color.NRGBA{255, 255, 255, 255}
	st := &css.Style{Opacity: 1, HasBG: true, Background: yellow, FontSize: 16, BorderRadius: css.Length{Unit: css.UnitCalc, Expr: "calc(4px + 16px)"},
		BoxShadows: []css.BoxShadow{{Spread: 5, Color: yellow}}}
	b := &layout.Box{X: 20, Y: 20, W: 80, H: 80, Style: st}
	img := Paint(&layout.Box{W: 140, H: 140, Children: []*layout.Box{b}}, 140)
	if got := img.NRGBAAt(16, 16); got != white {
		t.Errorf("the corner is %v, want white", got)
	}
	for i := 24; i < 60; i++ { // across the edge of the box, all in yellow
		if got := img.NRGBAAt(i, i); got != yellow {
			t.Errorf("at %d,%d: %v, want yellow", i, i, got)
		}
	}
}
