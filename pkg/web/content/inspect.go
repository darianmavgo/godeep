package content

import (
	"math"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// What the developer tools (package devtools) ask of a page.

// FramePage is the page that the frame n of p shows, nil if it has none.
func (p *Page) FramePage(n *dom.Node) *Page {
	f := p.frames[n]
	switch {
	case f == nil:
		return nil
	case f.page != nil:
		return f.page
	}
	return f.live
}

// FrameApart reports whether the iframe n shows a page of another site, which is a target of
// its own.
func (p *Page) FrameApart(n *dom.Node) bool {
	r := p.framed[n]
	return r != nil && r.far
}

// FrameArrives reports whether the page of the iframe n is only just being read. What it
// showed before is gone already, which nobody has seen yet.
func (p *Page) FrameArrives(n *dom.Node) bool {
	f := p.frames[n]
	return f != nil && f.asked && f.page == nil && f.live == nil
}

// Frames calls fn for the frames of p that show a page, in no order.
func (p *Page) Frames(fn func(n *dom.Node, sub *Page)) {
	for n := range p.frames {
		if sub := p.FramePage(n); sub != nil {
			fn(n, sub)
		}
	}
}

// BaseURL is what addresses in the document are relative to.
func (p *Page) BaseURL() string {
	if p.Base != nil {
		return p.Base.String()
	}
	return p.URL
}

// Parts are the pseudo-elements that n has now, in the order of the tree.
func (p *Page) Parts(n *dom.Node) (tags []string) {
	p.settleStyles(n)
	st := p.Styles[n]
	if st == nil {
		return nil
	}
	if st.Before != nil {
		tags = append(tags, "::before")
	}
	if st.After != nil {
		tags = append(tags, "::after")
	}
	if layout.HasMarker(st) {
		tags = append(tags, "::marker")
	}
	if st.Behind != nil && n.Top != 0 {
		tags = append(tags, "::backdrop")
	}
	return tags
}

// Address is the document's URL, as scripts see it.
func (p *Page) Address() string {
	switch {
	case p.srcdoc:
		return aboutSrcdoc
	case p.blank:
		return aboutBlank
	}
	return p.URL
}

// Scrolls reports whether the person can scroll n, a box or the document.
func (p *Page) Scrolls(n *dom.Node) bool {
	x, y := true, true
	if n == p.Doc {
		p.boxIndex()
		x, y = p.windowScrolls()
	} else if n.Type != dom.TypeElement {
		return false
	} else if _, x, y = p.boxIndex().Box(n).Scrollable(); !x && !y {
		return false
	}
	_, can, ok := p.scrolledTo(n)
	return ok && (x && can[1][0] > can[0][0] || y && can[1][1] > can[0][1])
}

// windowScrolls reports whether the person may scroll the window each way: the root
// element or the body can be against it.
func (p *Page) windowScrolls() (x, y bool) {
	x, y = true, true
	for _, n := range []*dom.Node{p.Doc.First("html"), p.Doc.First("body")} {
		st := p.Styles[n]
		if n == nil || st == nil {
			continue
		}
		if st.OverflowX != "visible" && st.OverflowX != "" || st.OverflowY != "visible" && st.OverflowY != "" {
			no := func(v string) bool { return v == "hidden" || v == "clip" }
			return !no(st.OverflowX), !no(st.OverflowY)
		}
	}
	return x, y
}

// Watch has fn called when the page may have become another: its tree, its styles or
// what its frames show. fn is called often and on the goroutine that has the page, in the
// middle of its work, so it must only note that. Each key has one fn; nil ends it.
func (p *Page) Watch(key any, fn func()) {
	if fn == nil {
		delete(p.watchers, key)
		return
	}
	if p.watchers == nil {
		p.watchers = map[any]func(){}
	}
	p.watchers[key] = fn
}

func (p *Page) tellWatchers() {
	for _, fn := range p.watchers {
		fn()
	}
}

// Quads are where the parts of n's box are shown in the page's window: the corners of
// each, from the top left on and clockwise, as x and y.
type Quads struct {
	Content, Padding, Border, Margin [8]float64
	Width, Height                    float64 // of the border box, before transforms
}

// boxed is the node that has the box of n in the layout, which is another one than n if
// that stands for a pseudo-element.
func (p *Page) boxed(n *dom.Node) *dom.Node {
	if strings.HasPrefix(n.Tag, "::") && n.Parent != nil {
		if in := p.boxIndex().Part(n.Parent, n.Tag); in != nil {
			return in
		}
	}
	return n
}

// corners are where the rectangle is shown that is in the layout of n.
func (p *Page) corners(n *dom.Node, x, y, w, h float64) (q [8]float64) {
	ix := p.boxIndex()
	down := ix.ShownAt(n, p.view())
	for i, c := range [4][2]float64{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}} {
		cx, cy := ix.At(n, c[0], c[1])
		q[2*i], q[2*i+1] = cx-p.scrollX, cy+down-p.scrollY
	}
	return q
}

// QuadsOf tells the boxes of n, an element, a text or the document. ok is false if it has none.
func (p *Page) QuadsOf(n *dom.Node) (q Quads, ok bool) {
	if n == p.Doc {
		p.ensureBox()
		w, h, _, _ := p.Viewport()
		all := [8]float64{0, 0, w, 0, w, h, 0, h}
		return Quads{all, all, all, all, w, h}, true
	}
	if p.boxless(n) {
		return q, false
	}
	if n.Type == dom.TypeText {
		l := p.ContentQuads(n)
		if len(l) == 0 {
			return q, false
		}
		x0, y0, x1, y1 := l[0][0], l[0][1], l[0][0], l[0][1]
		for _, r := range l {
			for i := 0; i < len(r); i += 2 {
				x0, y0, x1, y1 = min(x0, r[i]), min(y0, r[i+1]), max(x1, r[i]), max(y1, r[i+1])
			}
		}
		all := [8]float64{x0, y0, x1, y0, x1, y1, x0, y1}
		return Quads{all, all, all, all, all[4] - all[0], all[5] - all[1]}, true
	}
	n = p.boxed(n)
	ix := p.boxIndex()
	x, y, w, h, ok := ix.NodeRect(n)
	if !ok {
		return q, false
	}
	var border, pad, margin [4]float64
	if b := ix.Box(n); b != nil {
		border, pad, margin = b.BorderW, b.Pad, b.Margin
		grid := func(v float64) float64 { return math.Floor(v*64+0.05) / 64 } // as in Chromium: the sides then differ by what they are long
		around := func(a, b int) float64 { return border[a] + border[b] + pad[a] + pad[b] }
		inW, inH := grid(w-around(1, 3)), grid(h-around(0, 2))
		for i := range 4 {
			border[i], pad[i], margin[i] = grid(border[i]), grid(pad[i]), grid(margin[i])
		}
		x, y, w, h = grid(x), grid(y), inW+around(1, 3), inH+around(0, 2)
	} else if n.Type == dom.TypeElement && n.NS == "" {
		px := func(prop string) [4]float64 {
			var v [4]float64
			for i, side := range [4]string{"top", "right", "bottom", "left"} {
				v[i], _ = strconv.ParseFloat(strings.TrimSuffix(p.ComputedStyle(n, strings.Replace(prop, "*", side, 1)), "px"), 64)
			}
			return v
		}
		w = math.Ceil((x+w)*64)/64 - x // lines are in 64ths
		border, pad, margin = px("border-*-width"), px("padding-*"), px("margin-*")
		margin[0], margin[2] = 0, 0
	}
	in := func(by ...[4]float64) [8]float64 {
		x, y, w, h := x, y, w, h
		for _, b := range by {
			x, y, w, h = x+b[3], y+b[0], max(0, w-b[1]-b[3]), max(0, h-b[0]-b[2])
		}
		return p.corners(n, x, y, w, h)
	}
	return Quads{Content: in(border, pad), Padding: in(border), Border: in(), Margin: in([4]float64{-margin[0], -margin[1], -margin[2], -margin[3]}), Width: w, Height: h}, true
}

// ContentQuads are where n is shown: those of its box, or of its parts if it is inline.
func (p *Page) ContentQuads(n *dom.Node) (l [][8]float64) {
	p.ensureBox()
	ix := p.boxIndex()
	if n != p.Doc && ix.Box(n) == nil && n.Type == dom.TypeElement && n.NS == "" && len(n.ShownChildren()) > 0 {
		for _, c := range n.ShownChildren() {
			l = append(l, p.ContentQuads(c)...)
		}
		if len(l) > 0 || n.Tag != "slot" { // the text in a slot is known by the slot
			return l
		}
	}
	if n == p.Doc {
		q, _ := p.QuadsOf(n)
		return [][8]float64{q.Border}
	}
	if n.Type == dom.TypeText {
		r, down := p.TextRects(n, 0, len(n.Text)), 0.0
		if len(r) > 0 {
			down = ix.ShownAt(n.Parent, p.view())
		}
		for i := 0; i+3 < len(r); i += 4 {
			x, y, w, h := r[i]+p.scrollX, r[i+1]-down+p.scrollY, math.Ceil((r[i]+r[i+2])*64)/64-r[i], r[i+3]
			l = append(l, p.corners(n.Parent, x, y, w, h))
		}
		return l
	}
	n = p.boxed(n)
	for _, r := range ix.Pieces(n) {
		l = append(l, p.corners(n, r[0], r[1], r[2], r[3]))
	}
	return l
}

// FrameAt is where the inside of the frame n of p begins in the window of p, and how
// much larger it is shown than it is.
func (p *Page) FrameAt(n *dom.Node) (x, y, zoom float64) {
	if p.ensureBox() == nil {
		return 0, 0, 1
	}
	x, y, _, _ = p.frameRect(n)
	return x - p.scrollX, y + p.boxIndex().ShownAt(n, p.view()) - p.scrollY, p.Zoomed(n)
}

// InView reports whether a point of the document is in the window.
func (p *Page) InView(docX, docY float64) bool {
	w, h, _, _ := p.Viewport()
	x, y := docX-p.scrollX, docY-p.scrollY
	return x >= 0 && y >= 0 && x < w && y < h
}

// NodeAt is what is shown at a point of the document, in a frame if there is one.
func (p *Page) NodeAt(docX, docY float64) *dom.Node {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.NodeAt(x, y)
	}
	n := p.HitTest(docX, docY)
	if n == nil {
		return p.Doc.First("html")
	}
	return n
}

// Loaded reports whether the load event has come.
func (p *Page) Loaded() bool { return p.loaded }
