package css

import "strings"

// Corners are how far the round corners of a w by h box of the style go along
// its sides: first across, then down, from the top left on.
func (st *Style) Corners(w, h float64) (r [8]float64) {
	corners, tall := st.CornerRadius, st.CornerTall
	if !st.CornersDiffer {
		if st.BorderRadius.Unit != UnitCalc && st.BorderRadius.Value <= 0 {
			return r
		}
		corners = [4]Length{st.BorderRadius, st.BorderRadius, st.BorderRadius, st.BorderRadius}
	}
	if !st.HasCornerTall {
		tall = corners
	}
	size := func(l Length, side float64) float64 {
		if l.Unit == UnitAuto || l.Unit != UnitCalc && l.Value <= 0 {
			return 0
		}
		v, _ := Resolve(l, st.FontSize, side)
		return v
	}
	for i := range corners {
		r[i], r[i+4] = size(corners[i], w), size(tall[i], h)
	}
	return r
}

// FloatShape reads shape-outside: the box of a float it goes by, and the shape
// in that, nil for the box itself with its round corners. It isn't ok if the
// float has none, or one that is the shape of a picture.
func (st *Style) FloatShape() (box string, shape *ClipShape, ok bool) {
	if st.ShapeOutside == "" {
		return "", nil, false
	}
	box = "margin-box"
	for _, w := range tokenize(st.ShapeOutside) {
		switch low := strings.ToLower(w); low {
		case "margin-box", "border-box", "padding-box", "content-box":
			box, ok = low, true
		default:
			if shape = parseClipPath(w); shape == nil || shape.Ref != "" || shape.Path != "" {
				return "", nil, false
			}
			ok = true
		}
	}
	return box, shape, ok
}

// Oval reports whether c is a circle or an ellipse.
func (c *ClipShape) Oval() bool { return c.kind == "circle" || c.kind == "ellipse" }
