package css

import (
	"image/color"
	"strings"
)

// TextStroke is the line around the letters of a text (-webkit-text-stroke).
type TextStroke struct {
	Width    float64 // 0 if there is none
	Color    color.NRGBA
	HasColor bool // else it has that of the text
}

func (st *Style) computeTextStroke(has func(propID) bool, strVal func(propID) string) {
	if has(propTextStrokeWidth) {
		for _, w := range tokenize(strVal(propTextStrokeWidth)) {
			if w == "thin" || w == "medium" || w == "thick" {
				st.TextStroke.Width = st.on.borderWidth(w, 0) * st.FontSize / 48
			} else if l, ok := parseLen(w); ok {
				st.TextStroke.Width, _ = Resolve(l, st.FontSize, 0)
			}
		}
	}
	if has(propTextStrokeColor) {
		st.TextStroke.Color, st.TextStroke.HasColor = color.NRGBA{}, false
		for _, w := range tokenize(strVal(propTextStrokeColor)) {
			if c, current, ok := parsePlainColor(w, st.UsedDarkScheme, st.Color); ok && !current {
				st.TextStroke.Color, st.TextStroke.HasColor = c, true
			}
		}
	}
}

func expandTextStroke(val string, imp bool, order *int, out *[]Decl) {
	width, ink := "0px", "currentcolor"
	if strings.Contains(val, "var(") || parseWide(val) != notWide {
		width, ink = val, val // each takes its own from it
	} else {
		for _, w := range tokenize(val) {
			if _, _, ok := ParseColor(w); ok {
				ink = w
			} else {
				width = w
			}
		}
	}
	emit("-webkit-text-stroke-width", width, imp, order, out)
	emit("-webkit-text-stroke-color", ink, imp, order, out)
}
