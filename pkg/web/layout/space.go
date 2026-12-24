package layout

import (
	"cmp"
	"math"
	"slices"

	"godeep/pkg/web/css"
)

// space is what the children of a box are in: the space of a box that keeps
// theirs, or the view of an eye.
type space struct {
	of css.Matrix4 // from the layout to what is seen
	on css.Matrix4 // what is done anyway to what is in the box
	// none says that nothing is, as the box itself shows nothing.
	none bool
}

// flattens reports whether st puts what is in it on one page, whatever
// transform-style says.
func flattens(st *css.Style) bool {
	return st.Overflow == "hidden" || st.Opacity < 1 || st.Filters != nil || st.Masked() || st.Clip != nil
}

// inSpace gives the boxes in b that are in the space sp, or that make one,
// what they look like in it.
func (b *Box) inSpace(sp *space) {
	st := b.Style
	if b.spaced && sp == nil { // it no longer is in one
		b.spaced, b.Bare, b.Turn = false, false, nil
		b.turn(st)
	}
	var next *space
	if st != nil && !b.Anon {
		own, has := css.Identity4, false
		if sp != nil || st.Space != nil {
			var m css.Matrix4
			if m, has = st.Transform4(b.W, b.H); !has {
				m = css.Identity4
			}
			was := b.Turn
			b.Turn = nil
			dx, dy := b.turn(st)
			x, y := st.Origin(b.W, b.H)
			x, y = x+b.X, y+b.Y
			own = css.Move4(x-dx, y-dy, 0).Mul(m).Mul(css.Move4(-x, -y, 0))
			if sp == nil {
				b.Turn = was
			}
		}
		if sp != nil {
			all := sp.of.Mul(own)
			back := st.Space != nil && st.Space.BackHidden && all.Away()
			b.spaced = true
			b.Bare = false
			if b.Turn = nil; has || back || sp.none {
				mx, my := b.X+b.W/2, b.Y+b.H/2
				turn, on := about(all, mx, my), about(sp.on, mx, my)
				if turn != nil && on != nil {
					undo, ok := on.Back()
					if turn = undo.after(turn); !ok {
						turn = nil
					}
				}
				if turn == nil || on == nil {
					turn = &Turn{Away: true}
				}
				turn.OX, turn.OY = b.W/2, b.H/2
				turn.Away = turn.Away || back
				b.Turn = turn
			}
			own = all
			mx, my := b.X+b.W/2, b.Y+b.H/2
			b.depth = (all[8]*mx + all[9]*my + all[11]) / max(1e-6, all[12]*mx+all[13]*my+all[15])
		}

		if s := st.Space; s != nil {
			deep := s.Deep && !flattens(st)
			if deep || s.Eye > 0 {
				next = &space{of: css.Identity4, on: css.Identity4}
				if deep {
					next.of, next.on = own, own
					on := about(own, b.X+b.W/2, b.Y+b.H/2)
					edge := on == nil || math.Abs(on.A*on.D-on.B*on.C) < 0.02
					if hollow := !b.shows(); edge || hollow && b.Turn != nil && !b.Turn.Away {
						next.on, next.none = css.Identity4, true
						b.Turn, b.Bare, b.spaced = nil, !hollow, true
					}
				}
				if s.Eye > 0 {
					x, y := s.EyeOver(b.W, b.H)
					x, y = x+b.X, y+b.Y
					next.of = next.of.Mul(css.Move4(x, y, 0)).Mul(css.Perspective4(s.Eye)).Mul(css.Move4(-x, -y, 0))
				}
			}
		}
	} else {
		next = sp // a box that no element has
	}
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			if c := b.Lines[i].Runs[j].Box; c != nil {
				c.inSpace(next)
			}
		}
	}
	for _, c := range b.Children {
		if c != nil {
			c.inSpace(next)
		}
	}
}

// shows reports whether b itself has something to see.
func (b *Box) shows() bool {
	st := b.Style
	return st.Background.A > 0 || st.Pictured() || b.BorderW != [4]float64{} || len(b.Lines) > 0 || len(st.BoxShadows) > 0 || b.Image != nil
}

// about is what m does as seen from the point x, y of the page. It is nil if
// that comes to lie behind the eye.
func about(m css.Matrix4, x, y float64) *Turn {
	return facing(css.Move4(-x, -y, 0).Mul(m).Mul(css.Move4(x, y, 0)), 0, 0)
}

// sortDepth has the layers in b that are farther away painted first, if b
// keeps them in space.
func (b *Box) sortDepth() {
	if st := b.Style; st == nil || st.Space == nil || !st.Space.Deep || flattens(st) {
		return
	}
	slices.SortStableFunc(b.Layers, func(a, c Layer) int {
		if a.top != c.top {
			return cmp.Compare(a.top, c.top)
		}
		if d := a.Box.depth - c.Box.depth; d < -0.01 || d > 0.01 {
			return cmp.Compare(a.Box.depth, c.Box.depth)
		}
		return cmp.Compare(a.Z, c.Z)
	})
}
