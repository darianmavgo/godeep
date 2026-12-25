package layout

import (
	"math"

	"godeep/pkg/web/css"
)

// How rows get more height than their cells need, from a cell of several rows, a group of
// rows or the table (Chromium's table_layout_utils.cc: DistributeExcessBlockSizeToRows and
// DistributeTableBlockSizeToSections).

// rowSize is what that depends on.
type rowSize struct {
	h       float64
	percent float64 // of the group's height; 0 if it asks for none
	fixed   bool    // it or a cell in it has a height of its own
	spans   bool    // a cell of several rows begins in it
}

func percentOf(l css.Length) float64 {
	if l.Unit == css.UnitPercent {
		return l.Value
	}
	return 0
}

// growRows makes rows and the gaps between them as high as want. of is what percentages
// are of, or less than 0 if that isn't known. spanned: it is for a cell of all of them.
func growRows(rows []*rowSize, want, gap, of float64, spanned bool) {
	if len(rows) == 0 {
		return
	}
	var spans, short, freeFull, empty, full, freeEmpty []*rowSize
	total, lacks, freeSum := 0.0, 0.0, 0.0
	lack := func(r *rowSize) float64 { return max(0, r.percent*of/100-r.h) }
	for i, r := range rows {
		total += r.h
		if spanned && i > 0 && r.spans {
			spans = append(spans, r)
		}
		none := r.h == 0
		if r.percent != 0 && of >= 0 && lack(r) > 0 {
			short, none = append(short, r), false
			lacks += lack(r)
		}
		fixed := r.fixed && (r.percent == 0 || of >= 0)
		switch {
		case none:
			if empty = append(empty, r); !fixed {
				freeEmpty = append(freeEmpty, r)
			}
		default:
			if full = append(full, r); !fixed {
				freeFull = append(freeFull, r)
				freeSum += r.h
			}
		}
	}
	more := want - gap*float64(len(rows)-1) - total
	if more <= 0 {
		return
	}
	if len(short) > 0 { // up to their percentage
		give := min(lacks, more)
		add := make([]float64, len(short))
		for i, r := range short {
			add[i] = give * lack(r) / lacks
		}
		for i, r := range short {
			r.h += add[i]
		}
		total += give
		if more -= give; more <= 0 {
			return
		}
	}
	inProportion := func(l []*rowSize, sum float64) {
		for _, r := range l {
			r.h += more * r.h / sum
		}
	}
	evenly := func(l []*rowSize) {
		for _, r := range l {
			r.h += more / float64(len(l))
		}
	}
	switch {
	case len(spans) > 0:
		evenly(spans)
	case len(freeFull) > 0 && freeSum > 0:
		inProportion(freeFull, freeSum)
	case len(empty) > 0 && spanned && len(empty) == len(rows):
		empty[len(empty)-1].h += more
	case len(empty) > 0 && !spanned && len(freeEmpty) > 0:
		evenly(freeEmpty)
	case len(empty) > 0 && !spanned:
		evenly(empty)
	case total > 0:
		inProportion(full, total)
	}
}

// rowSection is a group of rows, or rows in none that follow each other.
type rowSection struct {
	from, to int
	h        float64
	percent  float64
	fixed    bool
	body     bool
	grown    bool
}

func (t *table) sections(rows []*rowSize) (l []*rowSection) {
	add := func(s *rowSection) {
		if s.to == s.from {
			return
		}
		for _, r := range rows[s.from:s.to] {
			s.h += r.h
		}
		s.h += t.gapY * float64(s.to-s.from-1)
		l = append(l, s)
	}
	at := 0
	for _, g := range t.groups {
		add(&rowSection{from: at, to: g.from, body: true})
		h := g.st.Height
		add(&rowSection{from: g.from, to: g.to, percent: percentOf(h), body: g.st.Display == "table-row-group",
			fixed: h.Unit != css.UnitAuto && h.Unit != css.UnitPercent})
		at = g.to
	}
	add(&rowSection{from: at, to: len(rows), body: true})
	return l
}

// growTable makes the rows of a table fill the height want, which is without the space
// that is around and between the groups.
func (t *table) growTable(rows []*rowSize, sections []*rowSection, want float64) {
	least, asked := 0.0, 0.0
	share := func(s *rowSection) float64 { return max(s.h, s.percent*want/100) }
	for _, s := range sections {
		least += s.h
		asked += max(s.h, share(s))
	}
	if want <= least {
		return
	}
	if asked > least {
		give := min(asked, want) - least
		for _, s := range sections {
			if s.percent > 0 {
				s.h += give * (share(s) - s.h) / (asked - least)
				s.grown = true
			}
		}
		least += give
	}
	// Bodies before heads and feet, and those without a height of their own first.
	var to []*rowSection
	best := math.MaxInt
	for _, s := range sections {
		rank := 0
		switch {
		case s.percent > 0:
			rank = 2
		case s.fixed:
			rank = 1
		}
		if !s.body {
			rank += 3
		}
		if rank < best {
			best, to = rank, nil
		}
		if rank == best {
			to = append(to, s)
		}
	}
	if more := want - least; more > 1e-9 {
		sum := 0.0
		for _, s := range to {
			sum += s.h
		}
		for _, s := range to {
			if sum > 0 {
				s.h += more * s.h / sum
			} else {
				s.h += more / float64(len(to))
			}
			s.grown = true
		}
	}
	for _, s := range sections {
		if s.grown {
			growRows(rows[s.from:s.to], s.h, t.gapY, s.h, false)
		}
	}
}
