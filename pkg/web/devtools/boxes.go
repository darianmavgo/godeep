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

func (d *tree) atPoint(c *Call) (any, error) {
	var in struct {
		X, Y int
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	var n *dom.Node
	if c.Page != nil && c.Page.InView(float64(in.X), float64(in.Y)) {
		n = c.Page.NodeAt(float64(in.X), float64(in.Y))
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
	n, err := d.named(c)
	if err != nil {
		return nil, err
	}
	p := d.t.Page(n)
	if p == nil {
		return nil, errors.New("Node is detached from document")
	}
	if _, ok := p.QuadsOf(n); !ok {
		return nil, errors.New("Node does not have a layout object")
	}
	for n != nil && n.Type != dom.TypeElement {
		n = n.Up()
	}
	if n == nil {
		return nil, nil
	}
	_, err = d.t.do(n, "show")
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
