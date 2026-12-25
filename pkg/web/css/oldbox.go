package css

import "strings"

func isOldWord(v, word string) bool { return strings.EqualFold(strings.TrimSpace(v), word) }

// oldBox makes a flex box of display: -webkit-box, whose properties are of the
// first draft of them. Chromium lays both out with the same code.
func (st *Style) oldBox(val func(propID) string) {
	st.FlexDirection, st.FlexWrap = "row", "nowrap"
	if v := val(propOldOrient); isOldWord(v, "vertical") || isOldWord(v, "block-axis") {
		st.FlexDirection = "column"
	}
	if isOldWord(val(propOldDirection), "reverse") {
		st.FlexDirection += "-reverse"
	}
	st.JustifyContent, st.AlignItems = "flex-start", "stretch"
	switch strings.ToLower(strings.TrimSpace(val(propOldPack))) {
	case "end":
		st.JustifyContent = "flex-end"
	case "center":
		st.JustifyContent = "center"
	case "justify":
		st.JustifyContent = "space-between"
	}
	switch strings.ToLower(strings.TrimSpace(val(propOldAlign))) {
	case "start":
		st.AlignItems = "flex-start"
	case "end":
		st.AlignItems = "flex-end"
	case "center":
		st.AlignItems = "center"
	case "baseline":
		st.AlignItems = "baseline"
	}
}
