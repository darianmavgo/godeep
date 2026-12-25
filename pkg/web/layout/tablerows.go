package layout

import "godeep/pkg/web/css"

// How the height that a table, a group of rows or a cell in several rows has
// over goes to the rows: the way of Chromium (table_layout_utils.cc), as no
// standard says.

// rowAsk is what a row says of its height.
type rowAsk struct {
	given   bool    // it, or a cell in only that row, has a height
	percent float64 // 0 if none
	spanned bool    // a cell begins in it that is in the next as well
}

// rowAsks are what the rows say.
func (t *table) rowAsks() []rowAsk {
	asks := make([]rowAsk, len(t.rows))
	note := func(a *rowAsk, l css.Length) {
		if l.Unit == css.UnitPercent {
			a.given, a.percent = true, max(a.percent, l.Value)
		} else if l.Unit != css.UnitAuto {
			a.given = true
		}
	}
	for r := range t.rows {
		note(&asks[r], t.rows[r].st.Height)
	}
	for _, c := range t.cells {
		if c.rowSpan > 1 {
			asks[c.row].spanned = true
		} else {
			note(&asks[c.row], c.st.Height)
		}
	}
	for _, g := range t.groups {
		left := 100.0
		for r := g.from; r < g.to; r++ {
			asks[r].percent = min(left, asks[r].percent)
			left -= asks[r].percent
		}
	}
	return asks
}

// shareAmong gives by to those of rows that which has, in proportion to of, or
// equally if that is all 0.
func shareAmong(rows []float64, which []int, by float64, of func(i int) float64) {
	sum := 0.0
	for _, i := range which {
		sum += of(i)
	}
	parts := make([]float64, len(which))
	for k, i := range which {
		if sum > 0 {
			parts[k] = by * of(i) / sum
		} else {
			parts[k] = by / float64(len(which))
		}
	}
	for k, i := range which {
		rows[i] += parts[k]
	}
}

// growRows gives rows by more height (DistributeExcessBlockSizeToRows). whole is
// what percentages are of, less than 0 if that isn't known, and spanning says
// that it is for a cell that is in all of them.
func growRows(rows []float64, asks []rowAsk, by, whole float64, spanning bool) {
	if by <= 0 || len(rows) == 0 {
		return
	}
	own := func(i int) float64 { return rows[i] }
	same := func(int) float64 { return 0 }
	lack := func(i int) float64 { return max(0, asks[i].percent*whole/100-rows[i]) }
	var spanned, short, free, empty, freeEmpty, full []int
	lacks := 0.0
	for i := range rows {
		a := asks[i]
		if spanning && i > 0 && a.spanned {
			spanned = append(spanned, i)
		}
		none := rows[i] == 0
		if whole >= 0 && a.percent > 0 && lack(i) > 0 {
			short, lacks, none = append(short, i), lacks+lack(i), false
		}
		given := a.given && (a.percent == 0 || whole >= 0)
		switch {
		case none:
			if empty = append(empty, i); !given {
				freeEmpty = append(freeEmpty, i)
			}
		default:
			if full = append(full, i); !given {
				free = append(free, i)
			}
		}
	}
	if len(short) > 0 {
		now := min(lacks, by)
		shareAmong(rows, short, now, lack)
		if by -= now; by <= 0 {
			return
		}
	}
	switch {
	case len(spanned) > 0:
		shareAmong(rows, spanned, by, same)
	case len(free) > 0:
		shareAmong(rows, free, by, own)
	case spanning && len(empty) == len(rows):
		rows[len(rows)-1] += by
	case !spanning && len(freeEmpty) > 0:
		shareAmong(rows, freeEmpty, by, same)
	case !spanning && len(empty) > 0:
		shareAmong(rows, empty, by, same)
	default:
		shareAmong(rows, full, by, own)
	}
}

// growGroups gives the groups by more height, and so their rows
// (DistributeTableBlockSizeToSections). tall is how high a group is, room what
// all may take, and give adds to a group without rows.
func (t *table) growGroups(rows []float64, asks []rowAsk, by, room float64, tall func(g int) float64, give func(g int, by float64)) {
	n := len(t.groups)
	was, now := make([]float64, n), make([]float64, n)
	var all, body [3][]int // automatic, fixed, in percent
	bodies := false
	lacks := 0.0
	lack := func(i int) float64 { return max(0, t.groups[i].st.Height.Value*room/100-was[i]) }
	for i, g := range t.groups {
		was[i] = tall(i)
		now[i] = was[i]
		kind := 1
		switch g.st.Height.Unit {
		case css.UnitAuto:
			kind = 0
		case css.UnitPercent:
			kind = 2
			lacks += lack(i)
		}
		all[kind] = append(all[kind], i)
		if g.st.Display == "table-row-group" {
			bodies = true
			body[kind] = append(body[kind], i)
		}
	}
	if lacks > 0 {
		part := min(lacks, by)
		shareAmong(now, all[2], part, lack)
		by -= part
	}
	if bodies {
		all = body
	}
	if by > 0 {
		for _, l := range all {
			if len(l) > 0 {
				shareAmong(now, l, by, func(i int) float64 { return now[i] })
				break
			}
		}
	}
	for i, g := range t.groups {
		if more := now[i] - was[i]; more <= 0 {
			continue
		} else if g.from == g.to {
			give(i, more)
		} else {
			growRows(rows[g.from:g.to], asks[g.from:g.to], more, now[i], false)
		}
	}
}
