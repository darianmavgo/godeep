package paint

import (
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
)

func TestZIndexStackingOrder(t *testing.T) {
	red := color.NRGBA{R: 255, G: 0, B: 0, A: 255}
	green := color.NRGBA{R: 0, G: 255, B: 0, A: 255}
	blue := color.NRGBA{R: 0, G: 0, B: 255, A: 255}

	// First child has z-index: 10 (red); second has z-index: -1 (blue); third has z-index: 0 (green).
	// All overlap at (20, 20). Red must win on top, and green must beat blue at (5, 5).
	root := &layout.Box{
		W: 60, H: 60,
		Children: []*layout.Box{
			{
				X: 10, Y: 10, W: 30, H: 30,
				Style: &css.Style{Background: red, HasBG: true, Opacity: 1, ZIndex: 10, HasZIndex: true, Position: "relative"},
			},
			{
				X: 0, Y: 0, W: 50, H: 50,
				Style: &css.Style{Background: blue, HasBG: true, Opacity: 1, ZIndex: -1, HasZIndex: true, Position: "relative"},
			},
			{
				X: 0, Y: 0, W: 50, H: 50,
				Style: &css.Style{Background: green, HasBG: true, Opacity: 1, Position: "static"},
			},
		},
	}

	layout.Stack(root)
	img := Paint(root, 60)
	if got := img.NRGBAAt(20, 20); got != red {
		t.Fatalf("at (20,20) got %+v, want red (z-index: 10 on top)", got)
	}
	if got := img.NRGBAAt(5, 5); got != green {
		t.Fatalf("at (5,5) got %+v, want green (z-index: 0 above z-index: -1)", got)
	}
}

func TestLinearGradientAndRoundedClip(t *testing.T) {
	root := &layout.Box{
		W: 100, H: 40,
		Children: []*layout.Box{
			{
				X: 0, Y: 0, W: 100, H: 40,
				Style: &css.Style{
					Opacity:      1,
					BorderRadius: css.Length{Value: 16, Unit: css.UnitPx},
					BG: []css.BGLayer{{Grad: &css.Gradient{
						AngleDeg: 90, // left -> right
						Stops: []css.GradientStop{
							{Color: color.NRGBA{R: 255, G: 0, B: 0, A: 255}, Pos: css.Length{Unit: css.UnitPercent}},
							{Color: color.NRGBA{R: 0, G: 0, B: 255, A: 255}, Pos: css.Length{Unit: css.UnitPercent, Value: 100}},
						},
					}}},
				},
			},
		},
	}

	img := Paint(root, 100)
	// Corner (0,0) must remain white due to border-radius clipping.
	if got := img.NRGBAAt(0, 0); got != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("corner (0,0) = %+v, want white (clipped by border-radius)", got)
	}
	left := img.NRGBAAt(5, 20)
	mid := img.NRGBAAt(50, 20)
	right := img.NRGBAAt(95, 20)
	if left.R <= 200 || left.B >= 50 {
		t.Fatalf("left pixel = %+v, want mostly red", left)
	}
	if mid.R < 90 || mid.R > 165 || mid.B < 90 || mid.B > 165 {
		t.Fatalf("mid pixel = %+v, want blended purple", mid)
	}
	if right.B <= 200 || right.R >= 50 {
		t.Fatalf("right pixel = %+v, want mostly blue", right)
	}
}

func TestBoxShadowOuterAndInset(t *testing.T) {
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	root := &layout.Box{
		W: 80, H: 80,
		Style: &css.Style{Background: white, HasBG: true, Opacity: 1},
		Children: []*layout.Box{
			{
				X: 20, Y: 20, W: 40, H: 40,
				Style: &css.Style{
					Background: white,
					HasBG:      true,
					Opacity:    1,
					BoxShadows: []css.BoxShadow{
						{OffsetX: 0, OffsetY: 0, Blur: 0, Spread: 2, Color: color.NRGBA{R: 0, G: 0, B: 0, A: 255}, HasCol: true},
						{OffsetX: 0, OffsetY: 4, Blur: 6, Spread: 0, Color: color.NRGBA{R: 0, G: 0, B: 0, A: 180}, HasCol: true},
						{OffsetX: 0, OffsetY: 2, Blur: 0, Spread: 0, Color: color.NRGBA{R: 255, G: 0, B: 0, A: 255}, HasCol: true, Inset: true},
					},
				},
			},
		},
	}

	img := Paint(root, 80)
	// Spread ring at (19, 40) should be black.
	if got := img.NRGBAAt(19, 40); got != (color.NRGBA{R: 0, G: 0, B: 0, A: 255}) {
		t.Fatalf("spread ring (19,40) = %+v, want black", got)
	}
	// Blurred drop shadow below box at (40, 64) should be darkened relative to white.
	if got := img.NRGBAAt(40, 64); got.R >= 240 {
		t.Fatalf("drop shadow (40,64) = %+v, expected darkened pixel", got)
	}
	// Inset top shadow at (40, 20) should be red.
	if got := img.NRGBAAt(40, 20); got != (color.NRGBA{R: 255, G: 0, B: 0, A: 255}) {
		t.Fatalf("inset shadow (40,20) = %+v, want red", got)
	}
	// Interior center (40, 40) should remain white.
	if got := img.NRGBAAt(40, 40); got != white {
		t.Fatalf("interior center (40,40) = %+v, want white", got)
	}
}
