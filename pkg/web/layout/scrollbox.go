package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"math"
)

// Scrolling a box moves the boxes in it: what paints, hits and measures them
// finds them where they are shown. A layout starts with nothing scrolled.

// stuck is a sticky box in a box that scrolls: it moves with that, not with
// the window.
type stuck struct {
	box, in *Box
}

// Scrollable reports whether what is in b can be moved by scripts, and which
// ways by hand.
func (b *Box) Scrollable() (byScript, x, y bool) {
	if b == nil || !b.scrollport() {
		return false, false, false
	}
	hand := func(v string) bool { return v == "auto" || v == "scroll" || v == "overlay" }
	return true, hand(b.Style.OverflowX), hand(b.Style.OverflowY)
}

func (b *Box) scrollport() bool {
	return b.Clips() && b.Style.Overflow == "hidden" && b.Style.OverflowX != "clip" && b.Style.OverflowY != "clip"
}

// back reports whether b begins at its right, and at its bottom: what sticks out
// there can't be seen, and what does at the other side can be scrolled to, with
// positions below 0 (CSS Overflow 3, 2.2).
func (b *Box) back() (x, y bool) {
	st := b.Style
	if st == nil || b.Anon || b.Node != nil && b.Node.Tag == "html" && b.Node.NS == "" {
		return false, false // the window doesn't
	}
	if st.Display != "flex" && st.Display != "inline-flex" {
		return st.RTL, false
	}
	turned := st.FlexWrap == "wrap-reverse"
	switch st.FlexDirection { // which is turned round for text from the right
	case "column":
		return st.RTL != turned, false
	case "column-reverse":
		return st.RTL != turned, true
	}
	return st.FlexDirection == "row-reverse", turned
}

// ScrollLimits are the least and the greatest position that b can be scrolled to.
func (b *Box) ScrollLimits() (lo, hi [2]float64) {
	hi[0], hi[1] = b.ScrollRange()
	x, y := b.back()
	if x {
		lo[0], hi[0] = 0-hi[0], 0
	}
	if y {
		lo[1], hi[1] = 0-hi[1], 0
	}
	return lo, hi
}

// ScrollRange is how far what is in b can be moved.
func (b *Box) ScrollRange() (x, y float64) {
	w, h := b.scrollSize()
	x = max(0, math.Round(w)-math.Round(b.W-b.BorderW[1]-b.BorderW[3]))
	y = max(0, math.Round(h)-math.Round(b.H-b.BorderW[0]-b.BorderW[2]))
	if x < 1 {
		x = 0
	}
	if y < 1 {
		y = 0
	}
	return x, y
}

// ScrollTo moves what is in b so that x, y of it is at the top left, or as near
// as it can be. It reports whether anything moved.
func (b *Box) ScrollTo(x, y float64) bool {
	if !b.scrollport() {
		return false
	}
	lo, hi := b.ScrollLimits()
	x, y = max(lo[0], min(x, hi[0])), max(lo[1], min(y, hi[1]))
	dx, dy := b.Scrolled[0]-x, b.Scrolled[1]-y
	if dx == 0 && dy == 0 {
		return false
	}
	b.Scrolled = [2]float64{x, y}
	b.moveContents(dx, dy, holdsAbsolute(b.Style), holdsFixed(b.Style))
	b.settle()
	return true
}

// moveContents moves what is in b, apart from what is placed further out:
// absolute and fixed boxes that nothing up to the one that scrolls holds.
func (b *Box) moveContents(dx, dy float64, abs, fixed bool) {
	if b.Focused {
		b.CaretX += dx
		b.CaretY += dy
	}
	if b.base != 0 {
		b.base += dy
	}
	move := func(c *Box) {
		if c == nil {
			return
		}
		abs, fixed := abs, fixed
		if st := c.Style; st != nil && !c.Anon {
			if st.Position == "absolute" && !abs || st.Position == "fixed" && !fixed {
				return
			}
			abs, fixed = abs || holdsAbsolute(st), fixed || holdsFixed(st)
		}
		c.X += dx
		c.Y += dy
		c.moveContents(dx, dy, abs, fixed)
	}
	for i := range b.Lines {
		ln := &b.Lines[i]
		ln.Y += dy
		ln.Baseline += dy
		for j := range ln.Runs {
			ln.Runs[j].X += dx
			ln.Runs[j].Y += dy
			move(ln.Runs[j].Box)
		}
		for j := range ln.Inlines {
			ln.Inlines[j].X += dx
			ln.Inlines[j].Y += dy
		}
	}
	for i := range b.empties {
		b.empties[i].x += dx
		b.empties[i].y += dy
	}
	for _, c := range b.Children {
		move(c)
	}
}

// settle puts the sticky boxes in b where they are for how it is scrolled.
func (b *Box) settle() {
	from := [2]float64{b.X + b.BorderW[3] + b.Pad[3], b.Y + b.BorderW[0] + b.Pad[0]}
	to := [2]float64{b.X + b.W - b.BorderW[1] - b.Pad[1], b.Y + b.H - b.BorderW[2] - b.Pad[2]}
	backX, backY := b.back()
	for i := range b.sticky {
		s := &b.sticky[i]
		c, st := s.box, s.box.Style
		x := stick(c.X-c.stuck[0], c.W, from[0], to[0], st.Left, st.Right, st.FontSize)
		y := stick(c.Y-c.stuck[1], c.H, from[1], to[1], st.Top, st.Bottom, st.FontSize)
		if s.in == b { // and no further to where b begins than its margins let it
			if backX {
				x = min(x, max(0, to[0]-b.Scrolled[0]-c.Margin[1]-c.W-(c.X-c.stuck[0])))
			} else {
				x = max(x, min(0, from[0]-b.Scrolled[0]+c.Margin[3]-(c.X-c.stuck[0])))
			}
			if backY {
				y = min(y, max(0, to[1]-b.Scrolled[1]-c.Margin[2]-c.H-(c.Y-c.stuck[1])))
			} else {
				y = max(y, min(0, from[1]-b.Scrolled[1]+c.Margin[0]-(c.Y-c.stuck[1])))
			}
		} else { // it stays in what holds it
			p := s.in
			x = max(min(0, p.X+p.BorderW[3]+p.Pad[3]+c.Margin[3]-(c.X-c.stuck[0])), min(x, max(0, p.X+p.W-p.BorderW[1]-p.Pad[1]-c.Margin[1]-c.W-(c.X-c.stuck[0]))))
			y = max(min(0, p.Y+p.BorderW[0]+p.Pad[0]+c.Margin[0]-(c.Y-c.stuck[1])), min(y, max(0, p.Y+p.H-p.BorderW[2]-p.Pad[2]-c.Margin[2]-c.H-(c.Y-c.stuck[1]))))
		}
		if x != c.stuck[0] || y != c.stuck[1] {
			shiftBox(c, x-c.stuck[0], y-c.stuck[1])
			c.stuck = [2]float64{x, y}
		}
	}
}

// stick is how far something from at, size long, is moved to stay between from
// and to, less what near and far say.
func stick(at, size, from, to float64, near, far css.Length, font float64) (by float64) {
	if d, ok := css.Resolve(far, font, to-from); ok {
		by = min(0, to-d-size-at)
	}
	if d, ok := css.Resolve(near, font, to-from); ok {
		by = max(by, from+d-at)
	}
	return by
}

// findSticky gives the sticky boxes below root to the box that scrolls them.
// Those that go with the window stay as they are.
func findSticky(root *Box) {
	var walk func(b, port, in *Box)
	walk = func(b, port, in *Box) {
		if b == nil {
			return
		}
		b.held, b.stuck = false, [2]float64{}
		if port != nil && !b.Anon && b.Style != nil && b.Style.Position == "sticky" {
			b.held = true
			port.sticky = append(port.sticky, stuck{box: b, in: in})
		}
		if b.scrollport() {
			port = b
			b.sticky = nil
		}
		if !b.Anon {
			in = b
		}
		for i := range b.Lines {
			for j := range b.Lines[i].Runs {
				walk(b.Lines[i].Runs[j].Box, port, in)
			}
		}
		for _, c := range b.Children {
			walk(c, port, in)
		}
		if port == b && len(b.sticky) > 0 {
			b.settle()
		}
	}
	walk(root, nil, root)
}

// ScrollTo is what the method of Box does, for the boxes of the elements in at.
// It corrects those that have less in them now.
func ScrollTo(root *Box, at map[*dom.Node][2]float64) {
	if len(at) == 0 || root == nil {
		return
	}
	found := map[*dom.Node]bool{}
	var walk func(b *Box)
	walk = func(b *Box) {
		if b == nil {
			return
		}
		if to, ok := at[b.Node]; ok && !b.Anon && !found[b.Node] && b.scrollport() {
			found[b.Node] = true
			b.ScrollTo(to[0], to[1])
			at[b.Node] = b.Scrolled
		}
		for i := range b.Lines {
			for j := range b.Lines[i].Runs {
				walk(b.Lines[i].Runs[j].Box)
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
}
