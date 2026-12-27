package layout

import (
	"math"

	"godeep/pkg/web/css"
)

// Text in columns is laid out as one long column, which is then cut between
// lines and between what can't be cut, so that the columns are as even as
// they can be.

func inColumns(st *css.Style) bool {
	if st.ColumnCount == 0 && st.ColumnWidth == 0 {
		return false
	}
	switch st.Display {
	case "block", "inline-block", "list-item", "table-cell", "table-caption":
		return true
	}
	return false
}

func columnGap(st *css.Style, w float64) float64 {
	if st.HasColGap {
		return st.ColGap.In(w)
	}
	return st.FontSize
}

// columns puts segs in the columns of b and returns how high they are.
func (e *engine) columns(b *Box, segs []segment, st *css.Style, x, y, w, specH float64, heightSet bool) float64 {
	gap := columnGap(st, w)
	n := st.ColumnCount
	if st.ColumnWidth > 0 {
		fit := max(1, int((w+gap)/(st.ColumnWidth+gap)))
		if n == 0 || fit < n {
			n = fit
		}
	}
	colW := max(0, (w-gap*float64(n-1))/float64(n))
	cbH, limit := -1.0, math.Inf(1)
	if heightSet {
		cbH, limit = specH, max(specH, 1)
	}
	at := y
	b.Between = nil
	part := func(segs []segment) {
		if len(segs) == 0 {
			return
		}
		from := len(b.Children)
		h := e.flow(b, segs, st, x, at, colW, cbH, false, heightSet)
		for _, f := range e.floats {
			h = max(h, f.y+f.h-at)
		}
		e.floats = nil
		high, used := balance(b.Children[from:], at, h, n, colW+gap, limit)
		if rule := &st.ColumnRule; rule.Width > 0 {
			for i := 1; i < used; i++ {
				mid := x + float64(i)*(colW+gap) - gap/2
				b.Between = append(b.Between, Rule{X: mid - rule.Width/2 - b.X, Y: at - b.Y, W: rule.Width, H: high, Thick: rule.Width, Color: rule.Color})
			}
		}
		at += high
	}
	from := 0
	for i, seg := range segs {
		if seg.block == nil || !e.style(seg.block).ColumnSpan {
			continue
		}
		part(segs[from:i])
		from = i + 1
		at += e.flow(b, segs[i:i+1], st, x, at, w, cbH, false, heightSet)
	}
	last := len(b.Between)
	part(segs[from:])
	for i := last; i < len(b.Between); i++ {
		b.Between[i].H = 0
	}
	return at - y
}

// piece is something that stays together, from top to bottom in the long
// column. move takes it to its place.
type piece struct {
	top, bottom float64
	move        []func(dx, dy float64)
}

// cut is a box whose pieces, from the first to before the last, may go to
// several columns.
type cut struct {
	box      *Box
	from, to int
}

type cutter struct {
	all  []piece
	cuts []cut
}

// balance moves boxes, h high together from top on, to n columns that are
// step apart, and returns how high these are and how many there are.
func balance(boxes []*Box, top, h float64, n int, step, limit float64) (float64, int) {
	var c cutter
	for _, b := range boxes {
		c.add(b)
	}
	all := c.all
	if len(all) == 0 || n < 2 && h <= limit {
		return h, 1
	}
	// Columns that are high at most begin with the pieces starts. short is
	// what the first ones lack to hold one piece more.
	var starts []int
	fill := func(high float64) (short float64) {
		starts, short = append(starts[:0], 0), math.Inf(1)
		begin := min(top, all[0].top)
		for i, p := range all {
			if over := p.bottom - begin - high; over > 0.01 && i > starts[len(starts)-1] {
				short = min(short, over)
				starts, begin = append(starts, i), p.top
			}
		}
		return short
	}
	high := h / float64(n)
	for _, p := range all {
		high = max(high, p.bottom-p.top)
	}
	for {
		short := fill(high)
		if len(starts) <= n {
			break
		}
		high += short
	}
	if high > limit { // more columns, to the side
		fill(limit)
	}

	used := min(high, limit)
	col := make([]int, len(all))
	dy := make([]float64, len(starts))
	low := make([]float64, len(starts)) // where they end
	for i, from := range starts {
		to := len(all)
		if i+1 < len(starts) {
			to = starts[i+1]
		}
		if i > 0 { // a margin above it is gone
			dy[i] = top - all[from].top
		}
		for j := from; j < to; j++ {
			col[j] = i
			low[i] = max(low[i], all[j].bottom+dy[i])
			for _, move := range all[j].move {
				move(float64(i)*step, dy[i])
			}
		}
		used = max(used, low[i]-top)
	}
	for _, x := range c.cuts {
		b, first, last := x.box, col[x.from], col[x.to-1]
		y0, y1 := b.Y+dy[first], b.Y+b.H+dy[last]
		if last > first {
			y0 = min(y0, top)
		}
		for i := first; i < last; i++ {
			y1 = max(y1, low[i])
		}
		b.X += float64(first) * step
		b.W += float64(last-first) * step
		if b.base != 0 {
			b.base += dy[first]
		}
		b.Y, b.H = y0, y1-y0
	}
	return used, len(starts)
}

// whole reports whether a box goes to one column with all that is in it.
func whole(b *Box) bool {
	b.open()
	if b.Anon {
		return false
	}
	st := b.Style
	if st == nil || b.Image != nil || st.Unbroken || st.Overflow == "hidden" || outOfFlow(st) || floats(st) || inColumns(st) {
		return true
	}
	return st.Display != "block" && st.Display != "list-item" || len(b.Lines) == 0 && len(b.Children) == 0
}

func (c *cutter) add(b *Box) {
	if b == nil {
		return
	}
	shift := func(b *Box) func(dx, dy float64) {
		return func(dx, dy float64) { shiftBox(b, dx, dy) }
	}
	if whole(b) {
		if last := len(c.all) - 1; last >= 0 && b.Style != nil && outOfFlow(b.Style) {
			c.all[last].move = append(c.all[last].move, shift(b)) // it takes no room
			return
		}
		c.all = append(c.all, piece{b.Y, b.Y + b.H, []func(dx, dy float64){shift(b)}})
		return
	}
	from := len(c.all)
	// Neither the first line of a paragraph stands alone nor the last one.
	for i, n := 0, len(b.Lines); i < n; {
		to := i + 1
		if i == 0 {
			to = min(2, n)
		}
		if n-to < 2 {
			to = n
		}
		lines := b.Lines[i:to]
		end := &lines[len(lines)-1]
		c.all = append(c.all, piece{lines[0].Y, end.Y + end.H, []func(dx, dy float64){func(dx, dy float64) { shiftLines(lines, dx, dy) }}})
		i = to
	}
	var marker *Box
	for _, x := range b.Children {
		if x != nil && x.Node != nil && x.Node.Tag == "::marker" {
			marker = x
			continue
		}
		c.add(x)
	}
	if len(c.all) == from {
		c.all = append(c.all, piece{b.Y, b.Y + b.H, []func(dx, dy float64){shift(b)}})
		return
	}
	if marker != nil {
		c.all[from].move = append(c.all[from].move, shift(marker))
	}
	// Its borders and padding stay with what is next to them.
	first, last := &c.all[from], &c.all[len(c.all)-1]
	first.top, last.bottom = min(first.top, b.Y), max(last.bottom, b.Y+b.H)
	c.cuts = append(c.cuts, cut{b, from, len(c.all)})
}
