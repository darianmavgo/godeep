package content

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// TextLine is a part of a text on one line: where it is in the document, and which UTF-16
// units of the text are in it.
type TextLine struct {
	X, Y, W, H float64
	From, To   int
}

// TextLines are the lines that the text n is on.
func (p *Page) TextLines(n *dom.Node) (out []TextLine) {
	if n.Type != dom.TypeText || n.Parent == nil {
		return nil
	}
	// Layout counts the characters of all texts in the element, without white space.
	a, all := 0, 0
	blanks, blankAt := 0, -1 // texts of white space that nothing else is between, before n
	var at []int             // where the characters of n are
	ends, seen := 0, false
	for _, c := range n.Parent.Children {
		if c.Type != dom.TypeText {
			if st := p.Styles[c]; st != nil && st.Display != "contents" && st.Display != "none" && !strings.HasPrefix(st.Display, "inline") {
				blankAt = -1 // another line
			}
			continue
		}
		if c == n {
			if a = all; blankAt != all {
				blanks = 0
			}
		}
		was := all
		units := 0
		for _, r := range c.Text {
			if !layout.Unseen(r) {
				if c == n {
					at = append(at, units)
				}
				all++
			}
			units += max(utf16.RuneLen(r), 1)
		}
		if c == n {
			ends = units
			seen = true
		} else if !seen && was == all && c.Text != "" {
			if blankAt != all {
				blanks, blankAt = 0, all
			}
			blanks++
		}
	}
	ix := p.boxIndex()
	down := ix.ShownAt(n.Parent, p.view())
	if len(at) == 0 {
		if r, ok := ix.Blank(n.Parent, a, blanks); ok {
			return []TextLine{{r.X, r.Y + down, math.Ceil((r.X+r.W)*64)/64 - r.X, r.H, 0, 1}}
		}
		return nil
	}
	units := utf16.Encode([]rune(n.Text))
	for _, l := range ix.TextLines(n.Parent, a, a+len(at), all, at[0] > 0, unicode.IsSpace(rune(units[len(units)-1]))) {
		from, to := at[l.From-a], ends
		if l.To-a < len(at) {
			to = at[l.To-a]
		}
		for to > 0 && unicode.IsSpace(rune(units[to-1])) {
			to--
		}
		if l.Led && from > 0 {
			from--
		}
		if l.Trailed && to < ends {
			to++
		}
		out = append(out, TextLine{l.X, l.Y + down, math.Ceil((l.X+l.W)*64)/64 - l.X, l.H, from, to})
	}
	return out
}

// PartText is the text of the pseudo-element that n stands for, and the lines it is on.
func (p *Page) PartText(n *dom.Node) (text string, out []TextLine) {
	in := p.boxed(n)
	if in == n {
		return "", nil
	}
	ix := p.boxIndex()
	down := ix.ShownAt(in, p.view())
	text, l := ix.Written(in)
	for _, l := range l {
		out = append(out, TextLine{l.X, l.Y + down, l.W, l.H, l.From, l.To})
	}
	return text, out
}
