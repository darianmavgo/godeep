package layout

import "godeep/pkg/web/dom"

// HitTest returns the deepest element under the document point (x, y): the
// element of an inline run when the point is on one, else the innermost box.
// Later siblings paint over earlier ones, so they are tested first.
func (b *Box) HitTest(x, y float64) *dom.Node {
	if b == nil {
		return nil
	}
	inside := x >= b.X && x < b.X+b.W && y >= b.Y && y < b.Y+b.H
	if !inside && b.clips() {
		return nil
	}
	for i := len(b.Children) - 1; i >= 0; i-- {
		if n := b.Children[i].HitTest(x, y); n != nil {
			return n
		}
	}
	visible := b.Style == nil || (b.Style.Visibility != "hidden" && b.Style.Visibility != "collapse" && b.Style.PointerEvents != "none")
	if visible {
		for _, ln := range b.Lines {
			if y < ln.Y || y >= ln.Y+ln.H {
				continue
			}
			for _, r := range ln.Runs {
				if r.Box != nil {
					if n := r.Box.HitTest(x, y); n != nil {
						return n
					}
					continue
				}
				if x >= r.X && x < r.X+r.W && r.Node != nil {
					return r.Node
				}
			}
		}
		if inside {
			return b.Node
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
	if b.clips() {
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

// clips reports whether what sticks out of b is hidden. The page itself scrolls.
func (b *Box) clips() bool {
	return b.Style != nil && !b.Anon && b.Style.Overflow == "hidden" && !(b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body"))
}
