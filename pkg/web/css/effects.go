package css

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

// Filter is one function of filter or backdrop-filter.
type Filter struct {
	Op     string    // blur, drop-shadow, brightness, contrast, grayscale, hue-rotate, invert, opacity, saturate or sepia, or url
	V      float64   // pixels for blur, degrees for hue-rotate, or how much of it
	Shadow BoxShadow // of drop-shadow
	URL    string    // of url: where its <filter> is
}

// Outline is the line around a box that takes no room.
type Outline struct {
	Width, Offset float64
	Color         color.NRGBA
	Clear         bool   // its color is said to be transparent
	Style         string // none if there is no line, empty if nothing was said about it
}

// blendModes are the values of mix-blend-mode that change something.
var blendModes = map[string]bool{
	"multiply": true, "screen": true, "overlay": true, "darken": true, "lighten": true, "color-dodge": true, "color-burn": true,
	"hard-light": true, "soft-light": true, "difference": true, "exclusion": true, "hue": true, "saturation": true, "color": true,
	"luminosity": true, "plus-lighter": true,
}

// parseFilters reads filter functions. With one that isn't known there are none.
func parseFilters(s string, st *Style) []Filter {
	var out []Filter
	for s = strings.TrimSpace(s); s != ""; s = strings.TrimSpace(s) {
		name, rest, ok := strings.Cut(s, "(")
		if !ok {
			return nil
		}
		end := matchParen(rest)
		if end < 0 {
			return nil
		}
		arg := strings.TrimSpace(rest[:end])
		s = rest[end+1:]
		f := Filter{Op: strings.ToLower(strings.TrimSpace(name)), V: 1}
		switch f.Op {
		case "blur":
			f.V = 0
			if arg != "" {
				l, ok := parseLen(arg)
				if !ok || l.Unit == UnitAuto || l.Unit == UnitPercent {
					return nil
				}
				if f.V, ok = Resolve(l, st.FontSize, 0); !ok || f.V < 0 {
					return nil
				}
			}
		case "url":
			if arg = parseBackgroundURL("url(" + arg + ")"); arg == "" {
				return nil
			}
			f.URL, f.V = arg, 0
		case "drop-shadow":
			sh := st.shadows(parseBoxShadows(arg, st.FontSize))
			if len(sh) != 1 || sh[0].Inset {
				return nil
			}
			f.Shadow = sh[0]
		case "hue-rotate":
			f.V = 0
			if arg != "" {
				if f.V, ok = filterAngle(arg); !ok {
					return nil
				}
			}
		case "brightness", "contrast", "saturate", "grayscale", "invert", "opacity", "sepia":
			if arg != "" {
				v, percent := strings.CutSuffix(arg, "%")
				n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil || n < 0 {
					return nil
				}
				if f.V = n; percent {
					f.V /= 100
				}
			}
			switch f.Op {
			case "grayscale", "invert", "opacity", "sepia":
				f.V = min(f.V, 1)
			}
		default:
			return nil
		}
		out = append(out, f)
	}
	return out
}

// matchParen is where the bracket that is open at the start of s closes.
func matchParen(s string) int {
	depth := 1
	for i := range len(s) {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

func filterAngle(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, u := range []struct {
		name string
		deg  float64
	}{{"grad", 0.9}, {"turn", 360}, {"rad", 180 / math.Pi}, {"deg", 1}} {
		if n, ok := strings.CutSuffix(s, u.name); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
			return v * u.deg, err == nil
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	return 0, err == nil && v == 0
}

// shadows gives the shadows without a color that of the text.
func (st *Style) shadows(from []BoxShadow) []BoxShadow {
	if len(from) == 0 {
		return nil
	}
	out := append([]BoxShadow(nil), from...)
	for i := range out {
		if !out[i].HasCol {
			out[i].Color, out[i].HasCol = st.Color, true
		}
	}
	return out
}

// Outlined is the outline to paint, if there is one.
func (st *Style) Outlined() (Outline, bool) {
	o := st.Outline
	if o.Style == "auto" {
		o.Width = max(o.Width, 2)
	}
	return o, o.Style != "" && o.Style != "none" && o.Width > 0 && o.Color.A > 0
}

// Stacks reports whether v, of will-change, names a property that makes a
// stacking context.
func Stacks(v string) bool {
	for _, p := range strings.Split(strings.ToLower(v), ",") {
		switch strings.TrimSpace(p) {
		case "opacity", "transform", "translate", "rotate", "scale", "filter", "backdrop-filter", "isolation",
			"mix-blend-mode", "mask", "mask-image", "clip-path", "perspective", "position", "z-index", "view-transition-name":
			return true
		}
	}
	return false
}

// lifts reports whether v, of will-change, names a property that Chromium has an element
// painted apart for.
func lifts(v string) bool {
	for _, p := range strings.Split(strings.ToLower(v), ",") {
		switch strings.TrimSpace(p) {
		case "opacity", "transform", "translate", "rotate", "scale", "filter", "backdrop-filter":
			return true
		}
	}
	return false
}

// outlineParts reads the outline shorthand, or a part of it.
func outlineParts(val string) (width, style, col string) {
	width, style, col = "medium", "none", "currentcolor"
	for _, tok := range tokenize(val) {
		switch low := strings.ToLower(tok); low {
		case "none", "hidden", "auto", "solid", "dotted", "dashed", "double", "groove", "ridge", "inset", "outset":
			style = low
		case "thin", "medium", "thick":
			width = low
		default:
			if l, ok := parseLen(tok); ok && l.Unit != UnitAuto {
				width = tok
			} else {
				col = tok
			}
		}
	}
	return width, style, col
}

func expandOutline(val string, imp bool, order *int, out *[]Decl) {
	width, style, col := val, val, val
	if !strings.Contains(val, "var(") {
		width, style, col = outlineParts(val)
	}
	emit("outline-width", width, imp, order, out)
	emit("outline-style", style, imp, order, out)
	emit("outline-color", col, imp, order, out)
}

// focusRing is the color of a ring that the browser itself chooses.
var focusRing = color.NRGBA{R: 16, G: 16, B: 16, A: 255}

// setOverflow settles the two directions: neither is left open when the other
// one scrolls or hides, except by clip.
func (st *Style) setOverflow() {
	x, y := &st.OverflowX, &st.OverflowY
	st.ScrollY = *y == "auto" || *y == "scroll" // as the page says: sideways scrolling alone keeps its height
	open := func(v string) bool { return v == "" || v == "visible" }
	if open(*x) && !open(*y) && *y != "clip" {
		*x = "auto"
	} else if open(*y) && !open(*x) && *x != "clip" {
		*y = "auto"
	}
	st.Overflow = "hidden"
	if open(*x) || open(*y) { // clip in one direction isn't done
		st.Overflow = "visible"
	}
}

// FilterText is the value of filter that says fs.
func FilterText(fs []Filter) string {
	var out []string
	for _, f := range fs {
		v := cssNumber(f.V)
		switch f.Op {
		case "blur":
			v = cssPx(f.V)
		case "hue-rotate":
			v += "deg"
		case "url":
			v = `"` + f.URL + `"`
		case "drop-shadow":
			v = shadowText([]BoxShadow{f.Shadow})
		}
		out = append(out, f.Op+"("+v+")")
	}
	return or(strings.Join(out, " "), "none")
}

func shadowText(shs []BoxShadow) string {
	var out []string
	for _, s := range shs {
		out = append(out, cssColor(s.Color)+" "+cssPx(s.OffsetX)+" "+cssPx(s.OffsetY)+" "+cssPx(s.Blur))
	}
	return or(strings.Join(out, ", "), "none")
}

// listType is the kind of marker that a list-style-type, or a list-style,
// asks for. A picture isn't shown, and what is given with it stands for it.
func listType(val string) string {
	kind, none := "", false
	for val = strings.TrimSpace(val); val != ""; val = strings.TrimSpace(val) {
		if q := val[0]; q == '"' || q == '\'' {
			end := strings.IndexByte(val[1:], q)
			if end < 0 {
				break
			}
			kind, val = val[:end+2], val[end+2:]
			continue
		}
		end, depth := 0, 0
		for ; end < len(val) && (depth > 0 || !isSpace(val[end])); end++ {
			switch val[end] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		word := numeralName(val[:end])
		val = val[end:]
		switch {
		case word == "none":
			none = true
		case strings.EqualFold(word, "inside") || strings.EqualFold(word, "outside") || strings.Contains(word, "("):
		default:
			kind = word
		}
	}
	if kind == "" && none {
		return "none"
	}
	if kind == "disc" {
		return ""
	}
	return kind
}

// ParseFilters is the value of filter of an element whose text is 16px high.
func ParseFilters(s string) []Filter { return parseFilters(s, &Style{FontSize: 16}) }

// Reach is how far the filter carries paint, but for an url.
func (f Filter) Reach() float64 {
	switch f.Op {
	case "blur":
		return 3 * f.V
	case "drop-shadow":
		return 3*f.Shadow.Blur + max(math.Abs(f.Shadow.OffsetX), math.Abs(f.Shadow.OffsetY))
	}
	return 0
}
