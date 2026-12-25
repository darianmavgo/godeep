package css

// Gap is the room between the rows or the columns of a box: pixels, and a part
// of the size of the box.
type Gap struct{ Px, Part float64 }

// In is the gap in a box of that size, less than 0 if it isn't known yet.
func (g Gap) In(size float64) float64 { return max(0, g.Px+g.Part*max(0, size)) }

func (g Gap) text() string {
	return lengthSum{px: g.Px, percent: g.Part * 100, percents: g.Part != 0}.text()
}

func (st *Style) parseGap(s string) (g Gap, ok bool) {
	l, ok := parseLen(s)
	if !ok || !l.sized() {
		return g, false
	}
	none, ok := Resolve(l, st.FontSize, 0)
	all, ok2 := Resolve(l, st.FontSize, 100)
	if !ok || !ok2 || l.Unit != UnitCalc && none < 0 {
		return g, false
	}
	if g = (Gap{none, (all - none) / 100}); g.Part == 0 {
		g.Px = max(0, none)
	}
	return g, true
}
