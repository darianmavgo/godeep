package layout

import (
	"image/color"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/dom"
)

// Mark is what a selection covers of a run or a picture.
type Mark struct {
	Ink, Back color.NRGBA
	From, To  int  // bytes of the run's text
	Tail      bool // the selection goes on after the line
}

// Place in the text of an element, which is what its text nodes say together:
// after Solid characters that are not white space, and after Space white space
// that shows, which is one space for as many as collapse.
type TextPlace struct{ Solid, Space int }

func (a TextPlace) before(b TextPlace) bool {
	return a.Solid < b.Solid || a.Solid == b.Solid && a.Space < b.Space
}

// Selected is the part of the text of an element that is selected.
type Selected struct {
	From, To  TextPlace
	All       bool // whatever it shows: a picture, a field
	Last      bool // the selection ends there
	Ink, Back color.NRGBA
}

// Mark marks what is selected of b, by element, and unmarks the rest.
func (b *Box) Mark(sel map[*dom.Node]Selected) {
	at := map[*dom.Node]TextPlace{}
	var walk func(*Box)
	walk = func(b *Box) {
		if b == nil {
			return
		}
		b.Marked = nil
		if s, ok := sel[b.Node]; ok && s.All && b.Node.Tag != "input" && b.Node.Tag != "textarea" {
			b.Marked = &Mark{Back: s.Back}
		}
		for i := range b.Lines {
			runs := inOrder(&b.Lines[i])
			final := len(runs) - 1
			for final > 0 && runs[final].Text == "" && runs[final].Box == nil && !runs[final].picture() { // of a <br>
				final--
			}
			for j, r := range runs {
				r.Marked = nil
				if r.Box != nil {
					walk(r.Box)
					continue
				}
				s, ok := sel[r.Node]
				if !ok {
					continue
				}
				if s.All {
					r.Marked = &Mark{Ink: s.Ink, Back: s.Back, To: len(r.Text), Tail: j == final && r.Text != ""}
					continue
				}
				if r.Face == nil || r.Text == "" {
					continue
				}
				from, to, end := s.within(r.Text, at[r.Node])
				at[r.Node] = end
				if from < to {
					goesOn := !s.Last || end.before(s.To)
					r.Marked = &Mark{Ink: s.Ink, Back: s.Back, From: from, To: to, Tail: goesOn && !r.hangs && to == len(r.Text) && j == final && r.Node.Tag != "button"}
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(b)
}

// within returns the bytes of text that are selected, if it begins at at, and
// where it ends.
func (s Selected) within(text string, at TextPlace) (from, to int, end TextPlace) {
	from = -1
	for i, r := range text {
		next := at.after(r)
		in := at.before(s.To) && !at.before(s.From)
		if !unicode.IsSpace(r) { // the white space before it may not show
			in = at.Solid < s.To.Solid && at.Solid >= s.From.Solid
		}
		if in {
			if from < 0 {
				from = i
			}
			to = i + utf8.RuneLen(r)
		}
		at = next
	}
	return max(from, 0), to, at
}

func (a TextPlace) after(r rune) TextPlace {
	if unicode.IsSpace(r) {
		return TextPlace{a.Solid, a.Space + 1}
	}
	return TextPlace{a.Solid + 1, 0}
}

// Spot is a place in the text of Node.
type Spot struct {
	Node  *dom.Node
	At    TextPlace // the place between two characters that is nearest
	Char  TextPlace // the start of the character
	Next  bool      // At is at the start of a line: before the next character, not after the last
	On    bool      // the point is on the text itself
	Blank bool      // the character is white space
	dx    float64
	dy    float64
	run   *Run
	i, c  int
}

// TextAt returns the place in the text of b that is nearest to the point (x, y)
// of the page as v shows it: in the innermost box around the point that has
// text, on the nearest line. The text of the elements to skip isn't looked at.
func (ix *Index) TextAt(b *Box, x, y float64, v View, skip func(*dom.Node) bool) (Spot, bool) {
	best := Spot{dx: math.Inf(1), dy: math.Inf(1)}
	if b == nil {
		return best, false
	}
	b.nearText(&best, x, y, b.Shift(0, Endless, v), v, skip)
	if best.run == nil {
		return best, false
	}
	r := best.run
	var at TextPlace
	for _, p := range ix.textParts(r.Node) {
		if p.r == r {
			break
		}
		for _, c := range p.r.Text {
			at = at.after(c)
		}
	}
	best.Node, best.At, best.Char, best.Next = r.Node, at, at, best.i == 0
	for i, c := range r.Text {
		if i < best.i {
			best.At = best.At.after(c)
		}
		if i < best.c {
			best.Char = best.Char.after(c)
		} else if i == best.c {
			best.Blank = unicode.IsSpace(c)
		}
	}
	return best, true
}

// nearText looks in b, and reports whether the point is in b and b has text.
func (b *Box) nearText(best *Spot, x, pageY, off float64, v View, skip func(*dom.Node) bool) bool {
	if b == nil {
		return false
	}
	if b.Turn != nil {
		y, ok := 0.0, false
		if x, y, ok = b.Turn.back(b, x, pageY-off); !ok {
			return false
		}
		pageY = y + off
	}
	y := pageY - off
	in := b.contains(x, y)
	if !in && b.Clips() {
		return false
	}
	mine := Spot{dx: math.Inf(1), dy: math.Inf(1)}
	inner := func(c *Box) bool {
		if c == nil {
			return false
		}
		at := Spot{dx: math.Inf(1), dy: math.Inf(1)}
		hit := c.nearText(&at, x, pageY, c.Shift(off, Endless, v), v, skip)
		if hit || at.closer(&mine) {
			mine = at
		}
		return hit
	}
	done := false
	for i := len(b.Children) - 1; i >= 0 && !done; i-- {
		done = inner(b.Children[i])
	}
	for i := 0; i < len(b.Lines) && !done; i++ {
		ln := &b.Lines[i]
		for j := range ln.Runs {
			r := &ln.Runs[j]
			if r.Box != nil {
				if done = inner(r.Box); done {
					break
				}
				continue
			}
			if r.Face == nil || r.Text == "" || r.Node == nil || r.Hidden() || strings.HasPrefix(r.Node.Tag, "::") || skip(r.Node) {
				continue
			}
			at := Spot{dx: max(r.X-x, x-r.X-r.W, 0), dy: max(ln.Y-y, y-ln.Y-ln.H, 0), run: r}
			if y == ln.Y+ln.H {
				at.dy = 1e-6 // that is the next line's
			}
			at.On = at.dy == 0 && x >= r.X && x < r.X+r.W
			if at.closer(&mine) {
				at.i, at.c = r.at(x)
				mine = at
			}
		}
	}
	if mine.run == nil {
		return false
	}
	*best = mine
	return in
}

func (a *Spot) closer(b *Spot) bool {
	return a.run != nil && (b.run == nil || a.dy < b.dy || a.dy == b.dy && (a.dx < b.dx || a.dx == b.dx && a.On && !b.On))
}

// at returns the places in the text of r nearest to x and at the start of the
// character there.
func (r *Run) at(x float64) (near, start int) {
	x -= r.X
	if r.level%2 == 1 {
		x = r.W - x
	}
	was, from := 0.0, 0
	for i := range r.Text {
		if i == 0 {
			continue
		}
		w := r.Face.Measure(r.Text[:i])
		if x < w {
			if x < (was+w)/2 {
				return from, from
			}
			return i, from
		}
		was, from = w, i
	}
	if x < (was+r.W)/2 {
		return from, from
	}
	return len(r.Text), from
}

// Extent returns where the bytes from to to of its text are.
func (r *Run) Extent(from, to int) (x0, x1 float64) {
	x0, x1 = 0, r.W
	if from > 0 {
		x0 = r.Face.Measure(r.Text[:from])
	}
	if to < len(r.Text) {
		x1 = r.Face.Measure(r.Text[:to])
	}
	if r.level%2 == 1 {
		x0, x1 = r.W-x1, r.W-x0
	}
	return r.X + x0, r.X + x1
}

// Leftward reports whether its text runs to the left.
func (r *Run) Leftward() bool { return r.level%2 == 1 }
