package layout

import (
	"image/color"
	"math"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// fieldLines puts the text of the field n on lines: on one, or as many as a
// textarea needs. The text of an input is in a box of its own, which cuts it
// off and scrolls it.
func (e *engine) fieldLines(b *Box, n *dom.Node, base *css.Style, text string, x, y, w float64) {
	in := *css.Anonymous(base, "block")
	area := n.Tag == "textarea"
	if !area || n.Get("wrap") == "off" {
		in.WhiteSpace = "pre"
	}
	holder := b
	if !area {
		in.Overflow, in.OverflowX, in.OverflowY = "hidden", "clip", "clip"
		in.TextOverflow = base.TextOverflow
		strutH, _, _ := e.strut(&in)
		holder = &Box{Style: &in, X: x, Y: y, W: w, H: strutH, ContentW: w, ContentH: strutH}
		b.Children = append(b.Children, holder)
	}
	if text == "" || w <= 0 {
		return
	}
	node := &dom.Node{Type: dom.TypeElement, Tag: "::text", Parent: n}
	node.Children = []*dom.Node{{Type: dom.TypeText, Text: text, Parent: node}}
	if e.pseudoStyles == nil {
		e.pseudoStyles = map[*dom.Node]*css.Style{}
	}
	e.pseudoStyles[node] = &in
	defer delete(e.pseudoStyles, node)
	floats := e.floats
	e.floats = nil // they are outside
	holder.Lines = e.wrapLines(holder, node.Children, &in, x, y, w, 0)
	e.floats = floats
	for i := range holder.Lines {
		for j := range holder.Lines[i].Runs {
			holder.Lines[i].Runs[j].Node = n
		}
	}
}

// EditText is the text of a field as it is on its lines. Places in it are
// numbers of characters.
type EditText struct {
	in     *Box // which has the lines
	lines  []editLine
	pieces []editPiece
	n      int
}

type editLine struct {
	from, to int // without the line break
	y, h     float64
	x        float64 // where it begins if it has no text
}

type editPiece struct {
	line     int
	r        *Run
	from, to int
}

// EditText finds text on the lines of the field b, which shows it.
func (b *Box) EditText(text string) *EditText {
	in := b
	if b.Node != nil && b.Node.Tag == "input" && len(b.Children) > 0 {
		in = b.Children[len(b.Children)-1]
	}
	left, top, w := in.X, in.Y, in.W
	if in == b {
		left, top = b.X+b.BorderW[3]+b.Pad[3]-b.Scrolled[0], b.Y+b.BorderW[0]+b.Pad[0]-b.Scrolled[1]
		w = b.ContentW
	}
	if st := in.Style; st != nil {
		switch st.TextAlign {
		case "center":
			left += w / 2
		case "right":
			left += w
		}
	}
	t := &EditText{in: in}
	chars := []rune(text)
	t.n = len(chars)
	at, h := 0, 0.0
	lines := in.Lines
	if len(chars) == 0 {
		lines = nil // they are those of the placeholder, which may be in another font
	}
	for i := range lines {
		ln := &lines[i]
		from := at
		for _, r := range inOrder(ln) {
			if r.Text == "" || r.Box != nil {
				continue
			}
			p := editPiece{line: len(t.lines), r: r, from: at}
			for _, c := range r.Text {
				for at < len(chars) && unicode.IsSpace(chars[at]) && !unicode.IsSpace(c) && chars[at] != '\n' {
					at++ // it isn't shown
				}
				if at < len(chars) && chars[at] != '\n' && unicode.IsSpace(chars[at]) == unicode.IsSpace(c) {
					at++
				}
			}
			p.to = at
			t.pieces = append(t.pieces, p)
		}
		t.lines = append(t.lines, editLine{from: from, to: at, y: ln.Y, h: ln.H, x: left})
		top, h = ln.Y+ln.H, ln.H
		if at < len(chars) && chars[at] == '\n' {
			at++
		}
	}
	if len(t.lines) == 0 || len(chars) > 0 && chars[len(chars)-1] == '\n' { // the caret can go there
		if h == 0 {
			h = max(in.ContentH, 1)
			if b.strut > 0 {
				h = b.strut
			}
		}
		t.lines = append(t.lines, editLine{from: len(chars), to: len(chars), y: top, h: h, x: left})
	}
	return t
}

// Len is how many characters it has.
func (t *EditText) Len() int { return t.n }

func (t *EditText) line(at int) int {
	for i := len(t.lines) - 1; i > 0; i-- {
		if t.lines[i].from <= at {
			return i
		}
	}
	return 0
}

// Caret is where the caret is at a place.
func (t *EditText) Caret(at int) (x, y, h float64) {
	i := t.line(at)
	ln := t.lines[i]
	x = ln.x
	for _, p := range t.pieces {
		if p.line != i || at < p.from {
			continue
		}
		b := byteAt(p.r.Text, at-p.from)
		x0, x1 := p.r.Extent(0, b)
		if x = x1; p.r.Leftward() {
			x = x0
		}
	}
	return x, ln.y, ln.h
}

func byteAt(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

// At is the place nearest to a point, and that at the start of the character
// there.
func (t *EditText) At(x, y float64) (near, char int) {
	best, far := 0, math.Inf(1)
	for i, ln := range t.lines {
		if d := max(ln.y-y, y-ln.y-ln.h, 0); d < far {
			best, far = i, d
		}
	}
	return t.on(best, x)
}

func (t *EditText) on(line int, x float64) (near, char int) {
	near, char = t.lines[line].from, t.lines[line].from
	far := math.Inf(1)
	for _, p := range t.pieces {
		if d := max(p.r.X-x, x-p.r.X-p.r.W, 0); p.line == line && d < far {
			i, c := p.r.at(x)
			near, char = p.from+utf8.RuneCountInString(p.r.Text[:i]), p.from+utf8.RuneCountInString(p.r.Text[:c])
			far = d
		}
	}
	if end := t.LineEnd(char); near > end && line+1 < len(t.lines) {
		near = end
	}
	return near, char
}

// Above is the place at x on the line that is by lines below that of at, or
// the start or the end of the text.
func (t *EditText) Above(at, by int, x float64) int {
	i := t.line(at) + by
	if i < 0 {
		return 0
	}
	if i >= len(t.lines) {
		return t.n
	}
	near, _ := t.on(i, x)
	return near
}

// LineStart is the start of the line that at is on.
func (t *EditText) LineStart(at int) int { return t.lines[t.line(at)].from }

// LineEnd is its end, before the space at which it was broken.
func (t *EditText) LineEnd(at int) int {
	i := t.line(at)
	end := t.lines[i].to
	if i+1 < len(t.lines) && t.lines[i+1].from == end && end > t.lines[i].from {
		end--
	}
	return end
}

// Mark marks what is between two places.
func (t *EditText) Mark(from, to int, ink, back color.NRGBA) {
	for i, ln := range t.lines { // the empty ones
		if ln.from != ln.to || i >= len(t.in.Lines) || len(t.in.Lines[i].Runs) == 0 || len(t.pieces) == 0 {
			continue
		}
		r := &t.in.Lines[i].Runs[0]
		if r.Marked = nil; r.Text == "" && r.Box == nil && from <= ln.from && ln.from < to {
			r.Face = t.pieces[0].r.Face
			r.Marked = &Mark{Ink: ink, Back: back, Tail: true}
		}
	}
	for _, p := range t.pieces {
		p.r.Marked = nil
		if a, b := max(from, p.from), min(to, p.to); a < b {
			last := t.lines[p.line].to == p.to && p.line+1 < len(t.lines)
			p.r.Marked = &Mark{Ink: ink, Back: back, From: byteAt(p.r.Text, a-p.from), To: byteAt(p.r.Text, b-p.from), Tail: last && to > p.to && b == p.to && !p.r.hangs}
		}
	}
}

// Slide shows the text of an input from x of it on, or as near as it can be,
// and Slid is that.
func (t *EditText) Slide(x float64) {
	in := t.in
	if in.scrollport() || in.Node != nil {
		return // it scrolls by itself
	}
	dx := in.Scrolled[0] - x
	in.Scrolled[0] = x
	for i := range in.Lines {
		for j := range in.Lines[i].Runs {
			in.Lines[i].Runs[j].X += dx
		}
	}
	for i := range t.lines {
		t.lines[i].x += dx
	}
}

func (t *EditText) Slid() float64 { return t.in.Scrolled[0] }

// Bounds is the part of the field that shows text.
func (t *EditText) Bounds() (x0, x1 float64) { return t.in.X, t.in.X + t.in.W }

// TextLines are the lines with the text of the field b.
func (b *Box) TextLines() []Line {
	if b.Node != nil && b.Node.Tag == "input" && len(b.Lines) == 0 && len(b.Children) > 0 {
		return b.Children[len(b.Children)-1].Lines
	}
	return b.Lines
}

// Light gives what is between two places a highlight, over those it has.
func (t *EditText) Light(from, to int, st *css.Style) {
	for _, p := range t.pieces {
		if a, b := max(from, p.from), min(to, p.to); a < b && p.r.Face != nil {
			in := Light{From: byteAt(p.r.Text, a-p.from), To: byteAt(p.r.Text, b-p.from), Style: st}
			if st.Decoration.Lines != 0 {
				in.Lines = decorOf(st, p.r.Face, p.r.rise)
			}
			p.r.Lights = append(p.r.Lights, in)
		}
	}
}
