package layout

import "godeep/pkg/web/css"

// What the layers of the developer tools ask of a box (paint.Layers).

// Shove is how much of where b is comes from its transform.
func (b *Box) Shove() (dx, dy float64) {
	if b.Style == nil || b.Anon {
		return 0, 0
	}
	cp := Box{X: b.X, Y: b.Y, W: b.W, H: b.H}
	return cp.turn(b.Style)
}

// HoldsAbsolute and HoldsFixed report whether absolute and fixed boxes below b are placed in it.
func (b *Box) HoldsAbsolute() bool { return b.Style != nil && !b.Anon && holdsAbsolute(b.Style) }
func (b *Box) HoldsFixed() bool    { return b.Style != nil && !b.Anon && holdsFixed(b.Style) }

// Sticks reports whether b is a sticky box, and stuck how far it is from its place if a box
// that scrolls holds it. In the layout one that the window holds is at its place.
func (b *Box) Sticks() (stuck [2]float64, inBox, ok bool) {
	if b.held {
		return b.stuck, true, true
	}
	return b.stuck, false, b.sticks()
}

// ScrollExtent is how large what b scrolls is.
func (b *Box) ScrollExtent() (w, h float64) {
	x, y := b.ScrollRange()
	return b.W - b.BorderW[1] - b.BorderW[3] + x, b.H - b.BorderW[0] - b.BorderW[2] + y
}

// Stacks reports whether b holds the layers in it.
func (b *Box) Stacks() bool {
	_, holds, _ := b.stacking(false)
	return holds
}

// Contained reports whether b clips and moves by itself: contain: paint.
func (b *Box) Contained() bool {
	return b.Style != nil && !b.Anon && b.Style.Contains(css.ContainPaint)
}
