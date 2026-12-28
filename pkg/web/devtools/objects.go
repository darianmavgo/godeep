package devtools

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8/value"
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
	page := d.t.Page(n)
	w, err := d.s.run.of(page)
	if err != nil {
		return nil, err
	}
	if in.World != nil {
		if w = d.s.run.at(*in.World); w == nil || !w.page.Reaches(page) {
			return nil, errors.New("Node with given id does not belong to the document")
		}
	}
	o, err := d.s.run.nodeObject(w, n, page, in.Group)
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
	var capturing, others []eventListener
	add := func(ctx context.Context, at *world, v value.Value, n *dom.Node) error {
		l, err := at.page.Runtime.HeardAt(ctx, v)
		if err != nil {
			return err
		}
		for _, h := range l {
			of, f := b.s.run.home(at, h.Func)
			from := of
			if x := b.s.run.apartOf(of, f); x != nil {
				of = x
			}
			if !in.Pierce && (b.s.run.worldAt(at.page, of) != w || b.s.run.foreign(of, f)) {
				continue // of another page, world or client
			}
			if from != at {
				_, h.Given = b.s.run.home(at, h.Given)
				h.Func = f
			}
			one, err := b.listener(of, o.group, h)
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
	n := w.page.Runtime.NodeBehind(o.v)
	if n == nil {
		home, v := b.s.run.home(w, o.v)
		home.page.Runtime.Do(false, 0, func(ctx context.Context) { err = add(ctx, home, v, nil) })
	} else {
		depth := 1
		if in.Depth != nil {
			if depth = *in.Depth; depth < 0 {
				depth = math.MaxInt
			}
		}
		var l []*dom.Node
		b.below(n, depth, in.Pierce, func(n *dom.Node) { l = append(l, n) })
		for len(l) > 0 && err == nil { // the nodes of a page at a time
			at := w
			page := b.t.Page(l[0])
			if page != nil && page != w.page {
				if at, err = b.s.run.of(page); err != nil {
					break
				}
			}
			k := 1
			for k < len(l) && b.t.Page(l[k]) == page {
				k++
			}
			at.page.Runtime.Do(false, 0, func(ctx context.Context) {
				for _, n := range l[:k] {
					var v value.Value
					if v, err = at.page.Runtime.NodeValue(ctx, n); err == nil {
						err = add(ctx, at, v, n)
					}
					if err != nil {
						return
					}
				}
			})
			l = l[k:]
		}
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"listeners": append(append(out, capturing...), others...)}, nil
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
	if pierce {
		if doc := b.t.frameDoc(n); doc != nil {
			b.below(doc, depth, pierce, fn)
		}
	}
	for _, c := range b.t.inner(n) {
		b.below(c, depth, pierce, fn)
	}
}
