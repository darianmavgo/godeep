package layout

import (
	"math"

	"godeep/pkg/web/css"
)

// endless is how wide a table asks to be that has table-layout: fixed and a
// width in percent, so that it takes all the room there is.
const endless = 1e6

// fixedCol is a column of a table with table-layout: fixed. What is in its
// cells has no part in how wide it is.
type fixedCol struct {
	least, w float64 // what it asks for; w is as wide as the text if nothing is said
	set      bool    // w was given
	known    bool    // a cell or a <col> has said something
	share    float64 // of the room, from 0 to 1
	pad      float64 // the padding and borders that come on top of the share
}

// isFixed reports whether the first row alone says how wide the columns are.
func (t *table) isFixed() bool {
	return t.st.TableLayout == "fixed" && t.st.Width.Unit != css.UnitAuto
}

// fixedCols works out what the columns of a fixed table ask for, by its <col>s
// and by the cells of its first row.
func (t *table) fixedCols(e *engine, cbW float64) []fixedCol {
	cols := make([]fixedCol, len(t.cols))
	for i := range min(len(cols), len(t.given)) {
		g, c := &t.given[i], &cols[i]
		if g.width.Unit == css.UnitPercent {
			c.share = g.width.Value / 100
		} else if w, ok := css.Resolve(g.width, g.font, 0); ok && g.width.Unit != css.UnitAuto && !g.width.OfRoom() {
			c.w, c.set, c.known = max(0, w), true, true
		}
	}
	for _, span := range [2]bool{false, true} { // cells for one column come first
		for _, cell := range t.cells {
			if cell.row > 0 || cell.colSpan > 1 != span {
				continue
			}
			st := cell.st
			pad := resolveSides(st.Padding, st.FontSize, cbW)
			bw := st.BorderWidth
			if t.collapse {
				bw = cell.border
			}
			around := pad[1] + pad[3] + bw[1] + bw[3]
			ask := fixedCol{known: true}
			switch w, ok := css.Resolve(st.Width, st.FontSize, 0); {
			case st.Width.Unit == css.UnitPercent:
				ask.share = st.Width.Value / 100
				if st.BoxSizing != "border-box" {
					ask.pad = around
				}
				ask.w = around
			case ok && st.Width.Unit != css.UnitAuto && !st.Width.OfRoom():
				if ask.w, ask.set = max(w, 0), true; st.BoxSizing != "border-box" {
					ask.w += around
				} else {
					ask.w = max(ask.w, around)
				}
			}
			if !ask.set {
				ask.w = max(ask.w, e.intrinsicBorderBoxWidth(cell.node, cbW))
			}
			in := cols[cell.col : cell.col+cell.colSpan]
			if !span {
				c := &in[0]
				if c.set {
					continue
				}
				c.known, c.w, c.set = true, max(c.w, ask.w), ask.set
				if ask.share > c.share {
					c.share, c.pad = ask.share, ask.pad
				}
				continue
			}
			n := float64(len(in))
			w := max(0, ask.w-t.gapX*(n-1)) / n
			for i := range in {
				c := &in[i]
				if !c.known {
					c.known, c.w, c.set = true, w, ask.set
				}
				if c.share == 0 && !c.set {
					c.share = ask.share / n
				}
			}
		}
	}
	all := 0.0
	for _, c := range cols {
		all += c.share
	}
	if all > 1 {
		for i := range cols {
			cols[i].share /= all
		}
	}
	return cols
}

// fixedAsk is how wide the columns are at least, and at most.
func fixedAsk(cols []fixedCol) (least, most float64) {
	shares, others, whole := 0.0, 0.0, 0.0
	for _, c := range cols {
		if c.set && c.share == 0 {
			least += c.w
		}
		most += c.w
		if shares += c.share; c.share > 0 {
			whole = max(whole, (c.w-c.pad)/c.share)
		} else {
			others += c.w
		}
	}
	if shares > 0 && others > 0 {
		if whole = max(whole, others/max(1-shares, 1/endless)); whole > endless {
			whole = endless
		}
	}
	return least, max(least, most, whole)
}

// fixedWidths shares room among the columns of a fixed table: first those with
// a width, then those in percent, and the rest have what is left.
func (t *table) fixedWidths(room float64) []float64 {
	out := make([]float64, len(t.fixed))
	part := func(c fixedCol) float64 { // of the room, for a column in percent
		return max(0, c.share*room+c.pad)
	}
	sized := func(c fixedCol) bool { return c.share == 0 && c.set && c.w > 0 }
	none := func(c fixedCol) bool { return c.share == 0 && c.set && c.w == 0 }
	parts, widths, autos, nones := 0.0, 0.0, 0, 0
	for _, c := range t.fixed {
		switch {
		case c.share > 0:
			parts += part(c)
		case sized(c):
			widths += c.w
		case none(c):
			nones++
		default:
			autos++
		}
	}
	used, last := 0.0, -1
	put := func(i int, w float64) {
		w = math.Floor(w*64) / 64
		out[i] = w
		used, last = used+w, i
	}
	if widths > 0 {
		scale, rest := 1.0, max(0, room-parts)
		if widths < rest && autos == 0 || widths > room {
			scale = rest / widths
		}
		for i, c := range t.fixed {
			if sized(c) {
				put(i, scale*c.w)
			}
		}
		if used >= room {
			return out
		}
	}
	if parts > 0 {
		scale, rest := 1.0, room-used
		if parts < rest && autos == 0 || parts > rest {
			scale = rest / parts
		}
		for i, c := range t.fixed {
			if c.share > 0 {
				put(i, scale*part(c))
			}
		}
	}
	// Columns 0 wide only grow if all of them are.
	rest, takers := room-used, autos
	if nones == len(t.fixed) {
		takers = nones
	}
	for i, c := range t.fixed {
		if c.share == 0 && !sized(c) && (!none(c) || nones == len(t.fixed)) {
			put(i, rest/float64(takers))
		}
	}
	if last >= 0 {
		out[last] += room - used
	}
	return out
}
