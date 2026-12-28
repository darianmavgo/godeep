package css

import (
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Screen is what a page is shown on: its styles and its media queries go by it.
// Each page has its own, so that pages can be styled beside each other. A W, H or
// Ratio of 0 is not known.
type Screen struct {
	W, H float64 // of the window, in CSS pixels
	// WholeW and WholeH are the size of the whole screen; 0: the window's.
	WholeW, WholeH float64
	Ratio          float64 // pixels of the screen for a CSS pixel
	Dark           bool
	ForceDark      bool    // automatic dark mode: what has no dark colors of its own gets some
	Within         bool    // it is what is inside a container, not a screen
	roomless       bool    // it has no size
	within         *styled // that container, for style()
	// Text, Fixed and MinText are how large text is that no style sheet gives a
	// size, such monospace text, and the least non-zero size, in px: Chromium's
	// default_font_size, default_fixed_font_size and minimum_font_size. 0: 16, 13, none.
	Text, Fixed, MinText int
	// Inline says what the attributes style of a page are worth, whose policy may be
	// against them. nil: what they say.
	Inline Inliner
	// As is an emulated device; nil: none.
	As *Device
}

// Device is what a device says to media queries that is another one than this.
type Device struct {
	Type    string            // the media type instead of screen
	Is      map[string]string // the values of features, by their names
	Overlay bool              // scroll bars lie over the content whatever the page wants
}

// Inliner knows the declarations that an element has itself.
type Inliner interface {
	InlineStyle(n *dom.Node) string
}

func (s *Screen) inline(n *dom.Node) string {
	if s == nil || s.Inline == nil {
		return n.Get("style")
	}
	return s.Inline.InlineStyle(n)
}

// Size is the window's, or a usual one if that is not known.
func (s *Screen) Size() (w, h float64) {
	w, h = DefaultViewportW, DefaultViewportH
	if s != nil && s.W > 0 {
		w = s.W
	}
	if s != nil && s.H > 0 {
		h = s.H
	}
	return w, h
}

// whole is the size of the whole screen.
func (s *Screen) whole() (w, h float64) {
	if s.WholeW > 0 && s.WholeH > 0 {
		return s.WholeW, s.WholeH
	}
	return s.Size()
}

// NoRoom is the size of a window without any, such as that of an iframe with width:0;
// 0 is one that isn't known.
const NoRoom = 1e-9

func (s *Screen) ratio() float64 {
	if s == nil || s.Ratio <= 0 {
		return 1
	}
	return s.Ratio
}

// Px is l in pixels on this screen, in text of the browser's own size.
func (s *Screen) Px(l Length, percentBase float64) (float64, bool) {
	w, h := s.Size()
	return ResolveViewport(l, s.medium(), percentBase, w, h)
}

// Window is the size of the window that the style was computed for.
func (st *Style) Window() (w, h float64) {
	if st == nil {
		return (*Screen)(nil).Size()
	}
	return st.on.Size()
}

// viewUnits are the units that are a hundredth of the window. The longer ones come
// first.
var viewUnits = [...]string{"dvmin", "svmin", "lvmin", "dvmax", "svmax", "lvmax", "dvi", "svi", "lvi", "dvb", "svb", "lvb", "vi", "vb", "dvw", "svw", "lvw", "dvh", "svh", "lvh", "vmin", "vmax", "vw", "vh"}

// nextViewUnit finds the next number with such a unit in v from from on: it is
// v[start:end], and the unit follows it.
func nextViewUnit(v string, from int) (start, end int, unit string) {
	for i := from; i < len(v); {
		c := v[i]
		switch {
		case c == '"' || c == '\'':
			i = max(i+1, skipString(v, i))
			continue
		case len(v)-i > 4 && strings.EqualFold(v[i:i+4], "url("):
			n := strings.IndexByte(v[i:], ')')
			if n < 0 {
				return 0, 0, ""
			}
			i += n
			continue
		case c == '#' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80 ||
			c == '-' && i+1 < len(v) && !(v[i+1] >= '0' && v[i+1] <= '9' || v[i+1] == '.'): // a name
			for i++; i < len(v) && isNameByte(v[i]); i++ {
			}
			continue
		}
		n := numberLen(v[i:])
		if n == 0 {
			i++
			continue
		}
		end = i + n
		for _, u := range viewUnits {
			if len(v)-end >= len(u) && strings.EqualFold(v[end:end+len(u)], u) && (end+len(u) == len(v) || !isNameByte(v[end+len(u)])) {
				return i, end, u
			}
		}
		for i = end; i < len(v) && isNameByte(v[i]); i++ { // another unit
		}
	}
	return 0, 0, ""
}

// hasViewUnit reports whether v has a length that depends on the window.
func hasViewUnit(v string) bool {
	if !strings.ContainsAny(v, "vV") {
		return false
	}
	_, _, unit := nextViewUnit(v, 0)
	return unit != ""
}

// toPx puts pixels in place of the lengths in v that are parts of the window.
func (s *Screen) toPx(v string) string {
	if !hasViewUnit(v) {
		return v
	}
	w, h := s.Size()
	var b strings.Builder
	at := 0
	for {
		start, end, unit := nextViewUnit(v, at)
		if unit == "" {
			break
		}
		of := h
		switch {
		case strings.HasSuffix(unit, "vmin"):
			of = min(w, h)
		case strings.HasSuffix(unit, "vmax"):
			of = max(w, h)
		case strings.HasSuffix(unit, "vw") || strings.HasSuffix(unit, "vi"): // of lines that run across
			of = w
		}
		b.WriteString(v[at:start])
		f, _ := strconv.ParseFloat(v[start:end], 64)
		b.WriteString(strconv.FormatFloat(f*of/100, 'f', -1, 64))
		b.WriteString("px")
		at = end + len(unit)
	}
	b.WriteString(v[at:])
	return b.String()
}

// resolution reads a number of pixels in a CSS pixel, such as 2x or 192dpi.
func resolution(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, u := range []struct {
		name string
		of   float64
	}{{"dppx", 1}, {"dpcm", 96 / 2.54}, {"dpi", 96}, {"x", 1}} {
		if num, ok := strings.CutSuffix(s, u.name); ok {
			v, err := strconv.ParseFloat(num, 64)
			return v / u.of, err == nil && v >= 0
		}
	}
	return 0, false
}

// pictureTypes are the types that an image-set can offer.
var pictureTypes = map[string]bool{
	"image/png": true, "image/apng": true, "image/jpeg": true, "image/jpg": true, "image/gif": true, "image/webp": true,
	"image/avif": true, "image/jxl": true, "image/svg+xml": true, "image/bmp": true, "image/x-icon": true, "image/vnd.microsoft.icon": true,
}

// imageSet is the picture that v, an image-set(), has for a screen with ratio
// pixels in a CSS pixel, and how many of its own make one: the least that is
// enough, else the most there is. ok is false if v is something else.
func imageSet(v string, ratio float64) (picture string, density float64, ok bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	rest, found := strings.CutPrefix(low, "-webkit-image-set(")
	if !found {
		rest, found = strings.CutPrefix(low, "image-set(")
	}
	if !found || !strings.HasSuffix(v, ")") {
		return "", 0, false
	}
	for _, part := range splitTopCommas(v[len(v)-len(rest) : len(v)-1]) {
		words := tokenize(part)
		if len(words) == 0 {
			continue
		}
		d, shown := 1.0, true
		for _, w := range words[1:] {
			if r, ok := resolution(w); ok {
				d = r
			} else if t, ok := strings.CutPrefix(strings.ToLower(w), "type("); ok {
				shown = pictureTypes[strings.Trim(t, `"') `)]
			}
		}
		if !shown || d <= 0 {
			continue
		}
		if density == 0 || density < ratio && d > density || d >= ratio && d < density {
			picture, density = words[0], d
		}
	}
	if q := picture; q != "" && (q[0] == '"' || q[0] == '\'') {
		picture = "url(" + q + ")"
	}
	return picture, density, true
}
