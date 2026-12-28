package devtools

import (
	"errors"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

func (d *tree) boundary(c *Call) (any, error) {
	var in struct {
		ID int `json:"nodeId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	if p := d.t.Page(n); p != nil {
		if of := p.RelayoutBoundary(n); of != nil {
			return map[string]int{"nodeId": d.t.Push(of)}, nil
		}
	}
	return nil, errors.New("No layout object for node, perhaps orphan or hidden node")
}

func (d *tree) fileInfo(c *Call) (any, error) {
	var in struct {
		ID string `json:"objectId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := d.s.run.object(in.ID)
	if err != nil {
		return nil, err
	}
	path, ok := w.page.Runtime.FilePath(o.v)
	if !ok {
		return nil, errors.New("Object id doesn't reference a File")
	}
	return map[string]string{"path": path}, nil
}

// marked is a text that the session has marked as misspelled.
type marked struct {
	page *content.Page
	*content.Misspelled
}

func (d *tree) setMark(c *Call) (any, error) {
	var in struct {
		NodeRef
		Kind  string `json:"type"`
		Start int    `json:"start"`
		End   int    `json:"end"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	p := d.t.Page(n)
	switch {
	case p == nil || n.ShadowRootNode().Type != dom.TypeDocument:
		return nil, errors.New("Node is detached from document")
	case n.Type != dom.TypeElement:
		return nil, invalid("Node is not an element")
	case in.Start < 0 || in.End <= in.Start:
		return nil, invalid("Start must be non-negative and less than end")
	}
	m, err := p.MarkText(n, in.Kind, in.Start, in.End)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if m != nil {
		d.marked = append(d.marked, marked{p, m})
	}
	return nil, nil
}

func (d *tree) clearMarks(*Call) (any, error) {
	d.unmark()
	return nil, nil
}

func (d *tree) unmark() {
	for _, m := range d.marked {
		m.page.UnmarkText(m.Misspelled)
	}
	d.marked = nil
}
