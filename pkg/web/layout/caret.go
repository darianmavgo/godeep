package layout

import (
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/dom"
)

// CaretAt returns where a caret stands in the text of the element n, in the
// layout: its place and height. up puts it at the end of a line that the text
// goes on after, and not at the start of the next.
func (ix *Index) CaretAt(n *dom.Node, place TextPlace, up bool) (x, y, h float64, ok bool) {
	var at TextPlace
	var best textPart
	i := 0
	for _, p := range ix.textParts(n) {
		if p.r.Text == "" {
			continue
		}
		if ok {
			first, _ := utf8.DecodeRuneInString(p.r.Text)
			// White space at the end of a line may not show.
			reached := !at.before(place) || at.Solid == place.Solid && !unicode.IsSpace(first)
			if reached && (up || p.ln == best.ln) {
				break
			}
			if reached {
				best, i = p, 0
				break
			}
		}
		best, i, ok = p, 0, true
		for j, c := range p.r.Text {
			if !at.before(place) || at.Solid == place.Solid && !unicode.IsSpace(c) {
				break
			}
			at = at.after(c)
			i = j + utf8.RuneLen(c)
		}
		if i < len(p.r.Text) {
			break
		}
	}
	if !ok {
		return 0, 0, 0, false
	}
	r := best.r
	if i == 0 {
		if x, _ = r.Extent(0, len(r.Text)); r.Leftward() {
			_, x = r.Extent(0, len(r.Text))
		}
	} else if _, x = r.Extent(0, i); r.Leftward() {
		x, _ = r.Extent(0, i)
	}
	y, h = best.ln.Baseline-r.Rise-r.Face.Ascent, r.Face.Ascent+r.Face.Descent
	return x, y, h, true
}

// BlankLine returns the line number nth of those in b that show nothing: that
// a <br> alone makes.
func (b *Box) BlankLine(nth int) (ln Line, ok bool) {
	var walk func(*Box)
	walk = func(b *Box) {
		for i := range b.Lines {
			blank := true
			for j := range b.Lines[i].Runs {
				r := &b.Lines[i].Runs[j]
				blank = blank && r.Text == "" && r.Box == nil && r.ImgW == 0
			}
			if blank && !ok {
				ln, ok = b.Lines[i], nth == 0
				nth--
			}
		}
		for _, c := range b.Children {
			if c != nil && c.Anon && !ok {
				walk(c)
			}
		}
	}
	walk(b)
	return ln, ok
}

// Content is where the content of b begins, and how wide it is.
func (b *Box) Content() (x, y, w float64) {
	return b.X + b.BorderW[3] + b.Pad[3], b.Y + b.BorderW[0] + b.Pad[0], b.ContentW
}
