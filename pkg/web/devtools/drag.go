package devtools

import (
	"encoding/json"
	"math"
	"strings"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// Dragging by a client (Chromium's content/browser/devtools/protocol/input_handler.cc).

type dragItem struct {
	MimeType string  `json:"mimeType"`
	Data     string  `json:"data"`
	Title    *string `json:"title,omitempty"`
	BaseURL  string  `json:"baseURL,omitempty"`
}

type dragData struct {
	Items []dragItem `json:"items"`
	Files []string   `json:"files,omitempty"`
	Mask  int        `json:"dragOperationsMask"`
}

// intercept has the client hear of the drags of the page, and do the rest of them.
func (in *input) intercept(c *Call) (any, error) {
	var a struct{ Enabled bool }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "enabled"); err != nil {
		return nil, err
	}
	in.intercepts = a.Enabled
	in.taker(c.Page)
	return nil, nil
}

func (in *input) taker(p *content.Page) {
	if p == nil {
		return
	}
	if !in.intercepts {
		if in.took {
			p.DragTaker, in.took = nil, false
		}
		return
	}
	in.took = true
	p.DragTaker = func(d content.DragData) bool {
		out := dragData{Items: []dragItem{}, Mask: d.Mask}
		for _, it := range d.Items {
			if it.File != "" {
				continue
			}
			i := dragItem{MimeType: it.Type, Data: it.Data, Title: it.Title, BaseURL: it.Base}
			if it.Type == "text/html" && it.Base == "" {
				i.BaseURL = "about:blank#blocked"
			}
			out.Items = append(out.Items, i)
		}
		in.s.Event("Input.dragIntercepted", map[string]any{"data": out})
		return true
	}
}

// giveUp ends the drag that the mouse has begun, if there is one.
func (in *input) giveUp(c *Call) (any, error) {
	return in.act(c, content.Held{}, func(p *content.Page, _ *dom.Node) (res content.ClickResult) {
		if p.Dragging() {
			p.CancelDrag()
			res.Changed = true
		}
		return res
	})
}

func (in *input) drag(c *Call) (any, error) {
	var a struct {
		Type      string
		X, Y      float64
		Data      dragData
		Modifiers int
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "type", "x", "y", "data"); err != nil {
		return nil, err
	}
	var parts struct {
		Data struct {
			Items []map[string]json.RawMessage
			Mask  *int `json:"dragOperationsMask"`
		}
	}
	_ = json.Unmarshal(c.Params, &parts)
	missing := func(what string) error {
		return &Error{Code: invalidParams, Message: "Invalid parameters", Data: "Failed to deserialize params.data." + what + " - BINDINGS: mandatory field missing"}
	}
	if parts.Data.Mask == nil {
		return nil, missing("dragOperationsMask")
	} else if parts.Data.Items == nil {
		return nil, missing("items")
	}
	for _, it := range parts.Data.Items {
		for _, k := range []string{"data", "mimeType"} {
			if _, ok := it[k]; !ok {
				return nil, missing("items." + k)
			}
		}
	}
	if math.IsNaN(a.X) || math.IsInf(a.X, 0) || math.IsNaN(a.Y) || math.IsInf(a.Y, 0) {
		return nil, invalid("Invalid coordinates")
	}
	switch a.Type {
	case "dragEnter", "dragOver", "drop", "dragCancel":
	default:
		return nil, invalid("Unexpected event type '%s'", a.Type)
	}
	d := content.DragData{Mask: a.Data.Mask, Files: a.Data.Files}
	for _, it := range a.Data.Items {
		d.Items = append(d.Items, content.DragItem{Type: strings.ToLower(it.MimeType), Data: it.Data, Title: it.Title, Base: it.BaseURL})
	}
	held := heldOf(a.Modifiers)
	return in.act(c, held, func(p *content.Page, focused *dom.Node) (res content.ClickResult) {
		_, _, left, top := p.Viewport()
		x, y := a.X+left, a.Y+top
		p.Held = held
		switch a.Type {
		case "dragEnter":
			p.DragEnter(d, x, y, 0)
		case "dragOver":
			p.DragMove(d.Mask, x, y, 0)
		case "drop":
			op := p.DragMove(d.Mask, x, y, 0)
			res = p.Drop(d, x, y, 0, focused)
			p.DragEnd(x, y, op)
		case "dragCancel":
			p.DragCancel(x, y)
		}
		res.Changed = true
		return res
	})
}
