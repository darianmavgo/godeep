package css

import "strings"

// monoSize is how large the browser's own monospace text is, of its other
// text: 13 px and 16.
const monoSize = 13.0 / 16

// genericSize makes text smaller that becomes monospace, and larger where it
// ends to be, if no style sheet has said a size of its own. It is so for
// "monospace" alone and not for a list of fonts.
func (st *Style) genericSize(hasFamily, hasSize bool, values func() (family, size string), parent *Style) {
	family, size := values()
	if hasFamily {
		st.mono = strings.EqualFold(strings.TrimSpace(family), "monospace")
	}
	was := parent.mono
	if hasSize {
		switch size = strings.ToLower(strings.TrimSpace(size)); size {
		case "xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large":
			st.fixedSize, was = false, false
		case "smaller", "larger", "inherit":
		default:
			if !strings.Contains(size, "%") && (!strings.Contains(size, "em") || strings.Contains(size, "rem")) {
				st.fixedSize = true
			}
		}
	}
	switch {
	case st.fixedSize || st.mono == was:
	case st.mono:
		st.FontSize *= monoSize
	default:
		st.FontSize /= monoSize
	}
}
