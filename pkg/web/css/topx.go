package css

import "strings"

// ToPx is the length or calculation v in pixels as it counts for an element
// with the style st, in room for what is of a container's size. percentBase is
// what percentages are of. ok is false if v is no length.
func (s *Styler) ToPx(v string, st *Style, percentBase float64) (px float64, ok bool) {
	if st == nil {
		st = &Style{FontSize: RootFontSize}
	}
	v = resolveVars(strings.ToLower(strings.TrimSpace(v)), st.Vars, 0)
	if hasFontUnit(v) {
		v = s.units.toPx(v, st, st, false)
	}
	v = s.on.toPx(remToPx(v, s.rootFont))
	l, ok := parseLen(v)
	if !ok {
		return 0, false
	}
	if l.Unit == UnitNumber {
		return l.Value, true
	}
	return Resolve(l, st.FontSize, percentBase)
}
