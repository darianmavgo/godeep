package content

import (
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/dom"
)

// caretRects are the rectangles of an empty range before the UTF-16 unit at of the text n, as
// x, y, w and h, relative to the viewport: one without width, or two where a line ends within a
// word, at its end and at the start of the next. Chromium has two as well where the text changes
// its direction, here it is one.
func (p *Page) caretRects(n *dom.Node, at int) (out []float64) {
	text := utf16.Encode([]rune(n.Text))
	if at = min(at, len(text)); len(text) == 0 {
		return nil
	}
	space := func(i int) bool { return i >= 0 && i < len(text) && unicode.IsSpace(rune(text[i])) }
	keep, lines := p.keepsSpace(n.Parent)
	if lines && at == len(text) && text[at-1] == '\n' {
		return nil // on no line of this text
	}
	if !keep && strings.TrimSpace(n.Text) == "" && len(p.TextLines(n)) == 0 {
		return nil // it doesn't show
	}
	l := placer{p: p}
	place := l.of(n, at)
	ix := p.boxIndex()
	dx, dy := -p.scrollX, ix.ShownAt(n.Parent, p.view())-p.scrollY
	for _, up := range []bool{true, false} {
		if up && (at == 0 || space(at-1) && !space(at) && at < len(text)) || !up && at > 0 && (at == len(text) || space(at)) {
			continue
		}
		x, y, h, ok := ix.CaretAt(n.Parent, place, up)
		if !ok {
			return nil
		}
		if st := p.Styles[n.Parent]; at == 0 && n != n.Parent.Children[0] && st != nil && !st.RTL {
			if l := p.TextLines(n); len(l) > 0 { // not at the end of what stands before it
				x = l[0].X
			}
		}
		if y += dy; len(out) == 0 || out[1] != y {
			out = append(out, x+dx, y, 0, h)
		}
	}
	return out
}
