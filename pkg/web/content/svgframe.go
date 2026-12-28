package content

import (
	"math"

	"github.com/darianmavgo/gomium/web/dom"
)

// SVGFrame is how the drawing n stands in the window: what its own pixels, from
// the corner of its border box, are turned by, as a, b, c, d, e and f, and then
// how wide and high that box is before that.
func (p *Page) SVGFrame(n *dom.Node) (f [8]float64, ok bool) {
	if p.boxless(n) {
		return f, false
	}
	ix := p.boxIndex()
	x, y, w, h, ok := ix.NodeRect(n)
	if !ok {
		return f, false
	}
	x0, y0 := ix.At(n, x, y)
	x1, y1 := ix.At(n, x+1, y)
	x2, y2 := ix.At(n, x, y+1)
	down := ix.ShownAt(n, p.view()) - p.scrollY
	f = [8]float64{x1 - x0, y1 - y0, x2 - x0, y2 - y0, x0 - p.scrollX, y0 + down, w, h}
	for i, v := range f {
		f[i] = math.Round(v*1e9) / 1e9 // turns that undo each other leave a trace
	}
	return f, true
}

// hiddenSVG are the elements of a drawing that aren't drawn where they are, but
// whose parts have boxes.
var hiddenSVG = map[string]bool{"defs": true, "symbol": true, "clipPath": true, "clippath": true, "mask": true, "marker": true, "pattern": true}

// SVGLaid reports whether the part n of a drawing has a box, shown or not: one
// that isn't displayed has none, nor has what is in it unless that is a group.
func (p *Page) SVGLaid(n *dom.Node) bool {
	p.settleStyles(n)
	for up := n; up != nil && up.Type != dom.TypeDocument; {
		if st := p.Styles[up]; st != nil && st.Display == "none" && !(up.NS == "svg" && (up != n && up.Tag == "g" || hiddenSVG[up.Tag])) {
			return false
		}
		if up.Parent == nil {
			up = up.ShadowHost
		} else {
			up = up.Parent
		}
	}
	return true
}
