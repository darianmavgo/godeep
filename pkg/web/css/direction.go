package css

import (
	"strings"
	"unicode"

	"godeep/pkg/web/dom"
)

// dirOf is the direction that the dir attribute of n says, "" if none. A bdi
// without one goes by its text, as dir=auto does.
func dirOf(n *dom.Node) string {
	dir := strings.ToLower(strings.TrimSpace(n.Get("dir")))
	switch {
	case dir == "ltr" || dir == "rtl":
		return dir
	case dir != "auto" && n.Tag != "bdi":
		return ""
	}
	text := ""
	if n.Tag == "input" || n.Tag == "textarea" {
		text = n.Get("value")
	}
	if text == "" {
		text = n.TextContent()
	}
	for _, r := range text {
		if unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko) {
			return "rtl"
		}
		if unicode.IsLetter(r) {
			break
		}
	}
	return "ltr"
}

// turnSides gives what was declared for the start and the end of a line the
// sides that these are where text runs to the left. They were parsed as if it
// ran to the right.
func turnSides(wins *[propCount]winner, mask *[3]uint64, l, r propID) {
	has := func(id propID) bool { return mask[id>>6]&(1<<(id&63)) != 0 }
	set := func(id propID, w winner, ok bool) {
		wins[id] = w
		if mask[id>>6] &^= 1 << (id & 63); ok {
			mask[id>>6] |= 1 << (id & 63)
		}
	}
	a, b, hasA, hasB := wins[l], wins[r], has(l), has(r)
	inA, inB := hasA && a.parsed.inline, hasB && b.parsed.inline
	switch {
	case inA && inB:
		set(l, b, true)
		set(r, a, true)
	case inA:
		if set(l, winner{}, false); !hasB || b.beatenBy(a.key, a.order) {
			set(r, a, true)
		}
	case inB:
		if set(r, winner{}, false); !hasA || a.beatenBy(b.key, b.order) {
			set(l, b, true)
		}
	}
}
