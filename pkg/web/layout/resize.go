package layout

import "godeep/pkg/web/css"

// ResizeWays is how a box of the style can be resized by its corner.
func ResizeWays(st *css.Style) (across, down bool) {
	if st == nil {
		return false, false
	}
	switch st.Resize {
	case "both", "auto":
		return true, true
	case "horizontal", "inline":
		return true, false
	case "vertical", "block":
		return false, true
	}
	return false, false
}

// Resizable reports whether a box of the style has a corner to resize it by.
// One that lets its content out has none.
func Resizable(st *css.Style) bool {
	across, down := ResizeWays(st)
	return (across || down) && st.Overflow != "visible" && st.Display != "inline"
}
