package layout

import (
	"godeep/pkg/web/css"
	"slices"
	"unicode/utf8"
)

func emphasized(st *css.Style) *css.Emphasis {
	if st == nil || st.Emphasis.Mark == "" {
		return nil
	}
	return &st.Emphasis
}

// MarkRise is how far the baseline of the marks at the letters of r is above
// the baseline of the letters.
func (r *Run) MarkRise() float64 {
	mark, _ := utf8.DecodeRuneInString(r.Emphasis.Mark)
	over, under := r.Face.Marking().Em(mark)
	up, down := r.em()
	if r.Emphasis.Under {
		return -r.Face.Ceil(down + over)
	}
	return r.Face.Ceil(up + under)
}

// em is how far the letters of r go above and below their baseline, without
// what the font has around them.
func (r *Run) em() (up, down float64) {
	c, _ := utf8.DecodeRuneInString(r.Text)
	over, under := r.Face.Em(c)
	return r.Face.Ascent - max(0, r.Face.Floor(r.Face.Ascent-over)), r.Face.Descent - max(0, r.Face.Floor(r.Face.Descent-under))
}

// annotated makes room between lines for the marks at letters, as Blink does
// for whatever stands at a line. If they fit in what the lines have left, or in
// the padding and margin of the block, nothing moves.
type annotated struct {
	room float64 // that the line before leaves, less than 0 if something is in this one's
}

func annotates(atoms []atom) bool {
	return slices.ContainsFunc(atoms, func(a atom) bool { return a.kind == atomWord && a.st != nil && a.st.Emphasis.Mark != "" })
}

// above is what is over the first line of b, for a line at y.
func (an *annotated) above(b *Box, y float64) {
	if y > b.Y+b.BorderW[0]+b.Pad[0]+0.5 {
		return
	}
	an.room = b.Pad[0]
	if b.BorderW[0] == 0 {
		an.room += max(0, b.Margin[0])
	}
}

// line is how far ln goes down, and what it needs below it.
func (an *annotated) line(ln *built) (shift, below float64) {
	over, under := 0.0, 0.0 // where what is on the line ends
	marks := [2]bool{}
	first := true
	for i := range ln.runs {
		r := &ln.runs[i]
		if r.Text == "" && r.Box == nil && !r.picture() {
			continue
		}
		up, down := r.rise+r.up, r.down-r.rise
		if r.Text != "" {
			up, down = r.em()
			up, down = up+r.rise, down-r.rise
			if m := r.Emphasis; m != nil {
				if h := r.Face.Size / 2; m.Under {
					down, marks[1] = down+h, true
				} else {
					up, marks[0] = up+h, true
				}
			}
		}
		if first {
			over, under, first = up, down, false
		}
		over, under = max(over, up), max(under, down)
	}
	more, left := over-ln.ascent, under-ln.descent
	if !marks[0] {
		more = min(more, 0)
	}
	if !marks[1] {
		left = min(left, 0)
	}
	switch {
	case more > 0:
		shift = max(0, more-max(0, an.room))
	case an.room < 0:
		shift = -min(-more, -an.room)
	}
	an.room = -left
	return shift, max(0, left)
}
