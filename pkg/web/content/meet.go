package content

import (
	"math"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/layout"
)

// What an IntersectionObserver wants to know: how much of an element can be
// seen in another one, or in the window, past all that hides what sticks out
// of it. Rectangles are left, top, right and bottom, in the viewport of p.

type edges = [4]float64

func meet(a, b edges) (edges, bool) {
	r := edges{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
	return r, r[2] >= r[0] && r[3] >= r[1]
}

func moved(r edges, x, y float64) edges { return edges{r[0] + x, r[1] + y, r[2] + x, r[3] + y} }

// grown is r with a margin, of which percentages are those of r.
func grown(r edges, by js.Margin) edges {
	w, h := r[2]-r[0], r[3]-r[1]
	return edges{r[0] - by[3].Of(w), r[1] - by[0].Of(h), r[2] + by[1].Of(w), r[3] + by[2].Of(h)}
}

// inner is what the borders of n leave of it, as it is shown.
func (p *Page) inner(n *dom.Node) (r edges, b *layout.Box, ok bool) {
	x, y, w, h, ok := p.Rect(n)
	r = edges{x, y, x + w, y + h}
	if b = p.boxIndex().Box(n); ok && b != nil && b.W > 0 && b.H > 0 {
		sx, sy := w/b.W, h/b.H
		r = edges{r[0] + b.BorderW[3]*sx, r[1] + b.BorderW[0]*sy, r[2] - b.BorderW[1]*sx, r[3] - b.BorderW[2]*sy}
	}
	return r, b, ok
}

// clipped is the part of r that the clip-path of n leaves.
func (p *Page) clipped(n *dom.Node, st *css.Style, r edges) (edges, bool) {
	if st == nil || st.Clip == nil {
		return r, true
	}
	x, y, w, h, ok := p.Rect(n)
	if !ok {
		return r, true
	}
	x0, y0, x1, y1, _, _ := st.Clip.Within(w, h, st.FontSize)
	return meet(r, edges{x + x0, y + y0, x + max(x0, x1), y + max(y0, y1)})
}

// isPage reports whether n is an element whose overflow is the page's.
func isPage(n *dom.Node) bool { return n.NS == "" && (n.Tag == "html" || n.Tag == "body") }

// Meet is js.Meeter.
func (p *Page) Meet(target, root *dom.Node, at [4]float64, rootMargin, scrollMargin js.Margin) (m js.Meeting) {
	p.ensureBox()
	if root != nil && (root == target || !p.inDocument(root)) || !p.inDocument(target) {
		return m
	}
	margin := scrollMargin != js.Margin{}
	ix := p.boxIndex()
	r := at
	r, m.Hit = p.clipped(target, p.Styles[target], r)
	found := root == nil || root.Type == dom.TypeDocument
	layout.Around(target, p.Styles, func(n *dom.Node, st *css.Style, skipped bool) bool {
		if n == root {
			found = !skipped
			return false
		}
		if skipped || !m.Hit {
			return true
		}
		b := ix.Box(n)
		switch {
		case n.NS == "svg" && n.Tag == "svg" && (n.Up() == nil || n.Up().NS != "svg") && (st.OverflowX == "" || st.OverflowX == "hidden"):
			if hole, _, ok := p.inner(n); ok {
				r, m.Hit = meet(r, hole)
			}
		case b != nil && b.Clips():
			hole, _, _ := p.inner(n)
			if margin && b.Scrolls() { // which is for what the clip-path leaves
				if hole, _ = p.clipped(n, st, hole); true {
					r, m.Hit = meet(r, grown(hole, scrollMargin))
				}
				return true
			}
			r, m.Hit = meet(r, hole)
		}
		if m.Hit {
			r, m.Hit = p.clipped(n, st, r)
		}
		return true
	})
	if !found {
		return js.Meeting{}
	}
	m.OK = true
	w, h, _, _ := p.Viewport()
	window := edges{0, 0, w, h}
	switch {
	case root != nil && root.Type != dom.TypeDocument:
		x, y, bw, bh, ok := p.Rect(root)
		if !ok {
			return js.Meeting{}
		}
		m.Root = edges{x, y, x + bw, y + bh}
		if b := ix.Box(root); b != nil && b.Clips() {
			m.Root, _, _ = p.inner(root)
		}
	case root != nil || p.holder == nil:
		m.Root = window
	default: // out through the frames
		if m.Hit {
			hole := window
			if margin {
				hole = grown(hole, scrollMargin)
			}
			r, m.Hit = meet(r, hole)
		}
		up := p.holder
		in, _, ok := up.inner(p.heldIn)
		if !ok {
			return js.Meeting{}
		}
		if b := up.boxIndex().Box(p.heldIn); b != nil {
			in[0], in[1] = in[0]+b.Pad[3], in[1]+b.Pad[0]
		}
		if !m.Hit {
			r = edges{} // only the root is wanted
		}
		out := up.Meet(p.heldIn, nil, moved(r, in[0], in[1]), rootMargin, scrollMargin)
		m.OK, m.Hit, m.Root = out.OK, m.Hit && out.Hit, out.Root
		if m.Hit {
			m.Part = moved(out.Part, -in[0], -in[1])
		}
		return m
	}
	m.Root = grown(m.Root, rootMargin)
	limit := m.Root
	if margin {
		limit = grown(limit, scrollMargin)
	}
	if m.Hit {
		m.Part, m.Hit = meet(r, limit)
	}
	if !m.Hit {
		m.Part = edges{}
	}
	return m
}

// Unhidden reports whether nothing covers what is at at, or makes target look
// other than it is.
func (p *Page) Unhidden(target *dom.Node, at [4]float64) bool {
	plain := func(st *css.Style) bool {
		return st == nil || st.Opacity >= 1 && st.Filters == nil && st.Blend == "" && !st.Masked()
	}
	if !plain(p.Styles[target]) {
		return false
	}
	for n := target.Up(); n != nil; n = n.Up() {
		if !plain(p.Styles[n]) {
			return false
		}
	}
	if b := p.boxIndex().Box(target); b != nil && b.Turn != nil && (b.Turn.B != 0 || b.Turn.C != 0 || b.Turn.A != b.Turn.D || b.Turn.A < 1) {
		return false
	}
	const steps = 6
	w, h, _, _ := p.Viewport()
	for i := range steps {
		for j := range steps {
			x := at[0] + (at[2]-at[0])*(float64(i)+0.5)/steps
			y := at[1] + (at[3]-at[1])*(float64(j)+0.5)/steps
			if x < 0 || y < 0 || x >= w || y >= h {
				continue
			}
			n := p.ElementAt(x, y)
			for n != nil && n != target {
				n = n.Up()
			}
			if n == nil {
				return false
			}
		}
	}
	if up := p.holder; up != nil {
		in, _, ok := up.inner(p.heldIn)
		return ok && up.Unhidden(p.heldIn, moved(at, in[0], in[1]))
	}
	return true
}

// BoxOf is js.Meeter's: the size of the border box of n, before transforms,
// and its borders and padding. ok is false if n has no box of its own.
func (p *Page) BoxOf(n *dom.Node) (w, h float64, border, pad [4]float64, ok bool) {
	if p.boxless(n) {
		return
	}
	st := p.Styles[n]
	b := p.boxIndex().Box(n)
	if b != nil {
		return b.W, b.H, b.BorderW, b.Pad, true
	}
	if _, _, w, h, ok = p.boxIndex().NodeRect(n); !ok || st == nil {
		return 0, 0, border, pad, false
	}
	return w, h, border, pad, false
}

// setAround tells the page of a frame, whose scripts and those of p can use
// each other, where it is, and has it look at what of it can be seen if that
// has changed.
func (p *Page) setAround(up *Page, n *dom.Node) {
	p.holder, p.heldIn = up, n
	if up == nil || up.boxDirty || up.stylesDirty || p.Runtime == nil {
		return
	}
	in, _, ok := up.inner(n)
	where := [9]float64{math.NaN()}
	if ok {
		m := up.Meet(n, nil, in, js.Margin{}, js.Margin{})
		copy(where[:], in[:])
		copy(where[4:], m.Part[:])
		where[8] = up.scrollY
	}
	if where != p.shownIn && !(math.IsNaN(where[0]) && math.IsNaN(p.shownIn[0])) {
		p.shownIn = where
		_, _ = p.Runtime.Call("__scheduleObserverCheck")
	}
}

// svgTurn is what the transform of st does to a part of the drawing top.
func svgTurn(top *dom.Node, st *css.Style) (css.Matrix, bool) {
	w, h := viewBoxSize(top)
	m, ok := st.TransformMatrix(w, h)
	if !ok {
		return m, false
	}
	x, y := 0.0, 0.0 // unless it says so, it turns about the corner of the drawing
	if st.TransformOrigin != "" {
		x, y = st.Origin(w, h)
	}
	return css.Matrix{A: 1, D: 1, E: x, F: y}.Mul(m).Mul(css.Matrix{A: 1, D: 1, E: -x, F: -y}), true
}

// LengthToPx is what the length v is in pixels for n, with percentages of of.
func (p *Page) LengthToPx(n *dom.Node, v string, of float64) (float64, bool) {
	p.settleStyles(n)
	if p.styler == nil {
		return 0, false
	}
	st := p.Styles[n]
	for up := n.Parent; st == nil && up != nil; up = up.Parent {
		st = p.Styles[up]
	}
	return p.styler.ToPx(v, st, of)
}

// SVGTurn is that for the part n, as a, b, c, d, e and f.
func (p *Page) SVGTurn(n *dom.Node) (t [6]float64, ok bool) {
	p.settleStyles(n)
	st := p.Styles[n]
	if st == nil || st.Transform == "" || st.Transform == "none" {
		return t, false
	}
	for top := n.Parent; top != nil; top = top.Parent {
		if top.NS == "svg" && top.Tag == "svg" {
			m, ok := svgTurn(top, st)
			return [6]float64{m.A, m.B, m.C, m.D, m.E, m.F}, ok
		}
	}
	return t, false
}
