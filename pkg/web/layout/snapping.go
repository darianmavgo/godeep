package layout

import (
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/snap"
)

// Snapper is a box that scrolls and has scroll-snap-type, with what in it can
// be snapped to. Box is nil for the window.
type Snapper struct {
	Box   *Box
	Style *css.Style
	Areas []snap.Area

	at map[*dom.Node]int
}

// ScrollEdges are the lengths of four, scroll-padding or scroll-margin of a box
// of st, in pixels. w and h are what percentages are of.
func ScrollEdges(st *css.Style, four *[4]css.Length, w, h float64) (px [4]float64) {
	for i, l := range four {
		px[i], _ = css.Resolve(l, st.FontSize, [2]float64{h, w}[i%2])
	}
	return px
}

// Shows is the part of what is in s that shows, less its scroll-padding, from
// the corner of its box. w and h are the size of the window.
func (s *Snapper) Shows(w, h float64) snap.Rect {
	r := snap.Rect{0, 0, w, h}
	if b := s.Box; b != nil {
		r = snap.Rect{b.BorderW[3], b.BorderW[0], b.W - b.BorderW[1], b.H - b.BorderW[2]}
	}
	pad := ScrollEdges(s.Style, &s.Style.ScrollPad, r[2]-r[0], r[3]-r[1])
	for i := range pad {
		pad[i] = max(0, pad[i])
	}
	return snap.Rect{r[0] + pad[3], r[1] + pad[0], r[2] - pad[1], r[3] - pad[2]}
}

// inPort is where something is that a scroll moves.
type inPort struct {
	of    *Snapper // nil if that doesn't snap
	turns []*Box   // between it and that
	area  int      // the area it is in, -1 for none
}

// Snappers finds what snaps below root. Each area belongs to the innermost box
// that scrolls it.
func Snappers(root *Box) (all []*Snapper) {
	top := inPort{area: -1}
	var walk func(b *Box, in, abs, fixed inPort)
	walk = func(b *Box, in, abs, fixed inPort) {
		if b == nil {
			return
		}
		if st := b.Style; st != nil && !b.Anon && b.Node != nil {
			switch st.Position {
			case "absolute":
				in = abs
			case "fixed":
				in = fixed
			}
			if b.Node.Tag == "html" && st.SnapType.Axis != "" && in.of == nil && len(all) == 0 {
				all = append(all, &Snapper{Style: st, at: map[*dom.Node]int{}})
				in.of, abs.of = all[0], all[0]
			}
			if b.Turn != nil {
				in.turns = append(slices.Clip(in.turns), b)
			}
			if in.of != nil && st.SnapAlign != [2]snap.Align{} {
				in.area = in.of.add(b, &in)
			}
			if b.scrollport() {
				in = inPort{area: -1}
				if st.SnapType.Axis != "" {
					in.of = &Snapper{Box: b, Style: st, at: map[*dom.Node]int{}}
					all = append(all, in.of)
				}
			}
			if holdsAbsolute(st) {
				abs = in
			}
			if holdsFixed(st) {
				fixed = in
			}
		}
		for i := range b.Lines {
			for j := range b.Lines[i].Runs {
				walk(b.Lines[i].Runs[j].Box, in, abs, fixed)
			}
		}
		for _, c := range b.Children {
			walk(c, in, abs, fixed)
		}
	}
	walk(root, top, top, top)
	return all
}

// add makes b an area of s and returns its number.
func (s *Snapper) add(b *Box, in *inPort) int {
	st := b.Style
	x, y, w, h := b.X, b.Y, b.W, b.H
	for _, t := range slices.Backward(in.turns) {
		x, y, w, h = t.Turn.Around(t, x, y, w, h)
	}
	if c := s.Box; c != nil {
		x, y = x-c.X+c.Scrolled[0], y-c.Y+c.Scrolled[1]
	}
	m := ScrollEdges(st, &st.ScrollMargin, 0, 0)
	r := snap.Rect{x - m[3], y - m[0], x + w + m[1], y + h + m[2]}
	if i, again := s.at[b.Node]; again { // a part of it in the next column
		q := &s.Areas[i].Rect
		*q = snap.Rect{min(q[0], r[0]), min(q[1], r[1]), max(q[2], r[2]), max(q[3], r[3])}
		return i
	}
	a := snap.Area{Node: b.Node, Rect: r, Align: [2]snap.Align{st.SnapAlign[1], st.SnapAlign[0]}, Stop: st.SnapStop, In: in.area}
	// What is larger than the container goes by its own direction.
	left := s.Style.RTL
	if s.Box != nil && r[2]-r[0] > s.Box.W {
		left = st.RTL
	}
	if left {
		switch a.Align[0] {
		case snap.Start:
			a.Align[0] = snap.End
		case snap.End:
			a.Align[0] = snap.Start
		}
	}
	s.Areas = append(s.Areas, a)
	s.at[b.Node] = len(s.Areas) - 1
	return len(s.Areas) - 1
}

// First is a box that scrolls, nil for the window, and the first in it that has
// scroll-initial-target.
type First struct{ In, Of *Box }

// Firsts finds what is to be scrolled to at first below root, the innermost
// boxes before those that they are in.
func Firsts(root *Box) (all []First) {
	var walk func(b *Box) *Box
	walk = func(b *Box) (of *Box) {
		if b == nil {
			return nil
		}
		take := func(c *Box) {
			if f := walk(c); of == nil {
				of = f
			}
		}
		for i := range b.Lines {
			for j := range b.Lines[i].Runs {
				take(b.Lines[i].Runs[j].Box)
			}
		}
		for _, c := range b.Children {
			take(c)
		}
		if b.Style == nil || b.Anon || b.Node == nil {
			return of
		}
		if of != nil && b.scrollport() {
			all = append(all, First{b, of})
		}
		if b.Style.ScrollFirst {
			of = b
		}
		return of
	}
	if of := walk(root); of != nil {
		all = append(all, First{nil, of})
	}
	return all
}
