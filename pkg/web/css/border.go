package css

import "strings"

// LineStyle is how a side of a border is drawn. The zero value is that of a
// style that no page made: a border it has is solid.
type LineStyle uint8

const (
	LineNone LineStyle = iota
	LineHidden
	LineSolid
	LineDashed
	LineDotted
	LineDouble
	LineGroove
	LineRidge
	LineInset
	LineOutset
)

var lineStyles = [...]string{"none", "hidden", "solid", "dashed", "dotted", "double", "groove", "ridge", "inset", "outset"}

func (s LineStyle) String() string { return lineStyles[s] }

func parseLineStyle(s string) (LineStyle, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for i, name := range lineStyles {
		if s == name {
			return LineStyle(i), true
		}
	}
	return 0, false
}

func isBorderStyle(s string) bool {
	_, ok := parseLineStyle(s)
	return ok
}

var borderStyles = [4]string{"border-top-style", "border-right-style", "border-bottom-style", "border-left-style"}

// expandBorderStyle takes apart border-style and its logical names.
func expandBorderStyle(prop, val string, imp bool, order *int, out *[]Decl) {
	switch prop {
	case "border-style":
		if sides := boxSides(val); sides != nil {
			for i, name := range borderStyles {
				emit(name, sides[i], imp, order, out)
			}
		}
		return
	case "border-block-start-style":
		prop = borderStyles[0]
	case "border-inline-end-style":
		prop = borderStyles[1]
	case "border-block-end-style":
		prop = borderStyles[2]
	case "border-inline-start-style":
		prop = borderStyles[3]
	}
	emit(prop, val, imp, order, out)
}

// computeBorders sets the styles and widths of the sides. A side without a
// style has no width, and one without a width is 3 px wide.
func (st *Style) computeBorders(has func(propID) bool, strVal func(propID) string, wins []winner) {
	for i := range st.BorderWidth {
		styleID, widthID := propBorderTopStyle+propID(i), propBorderTopWidth+propID(i)
		if !has(styleID) {
			continue
		}
		st.BorderStyles[i], _ = parseLineStyle(sideOf(styleID, strVal(styleID)))
		if st.BorderStyles[i] <= LineHidden {
			continue
		}
		if st.BorderWidth[i] = 3; st.zoomed != 0 {
			st.BorderWidth[i] = st.on.wholeWidth(3 * st.Zoomed())
		}
		if has(widthID) {
			if w := &wins[widthID]; !w.parsed.hasVar && w.parsed.numOK {
				st.BorderWidth[i] = st.on.wholeWidth(w.parsed.numVal)
			} else {
				st.BorderWidth[i] = st.on.borderWidth(sideOf(widthID, strVal(widthID)), st.FontSize)
			}
		}
	}
}

// expandBorderPair takes apart border-inline-color and the other logical names
// for two sides.
func expandBorderPair(prop, val string, imp bool, order *int, out *[]Decl) {
	vals := tokenize(val)
	if len(vals) == 0 || len(vals) > 2 {
		return
	}
	sides, of := [2]string{"border-left-", "border-right-"}, strings.TrimPrefix(prop, "border-inline-")
	if v, ok := strings.CutPrefix(prop, "border-block-"); ok {
		sides, of = [2]string{"border-top-", "border-bottom-"}, v
	}
	for i, side := range sides {
		emit(side+of, vals[i*(len(vals)-1)], imp, order, out)
	}
}
