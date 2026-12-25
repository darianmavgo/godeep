package js

import (
	"math"

	"godeep/pkg/web/dom"
)

// Meeter is a Host that knows what of an element can be seen, and what its box
// is made of; see pkg/web/content/meet.go.
type Meeter interface {
	Meet(target, root *dom.Node, at [4]float64, rootMargin, scrollMargin Margin) Meeting
	Unhidden(target *dom.Node, at [4]float64) bool
	BoxOf(n *dom.Node) (w, h float64, border, pad [4]float64, ok bool)
}

// Edge is one side of a margin, in pixels or percent.
type Edge struct {
	N       float64
	Percent bool
}

// Of is how wide it is at something size wide or high.
func (e Edge) Of(size float64) float64 {
	if e.Percent {
		return math.Trunc(e.N * size / 100)
	}
	return e.N
}

// Margin is top, right, bottom and left.
type Margin [4]Edge

// Meeting is what of an element shows in a root: Part, if it is Hit at all, of
// Root. All is empty if it isn't OK: the root doesn't hold the element.
type Meeting struct {
	OK, Hit    bool
	Part, Root [4]float64
}

func marginOf(v any) (m Margin) {
	list, _ := v.([]any)
	for i := range min(len(list)/2, 4) {
		m[i] = Edge{toFloat(list[2*i]), list[2*i+1] == true}
	}
	return m
}

func rectList(r [4]float64) []any { return []any{r[0], r[1], r[2] - r[0], r[3] - r[1]} }

// meet is for 30_bom.js: [OK, hit, the target's x, y, w, h, those of the
// part, of the root, whether nothing hides it].
func (d *DOM) meet(n *dom.Node, root any, at, margin, scroll any, look bool) any {
	host, ok := d.host.(Meeter)
	if !ok || n == nil {
		return []any{false}
	}
	var r [4]float64
	if list, ok := at.([]any); ok && len(list) == 4 { // of an element of a drawing
		x, y := toFloat(list[0]), toFloat(list[1])
		r = [4]float64{x, y, x + toFloat(list[2]), y + toFloat(list[3])}
	} else {
		x, y, w, h, ok := d.rect(n)
		if !ok {
			return []any{false}
		}
		r = [4]float64{x, y, x + w, y + h}
	}
	var in *dom.Node
	if id := toInt(root); id != 0 {
		if in = d.Node(id); in == nil {
			return []any{false}
		}
	}
	m := host.Meet(n, in, r, marginOf(margin), marginOf(scroll))
	if !m.OK {
		return []any{false}
	}
	return []any{true, m.Hit, rectList(r), rectList(m.Part), rectList(m.Root), look && m.Hit && host.Unhidden(n, r)}
}

// sizes is for ResizeObserver: [w and h of the content, left and top padding,
// w and h of the box], nil if n has none of its own.
func (d *DOM) sizes(n *dom.Node) any {
	if host, ok := d.host.(Meeter); ok && d.shown(n) {
		w, h, border, pad, own := host.BoxOf(n)
		if !own {
			if w == 0 && h == 0 || d.host.ComputedStyle(n, "display") == "inline" && !replaced(n) {
				return nil
			}
			for i, side := range [4]string{"top", "right", "bottom", "left"} {
				border[i], pad[i] = d.px(n, "border-"+side+"-width"), d.px(n, "padding-"+side)
			}
		}
		return []any{max(0, w-border[1]-border[3]-pad[1]-pad[3]), max(0, h-border[0]-border[2]-pad[0]-pad[2]), pad[3], pad[0], w, h}
	}
	return nil
}

func replaced(n *dom.Node) bool {
	switch n.Tag {
	case "img", "canvas", "video", "iframe", "embed", "object", "svg", "input", "select", "textarea", "audio", "button":
		return true
	}
	return false
}
