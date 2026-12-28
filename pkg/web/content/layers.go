package content

import (
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
)

// Layers are the pieces that Chromium would put on the screen one over another to show p,
// for the developer tools' panel of that name. Gomium itself paints the window at once.
func (p *Page) Layers() []*paint.Layer {
	root, look := p.layerLook()
	return paint.Layers(root, look)
}

// layerLook is what of p its layers are made from.
func (p *Page) layerLook() (*layout.Box, *paint.Look) {
	w, h, x, y := p.Viewport()
	root := p.LayoutBox(w, p.lastFocused)
	bw, bh := p.WindowBars()
	aw, ah, _ := p.ScrollSize(p.Doc.First("html"))
	return root, &paint.Look{W: w - bw, H: h - bh, AllW: aw, AllH: ah, ScrollX: x, ScrollY: y, Doc: p.Doc, Moving: p.movedBy, Frame: p.frameLook}
}

func (p *Page) frameLook(n *dom.Node) (*layout.Box, *paint.Look, bool) {
	sub := p.FramePage(n)
	if sub == nil || sub.Doc == nil {
		return nil, nil, false
	}
	root, look := sub.layerLook()
	return root, look, root != nil
}

var movingReasons = map[string]paint.Reasons{
	"transform": paint.WhyActiveTransformAnimation, "scale": paint.WhyActiveScaleAnimation, "rotate": paint.WhyActiveRotateAnimation,
	"translate": paint.WhyActiveTranslateAnimation, "opacity": paint.WhyActiveOpacityAnimation, "filter": paint.WhyActiveFilterAnimation,
	"backdrop-filter": paint.WhyActiveBackdropFilterAnimation,
}

// movedBy says which of the animations of n give it a layer.
func (p *Page) movedBy(n *dom.Node) (why paint.Reasons) {
	who := mover{n: n}
	for _, m := range p.motions.of[who] {
		if m.ended {
			continue
		}
		names := []string{m.key.name}
		if m.key.animation || m.script != nil {
			names = p.motions.covers[who]
		}
		for _, name := range names {
			why |= movingReasons[name]
		}
	}
	return why
}

// LookedAt is another number each time that p may look different.
func (p *Page) LookedAt() int {
	if p.lastBox != p.looks.box || p.scrollX != p.looks.x || p.scrollY != p.looks.y {
		p.looks.box, p.looks.x, p.looks.y = p.lastBox, p.scrollX, p.scrollY
		p.looks.n++
	}
	return p.looks.n
}

// looks is what LookedAt goes by.
type looks struct {
	n    int
	box  *layout.Box
	x, y float64
}
