package layout

// PinAcross puts the boxes that are fixed to the window where they are in the page while
// that is scrolled x to the right, and reports whether that moved any. Up and down they
// go with View.Top.
func PinAcross(b *Box, x float64) (moved bool) {
	if b == nil {
		return false
	}
	if b.Pinned {
		if by := x - b.across; by != 0 {
			shiftBox(b, by, 0)
			b.across = x
			return true
		}
		return false
	}
	for _, c := range b.Children {
		moved = PinAcross(c, x) || moved
	}
	for _, l := range b.Lines {
		for i := range l.Runs {
			moved = PinAcross(l.Runs[i].Box, x) || moved
		}
	}
	return moved
}
