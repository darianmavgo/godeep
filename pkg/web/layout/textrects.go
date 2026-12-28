package layout

import (
	"unicode"

	"godeep/pkg/web/dom"
)

// A TextRect is where a part of a text is on one line.
type TextRect struct{ X, Y, W, H float64 }

// TextRects returns where the characters from to to of the text directly in
// target are, a rectangle for each line. White space is not counted, since
// layout changes it. all is how many characters the text has: if there are not
// as many in the lines (an icon font, for instance), the rectangles are those
// of the whole text.
func (ix *Index) TextRects(target *dom.Node, from, to, all int) []TextRect {
	parts := ix.textParts(target)
	at := 0
	if n := len(parts); n > 0 {
		at = parts[n-1].at + parts[n-1].n
	}
	if at != all {
		from, to = 0, at
	}
	var out []TextRect
	open := false // whether the last rectangle may grow
	for _, p := range parts {
		if p.at+p.n <= from || p.at >= to {
			// White space belongs to the text around it.
			if p.n > 0 || p.at <= from || p.at >= to {
				open = false
				continue
			}
		}
		x0, y0, x1, y1 := p.r.rect(p.ln)
		if w := p.r.Face.Measure(p.r.Text); w > 0 && p.n > 0 {
			scale := (x1 - x0) / w
			end := x1
			start := x0
			if to < p.at+p.n {
				end = x0 + scale*p.r.Face.Measure(before(p.r.Text, to-p.at, false))
			}
			if from > p.at {
				x0 += scale * p.r.Face.Measure(before(p.r.Text, from-p.at, true))
			}
			if p.r.level%2 == 1 { // it begins at the right
				x0, end = start+x1-end, start+x1-x0
			}
			x1 = end
		}
		if open && p.join {
			l := &out[len(out)-1]
			end := max(l.X+l.W, x1)
			l.X = min(l.X, x0)
			l.W = end - l.X
			continue
		}
		out = append(out, TextRect{x0, y0, x1 - x0, y1 - y0})
		open = true
	}
	return out
}

// inOrder are the runs of a line as they follow each other in the text.
func inOrder(ln *Line) []*Run {
	out := make([]*Run, len(ln.Runs))
	for i := range ln.Runs {
		at := i
		if o := ln.Runs[i].order; o > 0 && o <= len(out) {
			at = o - 1
		}
		out[at] = &ln.Runs[i]
	}
	return out
}

// Unseen reports whether layout may drop r from a text: white space, and a place to break.
func Unseen(r rune) bool { return unicode.IsSpace(r) || r == '\u200b' }

// solid counts the characters of s that are not white space.
func solid(s string) int {
	n := 0
	for _, r := range s {
		if !Unseen(r) {
			n++
		}
	}
	return n
}

// before returns the start of s with n characters that are not white space,
// and, with space, the white space after them.
func before(s string, n int, space bool) string {
	for i, r := range s {
		if Unseen(r) {
			continue
		}
		if n == 0 {
			return s[:i]
		}
		if n--; n == 0 && !space {
			return s[:i+len(string(r))]
		}
	}
	return s
}

// textPart is a run with text directly in an element.
type textPart struct {
	r    *Run
	ln   *Line
	at   int // of its first character
	n    int
	join bool // it follows the part before on the same line
}

// textParts are the runs of the text directly in target, as they follow each
// other.
func (ix *Index) textParts(target *dom.Node) (parts []textPart) {
	var root *Box
	for n := target; n != nil && root == nil; n = n.Up() {
		root = ix.boxes[n]
	}
	at := 0
	var walk func(*Box)
	walk = func(b *Box) {
		if b == nil {
			return
		}
		for i := range b.Lines {
			ln, join := &b.Lines[i], false
			for _, r := range inOrder(ln) {
				if r.Node != target || r.Face == nil || r.Box != nil {
					walk(r.Box)
					join = false
					continue
				}
				n := solid(r.Text)
				parts = append(parts, textPart{r, ln, at, n, join})
				at += n
				join = true
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	return parts
}

// TextLine is a TextRect with the characters in it, From to To, white space not counted.
// Led and Trailed say that white space stands before and after them.
type TextLine struct {
	TextRect
	From, To     int
	Led, Trailed bool
}

// TextLines are the lines of the characters from to to of the text directly in target. led and
// trailed say that the white space before and after them is a part of it.
func (ix *Index) TextLines(target *dom.Node, from, to, all int, led, trailed bool) []TextLine {
	var out []TextLine
	var gap *TextLine // white space that nothing has come after yet
	for _, p := range ix.textParts(target) {
		if !p.join {
			gap = nil
		}
		if p.n == 0 && p.r.Text != "" && (p.at > from || p.at == from && led) && (p.at < to || p.at == to && trailed) {
			x0, y0, x1, y1 := p.r.rect(p.ln)
			if last := len(out) - 1; p.join && last >= 0 && out[last].To == p.at {
				o := &out[last]
				end := max(o.X+o.W, x1)
				o.X = min(o.X, x0)
				o.W, o.Trailed = end-o.X, true
			} else {
				gap = &TextLine{TextRect: TextRect{x0, y0, x1 - x0, y1 - y0}}
			}
			continue
		}
		a, b := max(from, p.at), min(to, p.at+p.n)
		if a >= b {
			continue
		}
		var r TextRect
		if x0, y0, x1, y1 := p.r.rect(p.ln); a == p.at && b == p.at+p.n {
			r = TextRect{x0, y0, x1 - x0, y1 - y0}
		} else if l := ix.TextRects(target, a, b, all); len(l) > 0 {
			r = l[0]
		} else {
			continue
		}
		text := []rune(p.r.Text)
		l := TextLine{TextRect: r, From: a, To: b, Led: a == p.at && unicode.IsSpace(text[0]), Trailed: b == p.at+p.n && unicode.IsSpace(text[len(text)-1])}
		if last := len(out) - 1; p.join && last >= 0 && out[last].To == a {
			o := &out[last]
			end := max(o.X+o.W, l.X+l.W)
			o.X = min(o.X, l.X)
			o.W, o.To, o.Trailed = end-o.X, b, l.Trailed
			continue
		}
		if gap != nil {
			end := max(l.X+l.W, gap.X+gap.W)
			l.X = min(l.X, gap.X)
			l.W, l.Led, gap = end-l.X, true, nil
		}
		out = append(out, l)
	}
	return out
}

// Blank is where white space is that stands after at other characters of the text directly in
// target, if it is all that a run has: that after skip others.
func (ix *Index) Blank(target *dom.Node, at, skip int) (r TextRect, ok bool) {
	for _, p := range ix.textParts(target) {
		if p.n == 0 && p.at == at && p.r.Text != "" {
			if skip--; skip >= 0 {
				continue
			}
			x0, y0, x1, y1 := p.r.rect(p.ln)
			return TextRect{x0, y0, x1 - x0, y1 - y0}, true
		}
	}
	return r, false
}

// Written is the text directly in target as the layout has it, and where it is.
func (ix *Index) Written(target *dom.Node) (text string, l []TextLine) {
	n := 0
	for _, p := range ix.textParts(target) {
		x0, y0, x1, y1 := p.r.rect(p.ln)
		to := n + len([]rune(p.r.Text))
		l = append(l, TextLine{TextRect: TextRect{x0, y0, x1 - x0, y1 - y0}, From: n, To: to})
		text, n = text+p.r.Text, to
	}
	return text, l
}
