package css

import (
	"strconv"
	"strings"
)

// FontMetrics is what the lengths that depend on a font are counted in, in
// pixels.
type FontMetrics struct {
	Zero float64 // how wide a 0 is, for ch
	X    float64 // the height of an x, for ex
	Cap  float64 // the height of a capital, for cap
	Line float64 // a line that is as high as the font says, for lh
}

// fontAsk is a font whose metrics a style depends on.
type fontAsk struct {
	family string
	size   float64
	weight int
	italic bool
}

// fontUnits knows the metrics of fonts. The stylers of a page share it.
type fontUnits struct {
	measure func(family string, size float64, weight int, italic bool) FontMetrics
	asked   map[fontAsk]FontMetrics
	root    *Style // of the root element, for rlh
	byRoot  bool   // something asked for that
	gen     uint64 // counts the changes of any of these
}

func (u *fontUnits) of(st *Style) FontMetrics {
	k := fontAsk{st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic"}
	if u != nil {
		if m, ok := u.asked[k]; ok {
			return m
		}
	}
	m := u.ask(k)
	if u != nil {
		if u.asked == nil {
			u.asked = map[fontAsk]FontMetrics{}
		}
		u.asked[k] = m
	}
	return m
}

func (u *fontUnits) ask(k fontAsk) FontMetrics {
	var m FontMetrics
	if u != nil && u.measure != nil && k.size > 0 {
		m = u.measure(k.family, k.size, k.weight, k.italic)
	}
	// What CSS Values 6.1.1 says to assume of a font that doesn't tell.
	if m.Zero <= 0 {
		m.Zero = k.size / 2
	}
	if m.X <= 0 {
		m.X = k.size / 2
	}
	if m.Cap <= 0 {
		m.Cap = k.size * 0.7
	}
	if m.Line <= 0 {
		m.Line = k.size * 1.2
	}
	return m
}

// line is how high the lines of st are.
func (u *fontUnits) line(st *Style) float64 {
	switch st.LineHeight.Unit {
	case UnitNumber, UnitEm:
		return st.LineHeight.Value * st.FontSize
	case UnitAuto:
		return u.of(st).Line
	}
	if px, ok := Resolve(st.LineHeight, st.FontSize, st.FontSize); ok {
		return px
	}
	return u.of(st).Line
}

// fontUnit is the unit at the start of s that depends on a font, or "".
func fontUnit(s string) string {
	if s == "" {
		return ""
	}
	switch s[0] | 0x20 {
	case 'c', 'e', 'i', 'l', 'r':
	default:
		return ""
	}
	n := 0
	for n < len(s) && isIdent(s[n]) {
		if n++; n > 4 {
			return ""
		}
	}
	switch u := strings.ToLower(s[:n]); u {
	case "ch", "ex", "cap", "ic", "lh", "rlh", "rch", "rex", "rcap", "ric":
		return u
	}
	return ""
}

// nextFontUnit finds the next number with such a unit at or after i:
// v[start:end] is the number, and the unit follows it. What is in quotes or in
// url() isn't looked at.
func nextFontUnit(v string, i int) (start, end int, unit string) {
	for i < len(v) {
		c := v[i]
		switch {
		case c == '"' || c == '\'':
			for i++; i < len(v) && v[i] != c; i++ {
				if v[i] == '\\' {
					i++
				}
			}
			i++
		case c == '(' && i >= 3 && strings.EqualFold(v[i-3:i], "url"):
			j := strings.IndexByte(v[i:], ')')
			if j < 0 {
				return 0, 0, ""
			}
			i += j
		case c >= '0' && c <= '9' || c == '.':
			j := i
			for j < len(v) && (v[j] >= '0' && v[j] <= '9' || v[j] == '.') {
				j++
			}
			name := i > 0 && (isIdent(v[i-1]) || v[i-1] == '#') && !(v[i-1] == '-' && (i == 1 || !isIdent(v[i-2])))
			if u := fontUnit(v[j:]); u != "" && !name {
				return i, j, u
			}
			i = j
		default:
			i++
		}
	}
	return 0, 0, ""
}

func hasFontUnit(v string) bool {
	_, _, u := nextFontUnit(v, 0)
	return u != ""
}

// toPx puts pixels in place of the lengths in v that depend on a font: on that
// of font, and on the line height of line. root is whether it is a value for
// the root element.
func (u *fontUnits) toPx(v string, font, line *Style, root bool) string {
	start, end, unit := nextFontUnit(v, 0)
	if unit == "" {
		return v
	}
	var b strings.Builder
	at := 0
	for unit != "" {
		of := 0.0
		switch unit {
		case "ch":
			of = u.of(font).Zero
		case "ex":
			of = u.of(font).X
		case "cap":
			of = u.of(font).Cap
		case "ic":
			of = font.FontSize
		case "lh":
			of = u.line(line)
		case "rlh", "rch", "rex", "rcap", "ric": // zoomText has made the number larger already
			font, line := font, line
			if u != nil && u.root != nil && !root {
				font, line, u.byRoot = u.root, u.root, true
			}
			switch unit {
			case "rlh":
				of = u.line(line) / line.Zoomed()
			case "rch":
				of = u.of(font).Zero / font.Zoomed()
			case "rex":
				of = u.of(font).X / font.Zoomed()
			case "rcap":
				of = u.of(font).Cap / font.Zoomed()
			case "ric":
				of = font.FontSize / font.Zoomed()
			}
		}
		b.WriteString(v[at:start])
		if f, err := strconv.ParseFloat(v[start:end], 64); err == nil {
			b.WriteString(strconv.FormatFloat(f*of, 'f', -1, 64))
			b.WriteString("px")
		} else {
			b.WriteString(v[start : end+len(unit)])
		}
		at = end + len(unit)
		start, end, unit = nextFontUnit(v, at)
	}
	b.WriteString(v[at:])
	return b.String()
}

// Measure sets where the metrics of fonts come from. Without it, they are
// guessed from the font size.
func (s *Styler) Measure(f func(family string, size float64, weight int, italic bool) FontMetrics) {
	s.units.measure = f
}

// FontsChanged looks at the fonts again that styles depend on. It reports
// whether some have other metrics now: then Update has something to do.
func (s *Styler) FontsChanged() bool {
	changed := false
	for k, old := range s.units.asked {
		if m := s.units.ask(k); m != old {
			s.units.asked[k] = m
			changed = true
		}
	}
	if !changed {
		return false
	}
	s.units.gen++
	for n, st := range s.Styles {
		if rec, _ := n.StyleRec.(*record); rec != nil && st.ByFont {
			rec.need = max(rec.need, restyleSelf)
			n.MarkStyle(0)
		}
	}
	return true
}

// rooted takes the style of the root element. It reports whether rlh means
// something else to the elements in it now.
func (u *fontUnits) rooted(st *Style) bool {
	old := u.root
	u.root = st
	if !u.byRoot || old == nil || u.line(old) == u.line(st) && u.of(old) == u.of(st) && old.zoomed == st.zoomed {
		return false
	}
	u.gen++
	return true
}
