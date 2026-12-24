package css

import (
	"image/color"
	"strings"
)

// Emphasis are the marks at each letter of a text (text-emphasis).
type Emphasis struct {
	Mark     string // "" if there are none
	Color    color.NRGBA
	HasColor bool // else they have that of the text
	Under    bool // the text, not over it
}

// emphasisShapes are the marks by name: filled, and open.
var emphasisShapes = map[string][2]string{
	"dot": {"•", "◦"}, "circle": {"●", "○"}, "double-circle": {"◉", "◎"}, "triangle": {"▲", "△"}, "sesame": {"﹅", "﹆"},
}

// emphasisMark reads text-emphasis-style. It passes over words that aren't of
// it, which are the color of text-emphasis with a variable.
func emphasisMark(val string) string {
	shape, open, any := "dot", 0, false
	for _, w := range tokenize(val) {
		if q := w[0]; len(w) >= 2 && (q == '"' || q == '\'') && w[len(w)-1] == q {
			for _, r := range unescape(w[1 : len(w)-1]) {
				return string(r)
			}
			return ""
		}
		switch w = strings.ToLower(w); w {
		case "filled":
			any = true
		case "open":
			open, any = 1, true
		default:
			if _, ok := emphasisShapes[w]; ok {
				shape, any = w, true
			}
		}
	}
	if !any {
		return ""
	}
	return emphasisShapes[shape][open]
}

// expandEmphasis takes apart text-emphasis.
func expandEmphasis(val string, imp bool, order *int, out *[]Decl) {
	style, ink := val, val // each takes its own from it
	if !strings.Contains(val, "var(") {
		var words []string
		ink = "currentcolor"
		for _, w := range tokenize(val) {
			if _, _, ok := ParseColor(w); ok {
				ink = w
			} else {
				words = append(words, w)
			}
		}
		if style = strings.Join(words, " "); style == "" {
			style = "none"
		}
	}
	emit("text-emphasis-style", style, imp, order, out)
	emit("text-emphasis-color", ink, imp, order, out)
}

func (st *Style) computeEmphasis(has func(propID) bool, strVal func(propID) string) {
	if has(propTextEmphasisStyle) {
		st.Emphasis.Mark = emphasisMark(strVal(propTextEmphasisStyle))
	}
	if has(propTextEmphasisColor) {
		st.Emphasis.Color, st.Emphasis.HasColor = color.NRGBA{}, false
		for _, w := range tokenize(strVal(propTextEmphasisColor)) {
			if c, current, ok := parsePlainColor(w, st.UsedDarkScheme, st.Color); ok && !current {
				st.Emphasis.Color, st.Emphasis.HasColor = c, true
			}
		}
	}
	if has(propTextEmphasisPosition) {
		st.Emphasis.Under = strings.Contains(strings.ToLower(strVal(propTextEmphasisPosition)), "under")
	}
}
