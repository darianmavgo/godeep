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
	if v.Generated && n != nil && n.Tag == "" && n.Parent != nil && strings.HasPrefix(n.Parent.Tag, "::") {
		n = n.Parent // the text in it
	}
	if v.Generated && n != nil && strings.HasPrefix(n.Tag, "::") {
		return n
	}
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
	visible := b.Style == nil || v.takes(b.Style)
	if inside || !b.Clips() {
		var u under
		if n := b.hitFlow(x, pageY, off, visible, v, &u); n != nil {
			return n
		}
		if u.float != nil {
			return u.float
		}
		if u.back != nil {
			return u.back
		}
	}
	for ; i >= 0; i-- {
		if n := b.Layers[i].hit(x, pageY, v); n != nil {
			return n
		}
	}
	if inside && b.Node != nil && b.Node.Tag == "svg" && !b.Anon {
		w, h := b.W-b.BorderW[1]-b.BorderW[3]-b.Pad[1]-b.Pad[3], b.H-b.BorderW[0]-b.BorderW[2]-b.Pad[0]-b.Pad[2]
		if n := v.part(b.Node, x-b.X-b.BorderW[3]-b.Pad[3], y-b.Y-b.BorderW[0]-b.Pad[0], w, h); n != nil {
			return n
		}
	}
	if inside && visible {
		return b.Node
	}
	return nil
}

// takes reports whether what has the style st can be under the mouse.
func (v *View) takes(st *css.Style) bool {
	return st.Visibility != "hidden" && st.Visibility != "collapse" && (v.All || st.PointerEvents != "none")
}

// part is what of the drawing n, which is w by h, is at x, y of it.
func (v *View) part(n *dom.Node, x, y, w, h float64) *dom.Node {
	if v.Part == nil || x < 0 || y < 0 || x >= w || y >= h {
		return nil
	}
	return v.Part(n, x, y, w, h)
}

// under is what is at a point of a box below its text: the float and the block that were
// painted last.
type under struct{ float, back *dom.Node }

// atomic reports whether b, which is in the flow of up, is painted in one go, and not its
// blocks, floats and text each with those of up.
func (b *Box) atomic(up *Box) bool {
	if b.Turn != nil || b.Image != nil || len(b.Layers) > 0 || b.Style != nil && !b.Anon && (b.Style.Clip != nil || b.Style.Space != nil) {
		return true
	}
	if b.Node != nil {
		switch b.Node.Tag {
		case "::marker", "svg", "img", "video", "canvas", "iframe", "object", "embed":
			return true
		}
	}
	if up.Style == nil || up.Anon {
		return false
	}
	switch up.Style.Display {
	case "flex", "inline-flex", "grid", "inline-grid":
		return true
	}
	return false
}

// hitFlow is the text, or what is painted with it, at a point of b. What else is there goes
// to u.
func (b *Box) hitFlow(x, pageY, off float64, visible bool, v View, u *under) *dom.Node {
	y := pageY - off
	for i := len(b.Children) - 1; i >= 0; i-- {
		c := b.Children[i]
		switch {
		case c == nil || c.Layer:
		case c.Style != nil && !c.Anon && (c.Style.Float == "left" || c.Style.Float == "right"):
			if u.float == nil {
				u.float = c.hit(x, pageY, off, v)
			}
		case c.atomic(b):
			if n := c.hit(x, pageY, off, v); n != nil {
				return n
			}
		default:
			inside, visible := c.contains(x, y), c.Style == nil || v.takes(c.Style)
			if inside || !c.Clips() {
				if n := c.hitFlow(x, pageY, off, visible, v, u); n != nil {
					return n
				}
			}
			if inside && visible && u.back == nil {
				u.back = c.Node
			}
		}
	}
	for _, ln := range b.Lines {
		for i := range ln.Runs { // a picture has its own style, and may be higher than the line
			r := &ln.Runs[i]
			if r.Box != nil || r.Node == nil || !r.picture() || x < r.X || x >= r.X+r.ImgW || y < r.Y || y >= r.Y+r.ImgH {
				continue
			}
			if r.Node.Tag == "svg" {
				if n := v.part(r.Node, x-r.X, y-r.Y, r.ImgW, r.ImgH); n != nil {
					return n
				}
			}
			if st := r.Style; st == nil && visible || st != nil && v.takes(st) {
				return r.Node
			}
		}
		if !visible || y < ln.Y || y >= ln.Y+ln.H {
			continue
		}
		for i := range ln.Runs {
			r := &ln.Runs[i]
			if r.Box == nil && r.picture() {
				continue
			}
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

// Clips reports whether what sticks out of b is hidden. The page itself scrolls,
// and a picture is drawn no larger than its box anyway.
func (b *Box) Clips() bool {
	if b.Style != nil && b.Node != nil && b.Node.NS == "" && len(b.Children)+len(b.Lines) == 0 && b.Style.OverflowX == "clip" && b.Style.OverflowY == "clip" {
		switch b.Node.Tag {
		case "img", "canvas", "video":
			return b.Style.Contains(css.ContainPaint)
		}
	}
	return b.Style != nil && !b.Anon && (b.Style.Overflow == "hidden" || b.Style.Contains(css.ContainPaint)) && !(b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body"))
}
