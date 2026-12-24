package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// HitTest returns the deepest element under the document point (x, y), with v
// in the window: the element of an inline run when the point is on one, else
// the innermost box. Later siblings paint over earlier ones, so they are
// tested first.
func (b *Box) HitTest(x, y float64, v View) *dom.Node {
	if b == nil {
		return nil
	}
	n := b.hit(x, y, b.Shift(0, Endless, v), v)
	for n != nil && n.Parent != nil && (n.Type == dom.TypeElement && (n.Tag == "" || strings.HasPrefix(n.Tag, "::"))) {
		n = n.Parent // what CSS makes isn't an element
	}
	return n
}

// hit is HitTest for a point of the page, in a box that is shown off below
// its place in the layout. What is painted last is looked at first.
func (b *Box) hit(x, pageY, off float64, v View) *dom.Node {
	if b == nil {
		return nil
	}
	if b.Turn != nil {
		if b.Turn.Away {
			return nil
		}
		y, ok := 0.0, false
		if x, y, ok = b.Turn.back(b, x, pageY-off); !ok {
			return nil
		}
		pageY = y + off
		v.base, v.baseOff, v.baseOut = b.Inside, off, b.Clips() && !b.contains(x, y)
	}
	if b.Style != nil && b.Style.Clip != nil && !b.Anon {
		if x0, y0, x1, y1, _, _ := b.Style.Clip.Within(b.W, b.H, b.Style.FontSize); x < b.X+x0 || x >= b.X+x1 || pageY-off < b.Y+y0 || pageY-off >= b.Y+y1 {
			return nil
		}
	}
	i := len(b.Layers) - 1
	for ; i >= 0 && b.Layers[i].Z >= 0; i-- {
		if n := b.Layers[i].hit(x, pageY, v); n != nil {
			return n
		}
	}
	y := pageY - off
	inside := b.contains(x, y)
	visible := b.Style == nil || (b.Style.Visibility != "hidden" && b.Style.Visibility != "collapse" && b.Style.PointerEvents != "none")
	if inside || !b.Clips() {
		if n := b.hitFlow(x, pageY, off, visible, v); n != nil {
			return n
		}
	}
	for ; i >= 0; i-- {
		if n := b.Layers[i].hit(x, pageY, v); n != nil {
			return n
		}
	}
	if inside && visible {
		return b.Node
	}
	return nil
}

func (b *Box) hitFlow(x, pageY, off float64, visible bool, v View) *dom.Node {
	for i := len(b.Children) - 1; i >= 0; i-- {
		if c := b.Children[i]; c != nil && !c.Layer {
			if n := c.hit(x, pageY, off, v); n != nil {
				return n
			}
		}
	}
	if !visible {
		return nil
	}
	y := pageY - off
	for _, ln := range b.Lines {
		if y < ln.Y || y >= ln.Y+ln.H {
			continue
		}
		for _, r := range ln.Runs {
			if r.Box != nil {
				if !r.Box.Layer {
					if n := r.Box.hit(x, pageY, off, v); n != nil {
						return n
					}
				}
				continue
			}
			if x >= r.X && x < r.X+r.W && r.Node != nil && !r.Hidden() {
				return r.Node
			}
		}
	}
	return nil
}

// Extent is the width and height that contain every box, line and run.
func (b *Box) Extent() (w, h float64) {
	extent(b, &w, &h)
	return w, h
}

func extent(b *Box, w, h *float64) {
	if b == nil {
		return
	}
	if b.X+b.W > *w {
		*w = b.X + b.W
	}
	if b.Y+b.H > *h {
		*h = b.Y + b.H
	}
	if b.Clips() {
		return
	}
	for _, ln := range b.Lines {
		if ln.Y+ln.H > *h {
			*h = ln.Y + ln.H
		}
		for _, r := range ln.Runs {
			if r.Box != nil {
				extent(r.Box, w, h)
				continue
			}
			if r.X+r.W > *w {
				*w = r.X + r.W
			}
		}
	}
	for _, c := range b.Children {
		extent(c, w, h)
	}
}

// Clips reports whether what sticks out of b is hidden. The page itself scrolls.
func (b *Box) Clips() bool {
	return b.Style != nil && !b.Anon && (b.Style.Overflow == "hidden" || b.Style.Contains(css.ContainPaint)) && !(b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body"))
}
