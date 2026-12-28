package devtools

import (
	"math"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// shape is the shape of the float n that text goes around, as steps of a path,
// and that with its margin, nil if it has none.
func (h highlighter) shape(n *dom.Node) (bounds quad, shape, around []any, ok bool) {
	p := h.t.Page(n)
	if p == nil || n.Type != dom.TypeElement {
		return
	}
	s, x, y := p.FloatShape(n)
	if s == nil {
		return
	}
	path := func(l []layout.PathStep) (out []any) {
		for _, step := range l {
			out = append(out, step.Do)
			for _, at := range step.At {
				var q quad
				q[0], q[1] = math.Floor(unit(x+at[0])+.5), math.Floor(unit(y+at[1])+.5)
				h.t.out(p, &q)
				h.larger(&q)
				out = append(out, q[0], q[1])
			}
		}
		return points(out...)
	}
	// Chromium has the place of the box that the shape is in twice in its top.
	b := s.Bounds
	return h.local(n, b[0], b[1]+s.Top, b[2]-b[0], b[3]-b[1]), path(s.Shape), path(s.Around), true
}
