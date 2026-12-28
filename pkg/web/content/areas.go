package content

import (
	"image"
	"math"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// What the developer tools mark in a page for "Scrolling performance issues" and "Layer
// borders" of Rendering. All of it is in CSS pixels of the window.

// HeldArea is a part of the window where scrolling waits for the page's scripts, or where a
// finger may not do all.
type HeldArea struct {
	image.Rectangle
	Wheel bool   // for the wheel, not for fingers
	May   string // what a finger may do, in the words of Chromium's cc::TouchActionToString
}

const allTouch = 63

var touchWords = map[string]int{"pan-left": 1, "pan-right": 2, "pan-x": 3, "pan-up": 4, "pan-down": 8, "pan-y": 12, "pinch-zoom": 16, "manipulation": 31, "auto": allTouch}

func touchName(may int) string {
	switch may {
	case 0:
		return "NONE"
	case 31:
		return "MANIPULATION"
	case allTouch:
		return "AUTO"
	}
	var l []string
	for _, w := range []struct {
		bits       int
		both, a, b string
	}{{3, "PAN_X", "PAN_LEFT", "PAN_RIGHT"}, {12, "PAN_Y", "PAN_UP", "PAN_DOWN"}, {16, "PINCH_ZOOM", "", ""}, {32, "DOUBLE_TAP_ZOOM", "", ""}} {
		switch got := may & w.bits; {
		case got == 0:
		case got == w.bits:
			l = append(l, w.both)
		case got == w.bits&-w.bits:
			l = append(l, w.a)
		default:
			l = append(l, w.b)
		}
	}
	return strings.Join(l, "_")
}

// HeldAreas are those of p, without its frames.
func (p *Page) HeldAreas() (out []HeldArea) {
	if p.ensureBox(); p.Doc == nil || p.lastBox == nil {
		return nil
	}
	holds := map[*dom.Node]int{}
	window := 0
	if p.Runtime != nil {
		holds, window = p.Runtime.Holding()
	}
	type group struct { // of what scrolls together
		touch map[int][]image.Rectangle
		wheel []image.Rectangle
	}
	var groups []*group
	begin := func() *group {
		g := &group{touch: map[int][]image.Rectangle{}}
		groups = append(groups, g)
		return g
	}
	add := func(g *group, r image.Rectangle, may int, wheel bool) {
		if r.Empty() {
			return
		}
		if may != allTouch {
			g.touch[may] = append(g.touch[may], r)
		}
		if wheel {
			g.wheel = append(g.wheel, r)
		}
	}
	ix := p.boxIndex()
	var walk func(n *dom.Node, g *group, may int, wheel bool, in image.Rectangle)
	walk = func(n *dom.Node, g *group, may int, wheel bool, in image.Rectangle) {
		if n.Type == dom.TypeElement {
			own := 0
			for _, w := range strings.Fields(p.ComputedStyle(n, "touch-action")) {
				own |= touchWords[w]
			}
			may &= own
		}
		if holds[n]&1 != 0 {
			may = 0
		}
		wheel = wheel || holds[n]&2 != 0
		if n.Type == dom.TypeElement && (may != allTouch || wheel) {
			if q, ok := p.QuadsOf(n); ok {
				if r := around(q.Border); !r.In(in) {
					add(g, r, may, wheel)
					in = r
				}
			}
		}
		if b := ix.Box(n); b != nil && n.Type == dom.TypeElement && n.Tag != "html" && n.Tag != "body" {
			if can, _, _ := b.Scrollable(); can {
				may |= 15
				if r, ok := p.inScroller(n); ok {
					g, in = begin(), r
					add(g, r, may, wheel)
				}
			}
		}
		for _, k := range insides(n) {
			if k.Type == dom.TypeElement {
				walk(k, g, may, wheel, in)
			}
		}
	}
	page, may, wheel := begin(), allTouch, window&2 != 0
	if window&1 != 0 {
		may = 0
	}
	all := holds[p.Doc] | window
	if may, wheel := allTouch*(1-all&1), all&2 != 0; may != allTouch || wheel {
		add(page, p.wholePage(), may, wheel)
	}
	inside := image.Rectangle{}
	if all != 0 {
		inside = p.wholePage()
	}
	walk(p.Doc, page, may, wheel, inside)
	for _, g := range groups {
		for may := range allTouch {
			for _, r := range region(g.touch[may]) {
				out = append(out, HeldArea{Rectangle: r, May: touchName(may)})
			}
		}
	}
	for _, g := range groups {
		for _, r := range region(g.wheel) {
			out = append(out, HeldArea{Rectangle: r, Wheel: true})
		}
	}
	return out
}

// insides are the nodes in n, or those of its shadow tree and then what it has in slots.
func insides(n *dom.Node) []*dom.Node {
	if n.ShadowRoot == nil {
		return n.Children
	}
	return slices.Concat(n.ShadowRoot.Children, n.Children)
}

// around is the smallest rectangle with q in it.
func around(q [8]float64) image.Rectangle {
	return enclosing([4]float64{min(q[0], q[2], q[4], q[6]), min(q[1], q[3], q[5], q[7]), max(q[0], q[2], q[4], q[6]), max(q[1], q[3], q[5], q[7])})
}

// wholePage is all of the page, also what is out of the window.
func (p *Page) wholePage() image.Rectangle {
	vw, vh, sx, sy := p.Viewport()
	w, h := p.lastBox.Extent()
	return enclosing([4]float64{-sx, -sy, max(w, vw) - sx, max(h, vh) - sy})
}

// inScroller is all that n scrolls, where it is now, if that is more than n has room for.
func (p *Page) inScroller(n *dom.Node) (r image.Rectangle, ok bool) {
	q, ok := p.QuadsOf(n)
	if !ok {
		return r, false
	}
	pad := around(q.Padding)
	w, h, ok := p.ScrollSize(n)
	if !ok || w <= q.Padding[2]-q.Padding[0]+1 && h <= q.Padding[5]-q.Padding[3]+1 {
		return r, false
	}
	x, y := p.ScrollOffset(n)
	left, top := float64(pad.Min.X)-x, float64(pad.Min.Y)-y
	return enclosing([4]float64{left, top, left + w, top + h}), true
}

// LayerArea is a part of a page that Chromium's compositor would have as a picture of its own.
type LayerArea struct {
	image.Rectangle
	Within image.Rectangle // what shows of it
	Opaque bool
}

// LayerAreas are those of p, without its frames.
func (p *Page) LayerAreas() (out []LayerArea) {
	if p.ensureBox(); p.lastBox == nil {
		return nil
	}
	vw, vh, _, _ := p.Viewport()
	window := image.Rect(0, 0, int(math.Ceil(vw)), int(math.Ceil(vh)))
	whole := p.wholePage()
	out = append(out, LayerArea{Rectangle: whole, Within: window, Opaque: true})
	scrolls := whole.Dy() > window.Dy()+1
	solid := func(b *layout.Box) bool {
		st := b.Style
		return st.Background.A == 255 && !st.CornersDiffer && st.BorderRadius == (css.Length{})
	}
	ix := p.boxIndex()
	var walk func(n *dom.Node, within image.Rectangle)
	walk = func(n *dom.Node, within image.Rectangle) {
		if n.Type == dom.TypeElement && n.NS == "" && (n.Tag == "canvas" || n.Tag == "video") {
			if q, ok := p.QuadsOf(n); ok {
				out = append(out, LayerArea{Rectangle: around(q.Border), Within: within})
			}
			return
		}
		if b := ix.Box(n); b != nil && b.Style != nil && n.Type == dom.TypeElement {
			st := b.Style
			own := st.OwnLayer || len(st.Backdrop) > 0 || p.motions.of[mover{n: n}] != nil ||
				scrolls && (st.Position == "sticky" || st.Position == "fixed" && b.Pinned)
			q, ok := p.QuadsOf(n)
			if b.Pinned {
				within = window
			}
			if own && ok {
				out = append(out, LayerArea{Rectangle: around(q.Border), Within: within, Opaque: solid(b)})
			}
			if can, x, y := b.Scrollable(); ok && can && (x || y) && n.Tag != "html" && n.Tag != "body" {
				if r, more := p.inScroller(n); more {
					within = within.Intersect(around(q.Padding))
					out = append(out, LayerArea{Rectangle: r, Within: within, Opaque: st.Background.A == 255})
				}
			}
		}
		for _, k := range insides(n) {
			if k.Type == dom.TypeElement {
				walk(k, within)
			}
		}
	}
	walk(p.Doc, window)
	return out
}
