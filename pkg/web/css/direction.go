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
	if n.Tag == "textarea" {
		text = n.AreaText()
	} else if n.Tag == "input" {
		text = n.Get("value")
	}
	if text == "" && n.Tag != "textarea" {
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

// isolation is the unicode-bidi of n, which has a dir attribute.
func isolation(n *dom.Node) string {
	if n.NS != "" || !strings.EqualFold(strings.TrimSpace(n.Get("dir")), "auto") {
		return "isolate"
	}
	switch n.Tag {
	case "input":
		switch strings.ToLower(n.Get("type")) {
		case "search", "tel", "url", "email":
			return "plaintext"
		}
	}
	return "isolate"
}

// DirectionOf is the direction of n by the dir attribute of it or of what it is
// in, which is what :dir() asks about.
func DirectionOf(n *dom.Node) string {
	for ; n != nil; n = n.Up() {
		if n.Type == dom.TypeElement {
			if dir := dirOf(n); dir != "" {
				return dir
			}
		}
	}
	return "ltr"
}

// inLanguage reports whether what is written in n is in one of langs: en is
// also en-GB.
func inLanguage(n *dom.Node, langs []string) bool {
	for ; n != nil; n = n.Up() {
		if n.Type != dom.TypeElement || !n.HasAttr("lang") {
			continue
		}
		have := strings.ToLower(n.Get("lang"))
		for _, l := range langs {
			if l = strings.TrimPrefix(l, "*-"); have != "" && (l == "*" || have == l || strings.HasPrefix(have, l+"-")) {
				return true
			}
		}
		return false
	}
	return false
}

// otherSides are the best declarations for a side by its place, where one for
// the start or the end of a line has won, and the other way around: which side
// those are is only known when the direction is.
type otherSides []struct {
	id propID
	w  winner
}

// put keeps w for id. If it lost to what has won, it has to be better than the
// one that is kept.
func (o *otherSides) put(id propID, w winner, lost bool) {
	for i := range *o {
		if at := &(*o)[i]; at.id == id {
			if !lost || at.w.beatenBy(w.key, w.near, w.order) {
				at.w = w
			}
			return
		}
	}
	*o = append(*o, struct {
		id propID
		w  winner
	}{id, w})
}

// turn gives what was declared for the start and the end of a line the sides
// that these are where text runs to the left. They were parsed as if it ran to
// the right.
func (o otherSides) turn(wins *[propCount]winner, mask *propMask, l, r propID) {
	var placed, inline [2]*winner // for the left and the right
	for i, id := range [2]propID{l, r} {
		file := func(w winner) {
			if w.parsed.inline {
				inline[1-i] = &w
			} else {
				placed[i] = &w
			}
		}
		if mask[id>>6]&(1<<(id&63)) != 0 {
			file(wins[id])
		}
		for _, other := range o {
			if other.id == id {
				file(other.w)
			}
		}
	}
	if inline[0] == nil && inline[1] == nil {
		return
	}
	for i, id := range [2]propID{l, r} {
		best := placed[i]
		if in := inline[i]; best == nil || in != nil && best.beatenBy(in.key, in.near, in.order) {
			best = in
		}
		if best == nil {
			wins[id] = winner{}
			mask[id>>6] &^= 1 << (id & 63)
			continue
		}
		wins[id] = *best
		mask[id>>6] |= 1 << (id & 63)
	}
}
