package layout

import (
	"math"
	"testing"

	"godeep/pkg/web/css"
)

// TestFieldParts checks where the parts are that a page styles in a field, by
// what Chromium 162 draws for the same rules.
func TestFieldParts(t *testing.T) {
	root := pageOf(t, `<!doctype html><style>
		body { margin: 0; font: 16px/24px Arial } input { display: block; box-sizing: border-box; margin: 0 }
		.file { width: 400px; padding: 6px 12px; border: 1px solid; font: inherit; appearance: none }
		.file::file-selector-button { padding: 6px 12px; margin: -6px -12px; margin-inline-end: 12px; border: 0 solid; border-inline-end-width: 1px }
		.color { width: 48px; height: auto; padding: 6px; border: 1px solid; appearance: none } .color::-webkit-color-swatch { height: 24px }
		.range { width: 400px; height: 24px; padding: 0; appearance: none }
		.range::-webkit-slider-runnable-track { height: 8px } .range::-webkit-slider-thumb { appearance: none; width: 16px; height: 16px; margin-top: -4px }
		.own::-webkit-slider-thumb { appearance: none; width: 50px; height: 50px }
	</style><input id=a class=file type=file><input id=b class=color type=color><input id=c class=range type=range value=50><input id=d class=own type=range value=0>`)
	near := func(what string, got, want Rect) {
		t.Helper()
		if math.Abs(got.X-want.X)+math.Abs(got.Y-want.Y)+math.Abs(got.W-want.W)+math.Abs(got.H-want.H) > 0.1 {
			t.Errorf("%s at %v, not %v", what, got, want)
		}
	}
	fields := []*Box{root.ByID("a"), root.ByID("b"), root.ByID("c"), root.ByID("d")}
	if h := fields[0].H; h != 38 {
		t.Errorf("the file field is %v high, not 38", h)
	}
	b, own := FileButtonBox(fields[0])
	if b == nil || own {
		t.Fatalf("button %v, the browser's own: %v", b, own)
	}
	near("the button", Rect{X: b.X, Y: b.Y, H: b.H}, Rect{X: 1, Y: 1, H: 36})
	if h := fields[1].H; h != 48 {
		t.Errorf("the color field is %v high, not 48", h)
	}
	near("the color", Swatch(fields[1]), Rect{X: 9, Y: 38 + 11, W: 30, H: 26})
	track, thumb := SliderParts(fields[2])
	near("the track", track, Rect{X: 0, Y: 86 + 8, W: 400, H: 8})
	near("the thumb", thumb, Rect{X: 192, Y: 86 + 4, W: 16, H: 16})
	if _, thumb = SliderParts(fields[3]); thumb.W != SliderThumb {
		t.Errorf("the thumb of a slider with the browser's look is %v wide", thumb.W)
	}
	if fields[3].Style.FieldParts[css.PartTrack] == nil {
		t.Error("no style for the track")
	}
}
