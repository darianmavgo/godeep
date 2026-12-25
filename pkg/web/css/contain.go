package css

import "strings"

// Containment is what an element keeps to itself (CSS Containment 2).
type Containment uint8

const (
	ContainSize   Containment = 1 << iota // it is as big as if it were empty
	ContainInline                         // as wide as if it were empty
	ContainLayout                         // it holds all that is placed in it
	ContainStyle
	ContainPaint // and nothing sticks out of it
	SeenAuto     // content-visibility: auto
	SeenNever    // content-visibility: hidden

	containStrict  = ContainSize | ContainLayout | ContainStyle | ContainPaint
	containContent = ContainLayout | ContainStyle | ContainPaint
	containSeen    = SeenAuto | SeenNever
)

var containWords = [...]string{"size", "inline-size", "layout", "style", "paint"}

func parseContain(val string) (c Containment, ok bool) {
	f := strings.Fields(strings.ToLower(val))
	if len(f) == 1 {
		switch f[0] {
		case "none":
			return 0, true
		case "strict":
			return containStrict, true
		case "content":
			return containContent, true
		}
	}
next:
	for _, w := range f {
		for i, name := range containWords {
			if bit := Containment(1) << i; w == name && c&bit == 0 {
				c |= bit
				continue next
			}
		}
		return 0, false
	}
	return c, len(f) > 0 && c&(ContainSize|ContainInline) != ContainSize|ContainInline
}

func (c Containment) String() string {
	switch c &^= containSeen; c {
	case 0:
		return "none"
	case containStrict:
		return "strict"
	case containContent:
		return "content"
	}
	return c.list()
}

func (c Containment) list() string {
	if c == 0 {
		return "none"
	}
	var out []string
	for i, name := range containWords {
		if c&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return strings.Join(out, " ")
}

// parseIntrinsic reads contain-intrinsic-width and -height: none or a length,
// maybe after auto. What auto means, the size it last had, is not kept.
func parseIntrinsic(val string) (l Length, auto, ok bool) {
	f := strings.Fields(strings.ToLower(val))
	if len(f) == 2 && f[0] == "auto" {
		auto, f = true, f[1:]
	}
	if len(f) != 1 {
		return l, false, false
	}
	if f[0] == "none" {
		return Length{}, auto, true
	}
	l, ok = parseLen(f[0])
	return l, auto, ok && l.Unit != UnitAuto && l.Unit != UnitPercent && l.Value >= 0
}

// Contains reports whether the element has one of the kinds of containment
// here, which parts of a line of text can't have.
func (st *Style) Contains(c Containment) bool {
	have := st.Contain
	apart := st.Float == "left" || st.Float == "right" || st.Position == "absolute" || st.Position == "fixed" // a block, whatever display says
	if have == 0 || st.Display == "inline" && !apart || st.Display == "contents" || strings.HasPrefix(st.Display, "table-") && st.Display != "table-cell" && st.Display != "table-caption" {
		return false
	}
	if have&containSeen != 0 {
		have |= containContent
	}
	if have&SeenNever != 0 {
		have |= ContainSize
	}
	return have&c != 0
}

func (st *Style) computeContain(has func(propID) bool, strVal func(propID) string) {
	if has(propContain) {
		if c, ok := parseContain(strVal(propContain)); ok {
			st.Contain = c
		}
	}
	if has(propContentVisibility) {
		switch strings.ToLower(strings.TrimSpace(strVal(propContentVisibility))) {
		case "auto":
			st.Contain |= SeenAuto
		case "hidden":
			st.Contain |= SeenNever
		}
	}
	for i, id := range [2]propID{propContainWidth, propContainHeight} {
		if has(id) {
			if l, auto, ok := parseIntrinsic(strVal(id)); ok {
				st.ContainSize[i], st.ContainAuto[i] = l, auto
			}
		}
	}
}

func (st *Style) intrinsicText(i int) string {
	v := "none"
	if l := st.ContainSize[i]; l != (Length{}) {
		px, _ := Resolve(l, st.FontSize, 0)
		v = cssPx(px)
	}
	if st.ContainAuto[i] || st.Contain&SeenAuto != 0 {
		v = "auto " + v
	}
	return v
}

// Empty is how wide (0) or high (1) what is in a contained element counts as.
func (st *Style) Empty(i int) float64 {
	if st.ContainSize[i] == (Length{}) {
		return 0
	}
	px, _ := Resolve(st.ContainSize[i], st.FontSize, 0)
	return px
}

// ContainText is a value of contain as CSSOM writes it.
func ContainText(val string) (string, bool) {
	c, ok := parseContain(val)
	if low := strings.ToLower(strings.TrimSpace(val)); low == "strict" || low == "content" {
		return low, true
	}
	return c.list(), ok
}
