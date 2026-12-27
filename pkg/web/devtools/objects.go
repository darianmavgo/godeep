package devtools

import (
	"context"
	"errors"
	"math"
	"strconv"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/js"
	"godeep/pkg/web/v8/value"
)

// resolve gives a node as an object of the console.
func (d *tree) resolve(c *Call) (any, error) {
	var in struct {
		ID      *int   `json:"nodeId"`
		Backend *int   `json:"backendNodeId"`
		Group   string `json:"objectGroup"`
		World   *int   `json:"executionContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if (in.ID != nil) == (in.Backend != nil) {
		return nil, errors.New("Either nodeId or backendNodeId must be specified.")
	}
	var n *dom.Node
	if in.ID != nil {
		n = d.t.Node(*in.ID)
	} else {
		n = d.t.OfBackend(*in.Backend)
	}
	if n == nil {
		return nil, errors.New("No node with given id found")
	}
	// The console has the scripts of the tab's own page only, not those of frames.
	w, err := d.s.run.world()
	if err != nil {
		return nil, err
	}
	if d.t.Page(n) != w.page || in.World != nil && *in.World != w.id {
		return nil, errors.New("Node with given id does not belong to the document")
	}
	o, err := d.s.NodeObject(n, in.Group)
	if err != nil {
		return nil, err
	}
	return map[string]any{"object": o}, nil
}

// eventListener is DOMDebugger.EventListener.
type eventListener struct {
	Type     string        `json:"type"`
	Capture  bool          `json:"useCapture"`
	Passive  bool          `json:"passive"`
	Once     bool          `json:"once"`
	Script   string        `json:"scriptId"`
	Line     int           `json:"lineNumber"`
	Column   int           `json:"columnNumber"`
	Handler  *RemoteObject `json:"handler,omitempty"`
	Original *RemoteObject `json:"originalHandler,omitempty"`
	Node     int           `json:"backendNodeId,omitempty"`
}

// listeners gives those of an object, and of the nodes below it down to a depth.
func (b *breaker) listeners(c *Call) (any, error) {
	var in struct {
		Object string `json:"objectId"`
		Depth  *int   `json:"depth"`
		Pierce bool   `json:"pierce"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := b.s.run.object(in.Object)
	if err != nil {
		return nil, err
	}
	out := []eventListener{}
	w.page.Runtime.Do(false, 0, func(ctx context.Context) {
		var capturing, others []eventListener
		add := func(v value.Value, n *dom.Node) error {
			l, err := w.page.Runtime.HeardAt(ctx, v)
			if err != nil {
				return err
			}
			for _, h := range l {
				one, err := b.listener(w, o.group, h)
				if err != nil {
					return err
				}
				if n != nil {
					one.Node = b.t.Backend(n)
				}
				if h.Capture {
					capturing = append(capturing, one)
				} else {
					others = append(others, one)
				}
			}
			return nil
		}
		n := js.NodeOf(o.v)
		if n == nil {
			err = add(o.v, nil)
		} else {
			depth := 1
			if in.Depth != nil {
				if depth = *in.Depth; depth < 0 {
					depth = math.MaxInt
				}
			}
			b.below(n, depth, in.Pierce, func(n *dom.Node) {
				if err != nil {
					return
				}
				var v value.Value
				if v, err = w.page.Runtime.NodeValue(ctx, n); err == nil {
					err = add(v, n)
				}
			})
		}
		out = append(append(out, capturing...), others...)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"listeners": out}, nil
}

func (b *breaker) listener(w *world, group string, h js.Heard) (l eventListener, err error) {
	l = eventListener{Type: h.Type, Capture: h.Capture, Passive: h.Passive, Once: h.Once, Script: "0", Line: -1, Column: -1}
	for f := h.Func.Fn(); f != nil && f.Bound != nil; f = h.Func.Fn() {
		h.Func = f.Bound.Target // as Blink does
	}
	if f := h.Func.Fn(); f != nil {
		if at := w.in.LocationOf(f); at != nil {
			l.Script, l.Line, l.Column = strconv.Itoa(at.Script), at.Line, at.Column
		}
	}
	if group == "" {
		return l, nil
	}
	if l.Handler, err = w.remote(h.Func, group, idOnly); err != nil {
		return l, err
	}
	l.Original, err = w.remote(h.Given, group, idOnly)
	return l, err
}

// below calls fn for n and what is in it, so many levels deep, in shadow trees too if
// pierce is set. Frames are left out: their scripts have no objects in the console yet.
func (b *breaker) below(n *dom.Node, depth int, pierce bool, fn func(*dom.Node)) {
	fn(n)
	if depth--; depth <= 0 {
		return
	}
	if pierce && n.ShadowRoot != nil {
		b.below(n.ShadowRoot, depth, pierce, fn)
	}
	for _, c := range b.t.inner(n) {
		b.below(c, depth, pierce, fn)
	}
}
