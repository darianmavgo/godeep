package layout

import (
	"slices"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// Text that runs from right to left (Hebrew, Arabic, or what direction and
// unicode-bidi ask for) keeps its order in the document up to here. Each piece
// gets a level by the Unicode Bidirectional Algorithm, over the whole block,
// and the pieces of a line then stand in the order that these make.

// levels gives the atoms of a block their levels, and parts words that run
// both ways. It reports false, for nearly every block, if all goes to the
// right.
func (e *engine) levels(atoms []atom, held []heldAt, block *css.Style) ([]atom, bool) {
	if !block.RTL && !slices.ContainsFunc(atoms, func(a atom) bool {
		return a.st != nil && (a.st.RTL || turns(a.st)) || strings.ContainsFunc(a.text, func(r rune) bool { return r >= 0x590 && skia.Turns(r) })
	}) {
		return atoms, false
	}
	// The text of the block, with what the elements in it say as characters.
	var text []rune
	from := make([]int, len(atoms)) // where each atom is in it
	var open []*dom.Node
	closeTo := func(n int) {
		for len(open) > n {
			text = append(text, ends(e.style(open[len(open)-1]))...)
			open = open[:len(open)-1]
		}
	}
	var last *dom.Node
	for i := range atoms {
		a := &atoms[i]
		if a.node != last || i == 0 {
			last = a.node
			chain := e.turners(a)
			same := 0
			for same < len(chain) && same < len(open) && chain[same] == open[same] {
				same++
			}
			closeTo(same)
			for _, n := range chain[same:] {
				text = append(text, starts(e.style(n))...)
				open = append(open, n)
			}
		}
		from[i] = len(text)
		switch {
		case a.kind == atomBreak:
			text = append(text, '\n')
		case a.kind == atomImage || a.kind == atomBox:
			text = append(text, 0xfffc)
		default:
			text = append(text, []rune(a.text)...)
		}
	}
	closeTo(0)
	at := skia.Levels(text, block.RTL)
	if at == nil {
		return atoms, false
	}
	base := uint8(0)
	if block.RTL {
		base = 1
	}
	out := make([]atom, 0, len(atoms))
	next := 0
	for i := range atoms {
		for ; next < len(held) && held[next].child.at <= i; next++ {
			held[next].child.at = len(out)
		}
		a := atoms[i]
		if a.kind != atomWord {
			if a.level = base; from[i] < len(at) && (a.text != "" || a.kind == atomImage || a.kind == atomBox) {
				a.level = at[from[i]]
			}
			if a.kind == atomGap { // the edge of an element, on the side where that begins or ends
				if st := e.style(a.node); st != nil && st.RTL {
					a.level = 1
				} else {
					a.level = 2 * base
				}
			}
			out = append(out, a)
			continue
		}
		s, k := a.text, from[i]
		for s != "" {
			end, n := 0, 0
			for j, r := range s {
				if at[k+n] != at[k] {
					break
				}
				end = j + utf8.RuneLen(r)
				if r == utf8.RuneError {
					_, w := utf8.DecodeRuneInString(s[j:])
					end = j + w
				}
				n++
			}
			b := a
			b.level = at[k]
			if b.level%2 == 1 {
				b.face = a.face.Running(-1)
			} else if strings.ContainsFunc(s[:end], skia.GoesLeft) { // it is made to
				b.face = a.face.Running(1)
			}
			if b.text = s[:end]; b.face != a.face || end < len(a.text) {
				b.advance = b.face.Measure(b.text)
			}
			out = append(out, b)
			a.brk, a.apart = false, false
			s, k = s[end:], k+n
		}
	}
	for ; next < len(held); next++ {
		held[next].child.at = len(out)
	}
	return out, true
}

// turners are the elements around a that say something about direction, the
// outer ones first.
func (e *engine) turners(a *atom) (out []*dom.Node) {
	n := a.node
	if a.kind == atomImage || a.kind == atomBox {
		n = parent(n)
	}
	for ; n != nil && n.Type == dom.TypeElement; n = parent(n) {
		st := e.style(n)
		if st == nil || !e.isInline(n) && st.Display != "contents" {
			if st != nil && strings.HasSuffix(st.Bidi, "override") {
				out = append(out, n)
			}
			break
		}
		if !plainBidi(st) {
			out = append(out, n)
		}
	}
	slices.Reverse(out)
	return out
}

// starts and ends are the control characters that an element stands for (CSS
// Writing Modes, "unicode-bidi").
func starts(st *css.Style) []rune {
	pick := func(ltr, rtl rune) rune {
		if st.RTL {
			return rtl
		}
		return ltr
	}
	switch st.Bidi {
	case "embed":
		return []rune{pick(0x202a, 0x202b)}
	case "bidi-override":
		return []rune{pick(0x202d, 0x202e)}
	case "isolate":
		return []rune{pick(0x2066, 0x2067)}
	case "isolate-override":
		return []rune{0x2068, pick(0x202d, 0x202e)}
	case "plaintext":
		return []rune{0x2068}
	}
	return nil
}

func ends(st *css.Style) []rune {
	switch st.Bidi {
	case "embed", "bidi-override":
		return []rune{0x202c}
	case "isolate", "plaintext":
		return []rune{0x2069}
	case "isolate-override":
		return []rune{0x202c, 0x2069}
	}
	return nil
}

// turnLine puts the runs of a line in the order in which they are seen.
func turnLine(runs []Run, left bool) {
	levels := make([]uint8, len(runs))
	end := true // the spaces at the end go with the block
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		if end = end && r.Box == nil && !r.picture() && strings.TrimSpace(r.Text) == ""; end {
			r.level = 0
			if left {
				r.level = 1
			}
		}
		levels[i] = r.level
	}
	was := slices.Clone(runs)
	for at, i := range skia.VisualOrder(levels) {
		runs[at] = was[i]
		runs[at].order = i + 1
	}
}

// sideOf is where the block around n, a block in the flow, puts what is
// narrower than itself: "center", "left" or "right", as <center> and the align
// of a <div> say, or "" for where the text begins.
func (e *engine) sideOf(n *dom.Node, st *css.Style) string {
	up := parent(n)
	if up == nil || up.Type != dom.TypeElement || st.Float == "left" || st.Float == "right" || outOfFlow(st) || strings.HasPrefix(st.Display, "inline") {
		return ""
	}
	in := e.style(up)
	if in == nil || in.Display == "flex" || in.Display == "inline-flex" || in.Display == "grid" || in.Display == "inline-grid" {
		return ""
	}
	side, _ := strings.CutPrefix(in.AlignWord, "-webkit-")
	if side == in.AlignWord {
		return ""
	}
	return side
}

// fromRight reports whether n, a block in the flow, begins at the right side
// of the block around it.
func (e *engine) fromRight(n *dom.Node, st *css.Style) bool {
	up := parent(n)
	if up == nil || up.Type != dom.TypeElement || st.Float == "left" || st.Float == "right" || outOfFlow(st) || strings.HasPrefix(st.Display, "inline") {
		return false
	}
	in := e.style(up)
	return in != nil && in.RTL && (in.Display == "block" || in.Display == "flow-root" || in.Display == "list-item" || in.Display == "inline-block" || in.Display == "table-cell")
}

// turns reports whether unicode-bidi says something about the text in a box: isolate, which most
// blocks have, does only for inline ones.
func turns(st *css.Style) bool {
	return !plainBidi(st) && (st.Display == "inline" || st.Display == "contents" || st.Bidi != "isolate")
}

// plainBidi reports whether unicode-bidi is normal.
func plainBidi(st *css.Style) bool { return st.Bidi == "" || st.Bidi == "normal" }
