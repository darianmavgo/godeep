package paint

import (
	"image"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

func TestPositionStickyPinnedOnScroll(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><body style="margin:0;">
		<div style="height:600px;">
			<div id="hdr" style="position:sticky;top:0;height:40px;background:#ff0000;"></div>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.NewRuleSet(rules).Apply(doc)
	root := layout.Layout(doc, styles, nil, nil, 200)

	// Scroll viewport down to y=120..320; sticky header should remain pinned at y=120..160!
	dst := image.NewNRGBA(image.Rect(0, 120, 200, 320))
	PaintInto(dst, root)

	c := dst.NRGBAAt(10, 130)
	if c.R != 255 || c.G != 0 || c.B != 0 {
		t.Fatalf("expected sticky red header pinned at scrolled y=130, got %+v", c)
	}
}

// A box with a bottom stays above the end of the window, but not above what
// holds it.
func TestStickyBottom(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><body style="margin:0">
		<div style="height:300px"></div>
		<div style="height:400px"><div style="height:200px"></div><div style="position:sticky;bottom:10px;height:40px;background:#ff0000"></div></div>
		<div style="height:300px"></div>
		<div style="position:sticky;bottom:0;height:20px;background:#0000ff"></div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	styles := css.NewRuleSet(css.Parse(css.UserAgent, css.OriginUA, &order)).Apply(doc)
	root := layout.Layout(doc, styles, nil, nil, 200)
	red := func(top int) int {
		dst := image.NewNRGBA(image.Rect(0, top, 200, top+200))
		PaintInto(dst, root)
		if c := dst.NRGBAAt(10, top+190); c.B != 255 || c.R != 0 {
			t.Errorf("scrolled to %d: no bar at the end of the window: %v", top, c)
		}
		for y := top; y < top+200; y++ {
			if c := dst.NRGBAAt(10, y); c.R == 255 && c.G == 0 {
				return y
			}
		}
		return -1
	}
	// Where Chrome has it: at the top of its box, 10 above the end of the
	// window, and at its own place.
	for _, c := range [][2]int{{0, -1}, {130, 300}, {200, 350}, {300, 450}, {400, 500}} {
		if y := red(c[0]); y != c[1] {
			t.Errorf("scrolled to %d: at %d, want %d", c[0], y, c[1])
		}
	}
}
