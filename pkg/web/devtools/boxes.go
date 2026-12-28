package devtools

import (
	"errors"
	"math"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// Where nodes are: DOM.getBoxModel and what is like it.

// quad is DOM.Quad.
type quad = [8]float64

// exact makes numbers those that Chromium has, which are of 32 bits.
func exact(l ...*quad) {
	for _, q := range l {
		for i := range q {
			q[i] = float64(float32(q[i]))
		}
	}
}

// out turns what is in the window of p, a page in frames, into what is in the tab's.
func (t *Nodes) out(p *content.Page, l ...*quad) {
	defer exact(l...)
	for doc := p.Doc; ; {
		at := t.owner(doc)
		if at == nil {
			return
		}
		doc = at.Document()
		around := t.Page(at)
		if around == nil {
			return
		}
		x, y, zoom := around.FrameAt(at)
		for _, q := range l {
			for i := 0; i < len(q); i += 2 {
				q[i], q[i+1] = q[i]*zoom+x, q[i+1]*zoom+y
			}
		}
	}
}

// Quads are the boxes of n in the tab's window. ok is false if it has none.
func (t *Nodes) Quads(n *dom.Node) (q content.Quads, ok bool) {
	p := t.Page(n)
	if p == nil {
		return q, false
	}
	if q, ok = p.QuadsOf(n); ok {
		t.out(p, &q.Content, &q.Padding, &q.Border, &q.Margin)
	}
	return q, ok
}

func (d *tree) boxModel(c *Call) (any, error) {
	n, err := d.named(c)
	if err != nil {
		return nil, err
	}
	if l, x, y, w, h := d.t.wordQuads(n); l != nil {
		if n.Tag == "text" { // as in Chromium
			w, h = x, y
		}
		q := l[0]
		return map[string]any{"model": map[string]any{"content": q, "padding": q, "border": q, "margin": q, "width": math.Round(w), "height": math.Round(h)}}, nil
	}
	if q, ok := d.t.drawn(n); ok {
		x0, y0, x1, y1 := boundsOf([]quad{q})
		w, h := math.Ceil(x1)-math.Floor(x0), math.Ceil(y1)-math.Floor(y0)
		return map[string]any{"model": map[string]any{"content": q, "padding": q, "border": q, "margin": q, "width": w, "height": h}}, nil
	}
	q, ok := d.t.Quads(n)
	if !ok {
		return nil, errors.New("Could not compute box model.")
	}
	model := map[string]any{
		"content": q.Content, "padding": q.Padding, "border": q.Border, "margin": q.Margin,
		"width": math.Round(q.Width), "height": math.Round(q.Height),
	}
	if bounds, shape, around, ok := (highlighter{t: d.t, zoom: 1}).shape(n); ok {
		if around == nil {
			around = []any{}
		}
		model["shapeOutside"] = map[string]any{"bounds": bounds, "shape": shape, "marginShape": around}
	}
	return map[string]any{"model": model}, nil
}

// named is the node that a command names in one of the three ways.
func (d *tree) named(c *Call) (*dom.Node, error) {
	var in NodeRef
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return d.t.Find(in)
}

func (d *tree) contentQuads(c *Call) (any, error) {
	n, err := d.named(c)
	if err != nil {
		return nil, err
	}
	if l, _, _, _, _ := d.t.wordQuads(n); l != nil {
		return map[string]any{"quads": l}, nil
	}
	if q, ok := d.t.drawn(n); ok {
		return map[string]any{"quads": []quad{q}}, nil
	}
	l := []quad{}
	if p := d.t.Page(n); p != nil {
		l = append(l, p.ContentQuads(n)...)
		for i := range l {
			d.t.out(p, &l[i])
		}
	} else {
		return nil, errors.New("Could not compute content quads.")
	}
	return map[string]any{"quads": l}, nil
}

// drawn is where the part n of a drawing is shown in the tab's window. ok is false if n
// is something else.
func (t *Nodes) drawn(n *dom.Node) (q quad, ok bool) {
	p := t.Page(n)
	if p == nil || n.NS != "svg" {
		return q, false
	}
	if _, q, ok = p.DrawnQuad(n); ok {
		t.out(p, &q)
	}
	return q, ok
}

// boundsOf is the rectangle around l.
func boundsOf(l []quad) (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range l {
		for i := 0; i < len(q); i += 2 {
			x0, y0, x1, y1 = min(x0, q[i]), min(y0, q[i+1]), max(x1, q[i]), max(y1, q[i+1])
		}
	}
	return
}

func (d *tree) atPoint(c *Call) (any, error) {
	var in struct {
		X, Y int
		All  bool `json:"ignorePointerEventsNone"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	var n *dom.Node
	if c.Page != nil && c.Page.InView(float64(in.X), float64(in.Y)) {
		if n = c.Page.NodeAt(float64(in.X), float64(in.Y)); in.All {
			n = c.Page.AnyNodeAt(float64(in.X), float64(in.Y))
		}
	}
	for n != nil && n.Type == dom.TypeText {
		n = n.Up()
	}
	if n == nil {
		return nil, errors.New("No node found at given location")
	}
	out := map[string]any{"backendNodeId": d.t.Backend(n), "frameId": d.t.FrameIDOf(n.Document())}
	if d.t.on && d.t.Known(c.Page.Doc) != 0 {
		out["nodeId"] = d.t.Push(n)
	}
	return out, nil
}

func (d *tree) scrollTo(c *Call) (any, error) {
	var in struct {
		NodeRef
		Rect *struct{ X, Y, Width, Height float64 } `json:"rect"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	p := d.t.Page(n)
	if p == nil || n.ShadowRootNode().Type != dom.TypeDocument {
		return nil, errors.New("Node is detached from document")
	}
	laid := func(n *dom.Node) bool {
		if _, ok := p.QuadsOf(n); ok {
			return true
		}
		_, ok := d.t.drawn(n)
		return ok
	}
	if !laid(n) {
		// What is shown in its place, if anything is.
		var first func(n *dom.Node) *dom.Node
		first = func(n *dom.Node) *dom.Node {
			for _, c := range n.ShownChildren() {
				if laid(c) {
					return c
				}
				if st := p.Styles[c]; st != nil && st.Display == "contents" {
					if in := first(c); in != nil {
						return in
					}
				}
			}
			return nil
		}
		if n = first(n); n == nil {
			return nil, errors.New("Node does not have a layout object")
		}
	}
	if n.Type != dom.TypeElement && n.Type != dom.TypeText {
		return nil, nil
	}
	if in.Rect == nil {
		_, err = d.t.do(n, "show")
	} else {
		_, err = d.t.do(n, "show", in.Rect.X, in.Rect.Y, in.Rect.Width, in.Rect.Height)
	}
	return nil, err
}

func (d *tree) focus(c *Call) (any, error) {
	n, err := d.named(c)
	if err != nil {
		return nil, err
	}
	if n.Type != dom.TypeElement {
		return nil, errors.New("Node is not an Element")
	}
	if ok, err := d.t.do(n, "focus"); err != nil || ok != true {
		return nil, errors.New("Element is not focusable")
	}
	return nil, nil
}
