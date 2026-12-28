package content

import (
	"math"

	"github.com/darianmavgo/gomium/web/layout"
)

// Across is how far the page can be scrolled to the right, and whether the person may do
// that: with overflow-x hidden only scripts can.
func (p *Page) Across() (most float64, hand bool) {
	if p == nil || p.lastBox == nil {
		return 0, false
	}
	w, _, _, _ := p.Viewport()
	if vw, _, ok := p.ViewSize(); ok {
		w = vw
	}
	if wide, _ := p.lastBox.Extent(); wide <= w+0.5 {
		return 0, false
	}
	root := p.Doc.First("html")
	if root == nil || p.ComputedStyle(root, "direction") == "rtl" { // which would go to the left
		return 0, false
	}
	wide, _, _ := p.ScrollSize(root)
	most = math.Round(max(wide, p.viewportW) - w)
	if most <= 0 {
		return 0, false
	}
	how := p.ComputedStyle(root, "overflow-x")
	if body := p.Doc.First("body"); how == "visible" && body != nil {
		how = p.ComputedStyle(body, "overflow-x")
	}
	return most, how != "hidden" && how != "clip"
}

// pinAcross has what is fixed to the window go with it to the right.
func (p *Page) pinAcross() {
	if p.scrollX == 0 && !p.pinned || p.lastBox == nil {
		return
	}
	p.pinned = p.scrollX != 0
	if layout.PinAcross(p.lastBox, p.scrollX) {
		p.boxes = nil // it has where they were
	}
}
