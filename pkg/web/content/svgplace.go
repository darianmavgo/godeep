package content

import (
	"math"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// DrawnQuad is where the part n of a drawing is shown, in the window of its page: the box
// around its shapes in its own units, and that with their lines too. It isn't known of
// texts.
func (p *Page) DrawnQuad(n *dom.Node) (bare, q [8]float64, ok bool) {
	at := p.drawnAt(n)
	if at == nil {
		return bare, q, false
	}
	for i, to := range []*[8]float64{&bare, &q} {
		at.l.lines = i == 1
		r, ok := at.l.around(n, at.m, at.room)
		if !ok {
			return bare, q, false
		}
		*to = at.quad(r)
	}
	return bare, q, true
}

// PartQuad is where the rectangle is shown that is in the units of n, a part of a drawing.
func (p *Page) PartQuad(n *dom.Node, x, y, w, h float64) (q [8]float64, ok bool) {
	if at := p.drawnAt(n); at != nil {
		return at.quad([4]float64{x, y, x + w, y + h}), true
	}
	return q, false
}

// drawnAt is where a part of a drawing is: m puts its units in the content box in of
// the drawing, which is wide and high.
type drawnAt struct {
	l          svgLooker
	m          css.Matrix
	room       [2]float64
	in         [8]float64
	wide, high float64
}

func (at *drawnAt) quad(r [4]float64) (q [8]float64) {
	m, c := at.m, at.in
	for i, v := range [4][2]float64{{r[0], r[1]}, {r[2], r[1]}, {r[2], r[3]}, {r[0], r[3]}} {
		x, y := (m.A*v[0]+m.C*v[1]+m.E)/at.wide, (m.B*v[0]+m.D*v[1]+m.F)/at.high
		q[2*i], q[2*i+1] = c[0]+x*(c[2]-c[0])+y*(c[6]-c[0]), c[1]+x*(c[3]-c[1])+y*(c[7]-c[1])
	}
	return q
}

func (p *Page) drawnAt(n *dom.Node) *drawnAt {
	if n.NS != "svg" || p.ensureBox() == nil {
		return nil
	}
	up := []*dom.Node{n} // to the outermost <svg>
	for at := n; at.Parent != nil && at.Parent.NS == "svg"; at = at.Parent {
		up = append(up, at.Parent)
	}
	root := up[len(up)-1]
	in, ok := p.QuadsOf(root)
	if !ok || root == n || root.Tag != "svg" {
		return nil
	}
	c := in.Content
	long := func(q [8]float64, i int) float64 { return math.Hypot(q[i+2]-q[i], q[i+3]-q[i+1]) }
	wide, high := in.Width*long(c, 0)/max(long(in.Border, 0), 1e-9), in.Height*long(c, 2)/max(long(in.Border, 2), 1e-9)
	m, ok := svgView(root, wide, high)
	if !ok || wide <= 0 || high <= 0 {
		return nil
	}
	l := svgLooker{p: p}
	w, h := svgRoom(root, wide, high)
	room := [2]float64{w, h}
	for i := len(up) - 2; i >= 0; i-- {
		at := up[i]
		st := p.Styles[at]
		if st == nil {
			return nil
		}
		m = m.Mul(l.moves(at, st))
		if at.Tag == "svg" && i > 0 {
			x, y, w, h := l.within(at, room)
			fit, ok := svgView(at, w, h)
			if !ok {
				return nil
			}
			m = m.Mul(css.Matrix{A: 1, D: 1, E: x, F: y}).Mul(fit)
			w, h = svgRoom(at, w, h)
			room = [2]float64{w, h}
		}
	}
	return &drawnAt{l, m, room, c, wide, high}
}

// within is the x, y, width and height of an <svg> in another.
func (l *svgLooker) within(n *dom.Node, room [2]float64) (x, y, w, h float64) {
	x, y, w, h = l.length(n, "x", room[0]), l.length(n, "y", room[1]), room[0], room[1]
	if v := n.Get("width"); v != "" && v != "auto" {
		w = l.length(n, "width", room[0])
	}
	if v := n.Get("height"); v != "" && v != "auto" {
		h = l.length(n, "height", room[1])
	}
	return x, y, w, h
}

// around is the left, top, right and bottom of what n draws, in the units of n. m is
// where these are put in the drawing.
func (l *svgLooker) around(n *dom.Node, m css.Matrix, room [2]float64) (r [4]float64, ok bool) {
	st := l.p.Styles[n]
	if st == nil || st.Display == "none" {
		return r, false
	}
	add := func(x, y float64) {
		if !ok {
			r, ok = [4]float64{x, y, x, y}, true
		}
		r = [4]float64{min(r[0], x), min(r[1], y), max(r[2], x), max(r[3], y)}
	}
	inside := func(c *dom.Node, to css.Matrix, room [2]float64) {
		if o, ok := l.around(c, m.Mul(to), room); ok {
			for _, p := range [4][2]float64{{o[0], o[1]}, {o[2], o[1]}, {o[2], o[3]}, {o[0], o[3]}} {
				add(to.A*p[0]+to.C*p[1]+to.E, to.B*p[0]+to.D*p[1]+to.F)
			}
		}
	}
	all := func(n *dom.Node, to css.Matrix, room [2]float64) {
		for _, c := range n.Children {
			if cs := l.p.Styles[c]; c.Type == dom.TypeElement && c.NS == "svg" && cs != nil {
				inside(c, to.Mul(l.moves(c, cs)), room)
			}
		}
	}
	view := func(n *dom.Node, x, y, w, h float64) {
		if fit, ok := svgView(n, w, h); ok {
			vw, vh := svgRoom(n, w, h)
			all(n, css.Matrix{A: 1, D: 1, E: x, F: y}.Mul(fit), [2]float64{vw, vh})
		}
	}
	switch n.Tag {
	case "g", "a", "switch":
		all(n, css.Matrix{A: 1, D: 1}, room)
	case "svg":
		x, y, w, h := l.within(n, room)
		view(n, x, y, w, h)
	case "use":
		ref := n.Get("href")
		if ref == "" {
			ref = n.Get("xlink:href")
		}
		of := l.byID(n, strings.TrimPrefix(ref, "#"))
		if of == nil || of.NS != "svg" || l.uses > 8 {
			return r, false
		}
		l.uses++
		defer func() { l.uses-- }()
		x, y, w, h := l.within(n, room)
		if of.Tag == "symbol" || of.Tag == "svg" {
			view(of, x, y, w, h)
		} else if os := l.p.Styles[of]; os != nil {
			inside(of, css.Matrix{A: 1, D: 1, E: x, F: y}.Mul(l.moves(of, os)), room)
		}
	case "image":
		b := l.picture(n, room)
		add(b[0], b[1])
		add(b[0]+b[2], b[1]+b[3])
	case "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
		s := l.shape(n, m, room)
		if s == nil {
			return r, false
		}
		b, wide := s.Bounds(), 0.0
		if v := st.SVG.Get("stroke"); l.lines && v != "" && v != "none" {
			wide = 0.5
			if v := st.SVG.Get("stroke-width"); v == "" {
			} else if f, err := strconv.ParseFloat(v, 64); err == nil {
				wide = f / 2
			} else if l.p.styler != nil {
				if px, ok := l.p.styler.ToPx(v, st, math.Sqrt((room[0]*room[0]+room[1]*room[1])/2)); ok {
					wide = px / 2
				}
			}
			if n.Get("vector-effect") == "non-scaling-stroke" {
				wide /= max(math.Sqrt(math.Abs(m.A*m.D-m.B*m.C)), 1e-9)
			}
		}
		add(b[0]-wide, b[1]-wide)
		add(b[0]+b[2]+wide, b[1]+b[3]+wide)
	}
	return r, ok
}
