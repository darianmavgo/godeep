package content

import (
	"image"
	"image/color"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// What the mouse button is held on matches :active with what it is in and the
// field of its label, and the browser's own buttons have Chromium's shades.
func TestPressed(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>div:active{color:rgb(1,2,3)} a:active{color:rgb(4,5,6)}</style><div id=d><a id=a href=#x>link</a></div>
		<p><button id=b>Button</button> <label id=l>label <input type=checkbox id=c></label><p><input id=t>`)
	const w, h = 800, 600
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw := func() { p.RenderViewport(dst, 1, nil) }
	draw()
	mid := func(id string) (x, y float64) {
		x, y, w, h, _ := layout.NodeRect(p.LayoutBox(w, nil), p.Doc.ByID(id))
		return x + min(w/2, 10), y + h/2
	}
	text := func(id string) color.NRGBA { return p.Styles[p.Doc.ByID(id)].Color }
	x, y := mid("a")
	p.Press(x, y, nil)
	if got := [2]color.NRGBA{text("a"), text("d")}; got != [2]color.NRGBA{{4, 5, 6, 255}, {1, 2, 3, 255}} {
		t.Errorf("pressed: %v", got)
	}
	p.Release(x, y, nil)
	if got := text("d"); got != (color.NRGBA{A: 255}) {
		t.Errorf("let go of: %v", got)
	}

	edge := func(id string) uint8 {
		draw()
		x, y, bw, _, _ := layout.NodeRect(p.LayoutBox(w, nil), p.Doc.ByID(id))
		return dst.NRGBAAt(int(x+bw/2), int(y)).R
	}
	for _, id := range []string{"b", "c", "t"} {
		if got := edge(id); got != 118 {
			t.Errorf("%s: edge %d", id, got)
		}
		at := id
		if id == "c" {
			at = "l"
		}
		x, y := mid(at)
		p.MouseMove(x, y)
		if got := edge(id); got != 79 {
			t.Errorf("%s under the mouse: edge %d", id, got)
		}
		if id == "t" { // which has the ring of the focus then
			continue
		}
		p.Press(x, y, nil)
		if got := edge(id); got != 141 {
			t.Errorf("%s pressed: edge %d", id, got)
		}
		p.CancelPress()
		p.MouseLeave()
		if got := edge(id); got != 118 {
			t.Errorf("%s left: edge %d", id, got)
		}
	}
}
