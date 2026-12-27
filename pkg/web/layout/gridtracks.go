package layout

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// trackSize is one end of the range a grid track may have.
type trackSize int

const (
	sizeFixed trackSize = iota
	sizeMinContent
	sizeMaxContent
	sizeAuto
	sizeFlex // only as a largest size
)

// gridTrack is a column or a row of a grid as its template asks for it.
type gridTrack struct {
	minKind, maxKind trackSize
	min, max         float64 // of sizeFixed
	fr               float64 // of sizeFlex
	fit              float64 // of fit-content(), 0 if it isn't one
	autoFit          bool    // goes away if nothing is in it
}

var autoTrack = gridTrack{minKind: sizeAuto, maxKind: sizeAuto}

// parseGridTracks reads grid-template-columns or -rows. room is what the
// tracks are to share, or less than 0 if that isn't known yet.
func parseGridTracks(tmpl string, room, gap, font float64) []gridTrack {
	out, _ := parseGridTemplate(tmpl, room, gap, font)
	return out
}

// parseGridTemplate also finds the lines with names.
func parseGridTemplate(tmpl string, room, gap, font float64) ([]gridTrack, []lineName) {
	if s := strings.ToLower(strings.TrimSpace(tmpl)); s == "" || s == "none" {
		return nil, nil
	}
	var out []gridTrack
	var names, named []lineName // named are those that auto-fill repeats
	before := -1                // how many of names come before those
	var repeated []gridTrack    // what auto-fill repeats
	at, fit := 0, false
	for _, tok := range splitGridTracks(tmpl) {
		if more, ok := namesIn(tok, len(out)); ok {
			names = append(names, more...)
			continue
		}
		low := strings.ToLower(strings.TrimSpace(tok))
		if strings.HasPrefix(low, "repeat(") && strings.HasSuffix(low, ")") {
			count, list, ok := splitMinMaxArgs(strings.TrimSpace(tok)[len("repeat(") : len(low)-1])
			if !ok {
				continue
			}
			count = strings.ToLower(count)
			var tracks []gridTrack
			var inside []lineName
			for _, t := range splitGridTracks(list) {
				if more, ok := namesIn(t, len(tracks)); ok {
					inside = append(inside, more...)
					continue
				}
				tracks = append(tracks, parseGridTrack(t, room, font))
			}
			if count == "auto-fill" || count == "auto-fit" {
				repeated, at, fit = tracks, len(out), count == "auto-fit"
				named, before = inside, len(names)
				continue
			}
			for range repeatCount(count) {
				for _, n := range inside {
					names = append(names, lineName{n.name, len(out) + n.at})
				}
				out = append(out, tracks...)
			}
			continue
		}
		out = append(out, parseGridTrack(low, room, font))
	}
	if len(repeated) == 0 {
		return out, names
	}
	// As many times as fits, but at least once.
	size := func(ts []gridTrack) (w float64) {
		for _, t := range ts {
			switch {
			case t.maxKind == sizeFixed:
				w += max(t.max, t.min)
			case t.minKind == sizeFixed:
				w += t.min
			}
			w += gap
		}
		return w
	}
	times := 1
	if one := size(repeated); room > 0 && one > 0 {
		times = min(max(1, int((room+gap-size(out)+0.01)/one)), 1000)
	}
	for i := range repeated {
		repeated[i].autoFit = fit
	}
	for i := range names[before:] {
		names[before+i].at += times * len(repeated)
	}
	for i := range times {
		for _, n := range named {
			names = append(names, lineName{n.name, at + i*len(repeated) + n.at})
		}
	}
	return slices.Insert(out, at, slices.Repeat(repeated, times)...), names
}

func parseGridTrack(s string, room, font float64) gridTrack {
	s = strings.ToLower(strings.TrimSpace(s))
	if inner, ok := strings.CutPrefix(s, "minmax("); ok {
		if lo, hi, ok := splitMinMaxArgs(strings.TrimSuffix(inner, ")")); ok {
			a, b := parseGridTrack(lo, room, font), parseGridTrack(hi, room, font)
			t := gridTrack{minKind: a.minKind, min: a.min, maxKind: b.maxKind, max: b.max, fr: b.fr}
			if t.maxKind == sizeFixed && t.minKind == sizeFixed {
				t.max = max(t.max, t.min)
			}
			return t
		}
	}
	if inner, ok := strings.CutPrefix(s, "fit-content("); ok {
		t := autoTrack
		if v, ok := gridLength(strings.TrimSuffix(inner, ")"), room, font); ok {
			t.fit = max(v, 0.01)
		}
		return t
	}
	switch s {
	case "min-content":
		return gridTrack{minKind: sizeMinContent, maxKind: sizeMinContent}
	case "max-content":
		return gridTrack{minKind: sizeMaxContent, maxKind: sizeMaxContent}
	}
	if f, ok := strings.CutSuffix(s, "fr"); ok {
		if v, err := strconv.ParseFloat(f, 64); err == nil && v >= 0 {
			return gridTrack{minKind: sizeAuto, maxKind: sizeFlex, fr: v}
		}
	}
	if v, ok := gridLength(s, room, font); ok {
		return gridTrack{min: v, max: v}
	}
	return autoTrack
}

// gridLength is a length in a template. A share of room that isn't known has
// none.
func gridLength(s string, room, font float64) (float64, bool) {
	if strings.Contains(s, "%") && room < 0 {
		return 0, false
	}
	if l, ok := css.ParseLength(s); ok && l.Unit != css.UnitAuto {
		if v, ok := css.Resolve(l, font, max(room, 0)); ok {
			return max(v, 0), true
		}
	}
	return 0, false
}

// gridShare is what one item asks of the tracks it is in, with its margins.
type gridShare struct {
	start, span int
	auto        float64 // the least an auto track gives it
	min, max    float64 // with every line ended that can be, and with none
	soft        bool    // auto is for its content, which gets no more than tracks may have
}

// gridRoom says how much there is for the tracks.
type gridRoom struct {
	size    float64 // less than 0: as much as they ask for
	least   bool    // with size < 0, as little as they can do with
	stretch bool    // auto tracks share what is left
}

// shareSpans makes tracks large enough for items that are all in as many of
// them (CSS Grid 12.5, step 3). base and limit are what the tracks have and
// want to have so far, those that aren't bound any size.
func shareSpans(tracks []gridTrack, items []gridShare, gap float64, base, limit []float64, bound []bool) {
	n := len(tracks)
	content := func(k trackSize) bool { return k != sizeFixed && k != sizeFlex }
	// grow adds to the sizes what the items lack in all of their tracks. Of
	// those that takes chooses, each gets the same until it is as large as
	// upTo says, and only then the ones that beyond chooses get more.
	wanted := false // the sizes are those that tracks want to have
	grow := func(size func(i int) float64, need func(s gridShare) float64, takes, beyond func(t gridTrack) bool,
		upTo func(i int) (float64, bool), add func(i int, by float64)) {
		planned := make([]float64, n)
		for _, s := range items {
			lack := need(s) - gap*float64(s.span-1)
			var open []int
			for i := s.start; i < s.start+s.span; i++ {
				lack -= size(i)
				if takes(tracks[i]) {
					open = append(open, i)
				}
			}
			if lack <= 0 || len(open) == 0 {
				continue
			}
			all := slices.Clone(open)
			got := make(map[int]float64, len(open))
			for lack > 0.0001 && len(open) > 0 {
				step := lack / float64(len(open))
				for _, i := range open {
					if to, ok := upTo(i); ok {
						step = min(step, max(to-size(i)-got[i], 0))
					}
				}
				for _, i := range open {
					got[i] += step
					lack -= step
				}
				open = slices.DeleteFunc(open, func(i int) bool {
					to, ok := upTo(i)
					return ok && size(i)+got[i] >= to-0.0001
				})
			}
			if lack > 0.0001 {
				more := slices.DeleteFunc(slices.Clone(all), func(i int) bool { return !beyond(tracks[i]) })
				if len(more) == 0 && !wanted {
					more = all
				}
				for _, i := range more {
					got[i] += lack / float64(len(more))
				}
			}
			for i, v := range got {
				planned[i] = max(planned[i], v)
			}
		}
		for i, v := range planned {
			if v > 0 {
				add(i, v)
			}
		}
	}
	least := func(need func(s gridShare) float64, takes, beyond func(t gridTrack) bool) {
		grow(func(i int) float64 { return base[i] }, need, takes, beyond,
			func(i int) (float64, bool) { return limit[i], bound[i] },
			func(i int, by float64) { base[i] += by })
	}
	byContent := func(t gridTrack) bool { return content(t.maxKind) }
	least(func(s gridShare) float64 {
		most := gap * float64(s.span-1)
		for _, t := range tracks[s.start : s.start+s.span] {
			if !s.soft || t.maxKind != sizeFixed && t.fit <= 0 {
				return s.auto
			}
			most += cmp.Or(t.fit, t.max)
		}
		return min(s.auto, most)
	}, func(t gridTrack) bool { return content(t.minKind) }, byContent)
	least(func(s gridShare) float64 { return s.min },
		func(t gridTrack) bool { return t.minKind == sizeMinContent || t.minKind == sizeMaxContent }, byContent)
	least(func(s gridShare) float64 { return s.max }, func(t gridTrack) bool { return t.minKind == sizeMaxContent },
		func(t gridTrack) bool { return content(t.maxKind) && t.maxKind != sizeMinContent })

	free := make([]bool, n) // bound just now, and still for more
	want := func(i int) float64 {
		if bound[i] {
			return max(limit[i], base[i])
		}
		return base[i]
	}
	most := func(need func(s gridShare) float64, takes func(t gridTrack) bool) {
		grow(want, need, takes, func(t gridTrack) bool { return takes(t) && t.fit <= 0 },
			func(i int) (float64, bool) {
				if t := tracks[i]; t.fit > 0 && free[i] {
					return max(t.fit, want(i)), true
				}
				return want(i), bound[i] && !free[i]
			},
			func(i int, by float64) {
				limit[i] = want(i) + by
				free[i] = free[i] || !bound[i]
				bound[i] = true
			})
	}
	wanted = true
	most(func(s gridShare) float64 { return s.min }, byContent)
	for _, s := range items { // what has its size without more is bound too
		for i := s.start; i < s.start+s.span; i++ {
			if byContent(tracks[i]) && !bound[i] {
				limit[i], bound[i], free[i] = base[i], true, true
			}
		}
	}
	most(func(s gridShare) float64 { return s.max }, func(t gridTrack) bool { return content(t.maxKind) && t.maxKind != sizeMinContent })
}

// sizeGridTracks is CSS Grid's track sizing. gaps between the tracks aren't in
// the sizes. Tracks that collapse come out as -1.
func sizeGridTracks(tracks []gridTrack, items []gridShare, gap float64, room gridRoom) []float64 {
	n := len(tracks)
	base, limit := make([]float64, n), make([]float64, n)
	gone, bound := make([]bool, n), make([]bool, n) // bound: limit counts, else it is still open
	count := n
	for i, t := range tracks {
		if t.minKind == sizeFixed {
			base[i] = t.min
		}
		if t.maxKind == sizeFixed {
			limit[i], bound[i] = t.max, true
		}
		if t.autoFit && !slices.ContainsFunc(items, func(s gridShare) bool { return s.start <= i && i < s.start+s.span }) {
			gone[i], base[i], limit[i] = true, 0, 0
			count--
		}
	}
	least := func(t gridTrack, s gridShare) float64 {
		switch {
		case t.minKind == sizeMinContent:
			return s.min
		case t.minKind == sizeMaxContent:
			return s.max
		case t.maxKind == sizeFixed && s.soft:
			return min(s.auto, max(t.max, 0))
		case t.fit > 0:
			return min(s.auto, max(t.fit, s.min))
		}
		return s.auto
	}
	most := func(t gridTrack, s gridShare) float64 {
		switch {
		case t.maxKind == sizeMinContent:
			return s.min
		case t.fit > 0:
			return min(s.max, max(t.fit, s.auto))
		}
		return s.max
	}
	bySpan := slices.Clone(items)
	slices.SortStableFunc(bySpan, func(a, b gridShare) int { return a.span - b.span })
	bySpan = slices.DeleteFunc(bySpan, func(s gridShare) bool {
		return s.start < 0 || s.start+s.span > n || s.span < 1 || s.span > 1 &&
			slices.ContainsFunc(tracks[s.start:s.start+s.span], func(t gridTrack) bool { return t.maxKind == sizeFlex }) // an fr track gives such an item no least size
	})
	for _, s := range bySpan {
		if s.span == 1 {
			i := s.start
			if tracks[i].minKind != sizeFixed {
				base[i] = max(base[i], least(tracks[i], s))
			}
			if k := tracks[i].maxKind; k != sizeFixed && k != sizeFlex {
				limit[i], bound[i] = max(limit[i], most(tracks[i], s)), true
			}
		}
	}
	for from := 0; from < len(bySpan); {
		to := from
		for to < len(bySpan) && bySpan[to].span == bySpan[from].span {
			to++
		}
		if bySpan[from].span > 1 {
			shareSpans(tracks, bySpan[from:to], gap, base, limit, bound)
		}
		from = to
	}
	gaps := gap * float64(max(count-1, 0))
	left := room.size - gaps
	frs := 0.0
	for i, t := range tracks {
		limit[i] = max(limit[i], base[i])
		if !gone[i] && t.maxKind == sizeFlex {
			frs += t.fr
		}
		left -= base[i]
	}
	switch {
	case room.size < 0 && room.least:
		return collapsed(base, gone)
	case room.size < 0:
		one := 0.0 // the size of 1fr that every item in such a track fits in
		for _, s := range items {
			if s.start < 0 || s.start+s.span > n {
				continue
			}
			f, need := 0.0, s.max-gap*float64(s.span-1)
			for i := s.start; i < s.start+s.span; i++ {
				if tracks[i].maxKind == sizeFlex {
					f += tracks[i].fr
				} else {
					need -= limit[i]
				}
			}
			if f > 0 {
				one = max(one, need/max(f, 1))
			}
		}
		for i, t := range tracks {
			if t.maxKind == sizeFlex {
				limit[i] = max(base[i], one*t.fr)
			}
		}
		return collapsed(limit, gone)
	}
	// Tracks grow alike until each is as large as it wants to be.
	for left > 0.001 {
		var open []int
		for i, t := range tracks {
			if t.maxKind != sizeFlex && limit[i] > base[i]+0.001 {
				open = append(open, i)
			}
		}
		if len(open) == 0 {
			break
		}
		step := left / float64(len(open))
		for _, i := range open {
			step = min(step, limit[i]-base[i])
		}
		for _, i := range open {
			base[i] += step
			left -= step
		}
	}
	if frs > 0 {
		for i, t := range tracks { // what the fr tracks share
			if t.maxKind == sizeFlex {
				left += base[i]
			}
		}
		held := make([]bool, n) // needs more than its part
		for again := true; again; {
			again = false
			one := max(left, 0) / max(frs, 1)
			for i, t := range tracks {
				if t.maxKind == sizeFlex && !gone[i] && !held[i] && base[i] > one*t.fr+0.001 {
					held[i], again = true, true
					frs -= t.fr
					left -= base[i]
				}
			}
			if !again {
				for i, t := range tracks {
					if t.maxKind == sizeFlex && !held[i] && !gone[i] {
						base[i] = one * t.fr
					}
				}
			}
		}
		return collapsed(base, gone)
	}
	if room.stretch && left > 0 {
		var autos []int
		for i, t := range tracks {
			if t.maxKind == sizeAuto && t.fit == 0 && !gone[i] {
				autos = append(autos, i)
			}
		}
		for _, i := range autos {
			base[i] += left / float64(len(autos))
		}
	}
	return collapsed(base, gone)
}

func collapsed(sizes []float64, gone []bool) []float64 {
	for i := range sizes {
		if gone[i] {
			sizes[i] = -1
		}
	}
	return sizes
}

// placeGridTracks says where each track begins, and gives those that
// collapsed no size.
func placeGridTracks(sizes []float64, at, room, gap float64, how string) []float64 {
	used, count := 0.0, 0
	for _, w := range sizes {
		if w >= 0 {
			used += w
			count++
		}
	}
	free := room - used - gap*float64(max(count-1, 0))
	how = aligned(how, free)
	switch {
	case how == "center":
		at += free / 2
	case how == "flex-end":
		at += free
	case free <= 0 || count == 0:
	case how == "space-between" && count > 1:
		gap += free / float64(count-1)
	case how == "space-around":
		at += free / float64(count) / 2
		gap += free / float64(count)
	case how == "space-evenly":
		at += free / float64(count+1)
		gap += free / float64(count+1)
	}
	out := make([]float64, len(sizes))
	for i, w := range sizes {
		out[i] = at
		if w < 0 {
			sizes[i] = 0
			continue
		}
		at += w + gap
	}
	return out
}

// spanOf is from the start of the first track an item is in to the end of the
// last one.
func spanOf(at, sizes []float64, start, span int) float64 {
	last := start + span - 1
	return max(0, at[last]+sizes[last]-at[start])
}

// gridPlaced is an item of a grid and the cells it is in.
type gridPlaced struct {
	node              *dom.Node
	st                *css.Style
	rowStart, rowSpan int
	colStart, colSpan int
	box               *Box
}

// gridItems are the children of n that take part in its grid. Those out of the
// flow are added to abs.
func (e *engine) gridItems(n *dom.Node, abs *[]*dom.Node) []*dom.Node {
	var items []*dom.Node
	ordered := false
	var collect func(parent *dom.Node)
	collect = func(parent *dom.Node) {
		for _, c := range e.flexKids(parent) {
			if c.Type == dom.TypeText {
				items = append(items, c)
			}
			if c.Type != dom.TypeElement {
				continue
			}
			switch cst := e.style(c); {
			case cst.Display == "none":
			case cst.Display == "contents":
				collect(c)
			case cst.Position == "absolute" || cst.Position == "fixed":
				if abs != nil {
					*abs = append(*abs, c)
				}
			default:
				items = append(items, c)
				ordered = ordered || cst.Order != 0
			}
		}
	}
	collect(n)
	if ordered {
		order := func(n *dom.Node) int {
			if n.Type != dom.TypeElement {
				return 0
			}
			return e.style(n).Order
		}
		slices.SortStableFunc(items, func(a, b *dom.Node) int { return order(a) - order(b) })
	}
	return items
}

// placeGridItems gives every item its cells between the lines of the template,
// or after them if an item needs more. flow is grid-auto-flow.
func (e *engine) placeGridItems(items []*dom.Node, areas *gridAreas, colLines, rowLines *gridLines, flow string) (placed []gridPlaced, ncols, rows int) {
	if areas != nil {
		rows = areas.rows
	}
	down, dense := strings.HasPrefix(flow, "column"), strings.HasSuffix(flow, "dense")
	if down {
		rows = max(rowLines.tracks, 1)
	}
	ncols = max(colLines.tracks, 1)
	placed = make([]gridPlaced, len(items))
	hasRow, hasCol := make([]bool, len(items)), make([]bool, len(items))
	if down { // it is a grid whose rows and columns change places
		defer func() {
			for i := range placed {
				placed[i].turn()
			}
			ncols, rows = rows, ncols
		}()
	}
	for i, it := range items {
		p := &placed[i]
		p.node, p.st = it, e.style(it)
		p.rowSpan, p.colSpan = 1, 1
		if it.Type == dom.TypeElement {
			p.rowStart, p.rowSpan, hasRow[i] = rowLines.place(p.st.GridRowStart, p.st.GridRowEnd)
			p.colStart, p.colSpan, hasCol[i] = colLines.place(p.st.GridColumnStart, p.st.GridColumnEnd)
		}
		p.rowStart, p.colStart = min(p.rowStart, 9999), min(p.colStart, 999)
		p.rowSpan, p.colSpan = min(max(p.rowSpan, 1), 9999), min(max(p.colSpan, 1), 1000)
		if ncols = max(ncols, p.colStart+p.colSpan); down {
			p.turn()
			rows = max(rows, p.colStart+p.colSpan)
			hasRow[i], hasCol[i] = hasCol[i], hasRow[i]
		}
	}
	if down {
		ncols, rows = rows, ncols
	}
	taken := map[[2]int]bool{}
	free := func(row, col int, p *gridPlaced) bool {
		for r := row; r < row+p.rowSpan; r++ {
			for c := col; c < col+p.colSpan; c++ {
				if taken[[2]int{r, c}] {
					return false
				}
			}
		}
		return true
	}
	put := func(p *gridPlaced, row, col int) {
		p.rowStart, p.colStart = row, col
		rows = max(rows, row+p.rowSpan)
		for r := row; r < row+p.rowSpan; r++ {
			for c := col; c < col+p.colSpan; c++ {
				taken[[2]int{r, c}] = true
			}
		}
	}
	for i := range placed {
		if p := &placed[i]; hasRow[i] && hasCol[i] {
			put(p, p.rowStart, p.colStart)
		}
	}
	for i := range placed {
		if p := &placed[i]; hasRow[i] && !hasCol[i] {
			col := 0
			for col+p.colSpan <= ncols && !free(p.rowStart, col, p) {
				col++
			}
			ncols = max(ncols, col+p.colSpan)
			put(p, p.rowStart, col)
		}
	}
	row, col := 0, 0
	for i := range placed {
		p := &placed[i]
		if hasRow[i] {
			continue
		}
		if dense {
			row, col = 0, 0
		}
		if hasCol[i] {
			if p.colStart < col {
				row++
			}
			for col = p.colStart; !free(row, col, p); {
				row++
			}
		} else {
			for col+p.colSpan > ncols || !free(row, col, p) {
				if col++; col+p.colSpan > ncols {
					row, col = row+1, 0
				}
			}
		}
		put(p, row, col)
	}
	return placed, ncols, max(rows, 1)
}

// sharesNeeded reports which of an item's widths sizeGridTracks looks at:
// the one with no line ended, and the one with every line ended that can be.
func sharesNeeded(tracks []gridTrack, room gridRoom) (most, least bool) {
	most = room.size < 0 && !room.least
	for _, t := range tracks {
		grows := t.maxKind == sizeAuto || t.maxKind == sizeMaxContent
		most = most || t.minKind == sizeMaxContent || grows && !room.least
		least = least || t.minKind == sizeMinContent || t.maxKind == sizeMinContent || t.fit > 0
	}
	return most, least
}

// gridShareOf is what an item asks of its columns. max is only right if most
// is set, and min if least is.
func (e *engine) gridShareOf(n *dom.Node, start, span int, cbW float64, most, least bool) gridShare {
	s := gridShare{start: start, span: span}
	if n.Type != dom.TypeElement {
		s.min = e.minInlineWidth(e.texts(n), cbW)
		if s.auto, s.soft = s.min, true; most {
			s.max = e.intrinsicInlineWidth(e.texts(n), cbW)
		}
		return s
	}
	st := e.style(n)
	ml, _ := marginUsed(st.Margin[3], st.FontSize, e.part(cbW))
	mr, _ := marginUsed(st.Margin[1], st.FontSize, e.part(cbW))
	auto := st.Width.Unit == css.UnitAuto || st.Width.Unit == css.UnitPercent
	free := auto && (scrolls(st) || st.MinWidth.Unit != css.UnitAuto) // content doesn't hold it open
	if most || least || !free {
		s.min = e.minContentWidth(n, cbW) + ml + mr
	}
	if most {
		s.max = max(s.min, e.intrinsicBorderBoxWidth(n, cbW)+ml+mr)
	}
	s.auto, s.soft = s.min, auto && !free
	if free {
		pad := resolveSides(st.Padding, st.FontSize, e.part(cbW))
		inner := pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
		w := 0.0
		if st.MinWidth.Unit != css.UnitAuto {
			w, _ = css.Resolve(st.MinWidth, st.FontSize, cbW)
		}
		if st.BoxSizing == "border-box" {
			w = max(w, inner)
		} else {
			w += inner
		}
		if w += ml + mr; most || least {
			w = min(s.min, w)
		}
		s.auto = w
	}
	return s
}

// gridContentWidth is the width the columns of a grid ask for, or the least
// they can do with.
func (e *engine) gridContentWidth(n *dom.Node, st *css.Style, cbW float64, least bool) float64 {
	items := e.gridItems(n, nil)
	if len(items) == 0 {
		return 0
	}
	tmpl := readTemplate(st.GridTemplateCols, -1, st.ColGap.In(0), st.FontSize)
	placed, lines, _, cols, _ := e.gridOf(n, st, items, nil, tmpl, nil)
	tracks := padTracks(tmpl.tracks, cols, parseGridTracks(st.GridAutoCols, -1, 0, st.FontSize))
	room := gridRoom{size: -1, least: least}
	needMost, needLeast := sharesNeeded(tracks, room)
	shares := e.columnShares(placed, lines, st.ColGap.In(0), cbW, needMost, needLeast)
	sum, count := 0.0, 0
	for _, w := range sizeGridTracks(tracks, shares, st.ColGap.In(0), room) {
		if w >= 0 {
			sum += w
			count++
		}
	}
	return sum + st.ColGap.In(0)*float64(max(count-1, 0))
}

// padTracks adds the tracks the template doesn't name, which have the sizes
// in auto, over and over.
func padTracks(tracks []gridTrack, n int, auto []gridTrack) []gridTrack {
	if len(auto) == 0 {
		auto = []gridTrack{autoTrack}
	}
	for i := 0; len(tracks) < n; i++ {
		tracks = append(tracks, auto[i%len(auto)])
	}
	return tracks
}

type areaRect struct{ r0, c0, r1, c1 int }

// gridAreas is what grid-template-areas says.
type gridAreas struct {
	rows, cols int
	at         map[string]areaRect
}

// parseGridAreas is nil if there are no areas.
func parseGridAreas(s string) *gridAreas {
	g := &gridAreas{at: map[string]areaRect{}}
	for i := 0; i < len(s); i++ {
		if s[i] != '"' && s[i] != '\'' {
			continue
		}
		end := strings.IndexByte(s[i+1:], s[i])
		if end < 0 {
			break
		}
		names := strings.Fields(s[i+1 : i+1+end])
		i += end + 1
		if len(names) == 0 {
			continue
		}
		r := g.rows
		g.rows++
		g.cols = max(g.cols, len(names))
		for c, name := range names {
			if strings.Trim(name, ".") == "" {
				continue
			}
			a, ok := g.at[name]
			if !ok {
				a = areaRect{r, c, r, c}
			}
			g.at[name] = areaRect{min(a.r0, r), min(a.c0, c), max(a.r1, r), max(a.c1, c)}
		}
	}
	if len(g.at) == 0 {
		return nil
	}
	return g
}

func (e *engine) layoutGrid(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW, specH float64, heightSet bool, absNodes *[]*dom.Node) float64 {
	items := e.gridItems(n, absNodes)
	roomH := -1.0
	if heightSet {
		roomH = specH
	}
	sub := e.subs[n]
	var subCols, subRows *subAxis
	if sub != nil {
		subCols, subRows = sub.cols, sub.rows
		b.shares = true
	}
	colGap, rowGap := subCols.gapOf(st.ColGap.In(contentW), st.HasColGap), subRows.gapOf(st.RowGap.In(roomH), st.HasRowGap)
	rowTmpl := readTemplate(st.GridTemplateRows, roomH, rowGap, st.FontSize)
	if len(items) == 0 && len(rowTmpl.tracks) == 0 && subRows == nil && (absNodes == nil || len(*absNodes) == 0) {
		return 0
	}
	colTmpl := readTemplate(st.GridTemplateCols, contentW, colGap, st.FontSize)
	placed, colLines, rowLines, ncols, nrows := e.gridOf(n, st, items, sub, colTmpl, rowTmpl)
	var autoCols, autoRows []gridTrack // those of a subgrid come out as wide as what is in them, until the grid says
	if subCols == nil {
		autoCols = parseGridTracks(st.GridAutoCols, contentW, 0, st.FontSize)
	}
	if subRows == nil {
		autoRows = parseGridTracks(st.GridAutoRows, roomH, 0, st.FontSize)
	}
	cols, rows := padTracks(colTmpl.tracks, ncols, autoCols), padTracks(rowTmpl.tracks, nrows, autoRows)
	subs := make([]*subgrid, len(placed))
	for i := range placed {
		subs[i] = subOf(&placed[i], colLines, rowLines, colGap, rowGap)
		if subs[i] != nil && e.subs == nil {
			e.subs = map[*dom.Node]*subgrid{}
		}
		if subs[i] != nil {
			e.subs[placed[i].node] = subs[i]
		}
	}

	// Columns. What is in them only matters to those that go by it.
	stretch := st.JustifyContent == "" || st.JustifyContent == "normal"
	ask := slices.ContainsFunc(cols, func(t gridTrack) bool {
		return t.minKind != sizeFixed || t.maxKind != sizeFixed && t.maxKind != sizeFlex
	})
	var colW, colX []float64
	if subCols != nil && subCols.at != nil {
		first, last := subCols.ends(st, subCols.end[subCols.span-1], false)
		colX, colW = subCols.tracks(contentX, colGap, first, last)
	} else {
		columns := gridRoom{size: contentW, stretch: stretch}
		var shares []gridShare
		if ask {
			most, least := sharesNeeded(cols, columns)
			shares = e.columnShares(placed, colLines, colGap, contentW, most, least)
		} else {
			for _, p := range placed {
				shares = append(shares, gridShare{start: p.colStart, span: p.colSpan})
			}
		}
		colW = sizeGridTracks(cols, shares, colGap, columns)
		colX = placeGridTracks(colW, contentX, contentW, colGap, st.JustifyContent)
	}
	for i, p := range placed {
		if s := subs[i]; s != nil && s.cols != nil {
			s.cols.settle(colX, colW, p.colStart)
		}
	}

	// Rows whose height doesn't depend on what is in them are known already.
	var known []float64
	knownAt := func(p *gridPlaced) float64 {
		if subRows != nil {
			return -1
		}
		h := rowGap * float64(p.rowSpan-1)
		for _, t := range rows[p.rowStart : p.rowStart+p.rowSpan] {
			if !(t.minKind == sizeFixed && t.maxKind == sizeFixed) && !(heightSet && t.maxKind == sizeFlex) {
				return -1
			}
		}
		if known == nil {
			known = sizeGridTracks(rows, nil, rowGap, gridRoom{size: roomH})
		}
		for _, v := range known[p.rowStart : p.rowStart+p.rowSpan] {
			h += max(v, 0)
		}
		return h
	}
	left := func(p *gridPlaced) float64 {
		if at := colX[p.colStart]; !st.RTL {
			return at
		} else {
			return 2*contentX + contentW - at - spanOf(colX, colW, p.colStart, p.colSpan)
		}
	}
	heights := make([]gridShare, len(placed))
	for i := range placed {
		p := &placed[i]
		room := spanOf(colX, colW, p.colStart, p.colSpan)
		p.box = e.layoutGridItem(b, p, st, left(p), contentY, room, knownAt(p))
		h, soft := 0.0, false
		if p.box != nil {
			h = p.box.Margin[0] + p.box.H + p.box.Margin[2]
			soft = p.box.Style != nil && p.box.Style.Height.Unit == css.UnitAuto && p.box.Style.MinHeight.Unit == css.UnitAuto
		}
		heights[i] = gridShare{start: p.rowStart, span: p.rowSpan, auto: h, min: h, max: h, soft: soft}
		if s := subs[i]; s != nil && s.rows != nil && p.box != nil { // what is in it asks instead
			heights[i].auto, heights[i].min, heights[i].max = 0, 0, 0
			for _, share := range p.box.rowsAsked {
				share.start += p.rowStart
				heights = append(heights, share)
			}
			continue
		}
		if b := p.box; b != nil && !b.Anon && (scrolls(b.Style) || b.Style.MinHeight.Unit != css.UnitAuto) && (b.Style.Height.Unit == css.UnitAuto || b.Style.Height.Unit == css.UnitPercent) {
			least, _ := heightLimits(b, -1) // its content doesn't hold it open
			heights[i].auto = min(h, max(least, b.Pad[0]+b.Pad[2]+b.BorderW[0]+b.BorderW[2])+b.Margin[0]+b.Margin[2])
		}
	}
	down := gridBaselines(placed, st)
	for i, d := range down {
		if d > 0 && (subs[i] == nil || subs[i].rows == nil) {
			heights[i].auto, heights[i].min, heights[i].max = heights[i].auto+d, heights[i].min+d, heights[i].max+d
		}
	}
	if subRows != nil && subRows.at == nil {
		first, last := subRows.ends(st, contentW, true)
		for _, share := range append(heights, gridShare{span: subRows.span}) {
			b.rowsAsked = append(b.rowsAsked, subRows.widen(share, rowGap, first, last))
		}
	}
	size := func(room float64) (at, tall []float64, sum float64) {
		if subRows != nil && subRows.at != nil {
			first, last := subRows.ends(st, contentW, true)
			at, tall = subRows.tracks(contentY, rowGap, first, last)
			return at, tall, spanOf(at, tall, 0, subRows.span)
		}
		how := st.AlignContent
		normal := how == "" || how == "normal"
		tall = sizeGridTracks(rows, heights, rowGap, gridRoom{size: room, stretch: normal})
		if room < 0 {
			how = ""
		}
		at = placeGridTracks(tall, contentY, room, rowGap, how)
		return at, tall, spanOf(at, tall, 0, len(rows))
	}
	rowY, rowH, total := size(roomH)
	if gap := st.RowGap.In(total); !heightSet && subRows == nil && gap != rowGap { // a part of the height, which only now is known
		rowGap = gap
		rowY, rowH, _ = size(total)
	}
	if l := st.MinHeight; !heightSet && subRows == nil && l.Unit != css.UnitAuto && l.Unit != css.UnitPercent {
		least, _ := css.Resolve(l, st.FontSize, 0)
		if st.BoxSizing == "border-box" {
			pad := resolveSides(st.Padding, st.FontSize, contentW)
			least -= pad[0] + pad[2] + st.BorderWidth[0] + st.BorderWidth[2]
		}
		if least > total {
			rowY, rowH, total = size(least)
		}
	}

	b.GridCols, b.gridRows = colW, rowH
	b.cells = &gridCells{cols: colLines, rows: rowLines, colW: colW}
	for _, at := range colX {
		b.cells.colAt = append(b.cells.colAt, at-contentX)
	}
	for _, at := range rowY {
		b.cells.rowAt = append(b.cells.rowAt, at-contentY)
	}
	if !heightSet && subRows == nil { // it may be stretched
		b.tracks = &tracks{size: rowH, gap: rowGap, how: st.AlignContent, share: rowShares(rows)}
	}
	for i := range placed {
		p := &placed[i]
		if s := subs[i]; s != nil && s.rows != nil {
			s.rows.settle(rowY, rowH, p.rowStart)
			area := spanOf(rowY, rowH, p.rowStart, p.rowSpan)
			p.box = e.layoutGridItem(b, p, st, left(p), contentY, spanOf(colX, colW, p.colStart, p.colSpan), area)
			heights[i].max = area
		}
		child := p.box
		if child == nil {
			continue
		}
		if b.tracks != nil {
			b.tracks.items = append(b.tracks.items, trackItem{child, p.rowStart, p.rowSpan})
		}
		if l := p.st.Height; p.node.Type == dom.TypeElement && !child.Anon && (l.Unit == css.UnitPercent || l.OfRoom()) {
			if area := spanOf(rowY, rowH, p.rowStart, p.rowSpan); area != knownAt(p) {
				room := spanOf(colX, colW, p.colStart, p.colSpan)
				if again := e.layoutGridItem(b, p, st, left(p), contentY, room, area); again != nil {
					child, p.box = again, again
					if b.tracks != nil {
						b.tracks.items[len(b.tracks.items)-1].box = again
					}
					heights[i].max = again.Margin[0] + again.H + again.Margin[2]
				}
			}
		}
		dy := rowY[p.rowStart] - contentY
		free := spanOf(rowY, rowH, p.rowStart, p.rowSpan) - heights[i].max
		how := p.st.AlignSelf
		if how == "" || how == "auto" {
			how = st.AlignItems
		}
		how = aligned(how, free)
		if math.Abs(free) < 1e-6 {
			free = 0 // sums that were made in another order
		}
		before, after := p.st.Margin[0].Unit == css.UnitAuto, p.st.Margin[2].Unit == css.UnitAuto
		switch {
		case free > 0 && before && after:
			dy += free / 2
		case free > 0 && before:
			dy += free
		case free > 0 && after:
		case how == "center":
			dy += free / 2
		case how == "flex-end":
			dy += free
		case how == "baseline" && down != nil:
			dy += down[i]
		case !before && !after && (free != 0 || child.Style != nil && (child.Style.MaxHeight.OfRoom() || child.Style.MinHeight.OfRoom())) && how != "flex-start" && how != "baseline" && !child.Anon:
			e.stretchItem(child, free)
		}
		if dy != 0 {
			shiftBox(child, 0, dy)
		}
		b.Children = append(b.Children, child)
	}
	return total
}

// gridBaselines is how far each item goes down so that those that start in the
// same row and are aligned by their baselines have them on one line. nil: none
// does.
func gridBaselines(placed []gridPlaced, st *css.Style) (down []float64) {
	var up map[int]float64
	for i := range placed {
		p := &placed[i]
		if p.box == nil {
			continue
		}
		if base, ok := standsOn(p.box, st); ok {
			if up == nil {
				up, down = map[int]float64{}, make([]float64, len(placed))
			}
			down[i] = p.box.Margin[0] + base
			up[p.rowStart] = max(up[p.rowStart], down[i])
		}
	}
	for i := range down {
		if down[i] > 0 {
			down[i] = up[placed[i].rowStart] - down[i]
		}
	}
	return down
}

// layoutGridItem lays out an item in columns that are room wide.
func (e *engine) layoutGridItem(b *Box, p *gridPlaced, st *css.Style, x, y, room, rowH float64) (out *Box) {
	if p.node.Type != dom.TypeElement {
		w := room
		if st.JustifyItems != "" && st.JustifyItems != "stretch" {
			w = min(w, e.intrinsicInlineWidth(e.texts(p.node), room))
		}
		switch strings.TrimPrefix(css.Across(st.JustifyItems, st.RTL, st.RTL), "safe ") {
		case "center":
			x += (room - w) / 2
		case "flex-end":
			x += room - w
		}
		lines := e.wrapLines(b, e.texts(p.node), st, x, y, w, -1)
		if len(lines) == 0 {
			return nil
		}
		h := lines[len(lines)-1].Y + lines[len(lines)-1].H - y
		return &Box{Anon: true, Style: st, X: x, Y: y, W: w, H: h, ContentW: w, ContentH: h, Lines: lines}
	}
	how := p.st.JustifySelf
	if how == "" || how == "auto" {
		how = st.JustifyItems
	}
	if how == "" || how == "stretch" {
		if st.RTL { // for one with a width
			defer func() { e.toRight(out, x, room) }()
		}
	} else {
		how = css.Across(how, st.RTL, p.st.RTL)
	}
	before, after := p.st.Margin[3].Unit == css.UnitAuto, p.st.Margin[1].Unit == css.UnitAuto
	stretch := !before && !after && (how == "" || how == "stretch")
	if s := e.subs[p.node]; s != nil && s.cols != nil {
		stretch = true
	}
	w := room
	if !stretch && p.st.Width.Unit == css.UnitAuto {
		ml, _ := marginUsed(p.st.Margin[3], p.st.FontSize, room)
		mr, _ := marginUsed(p.st.Margin[1], p.st.FontSize, room)
		w = min(room, e.intrinsicBorderBoxWidth(p.node, room)+ml+mr)
	}
	if stretch && e.shaped(p.node, p.st, room, rowH) == p.st {
		e.fill = p.node
	}
	e.forget(p.node)
	e.item = p.node
	child := e.layoutBlock(p.node, x, y, w, rowH)
	if child == nil {
		return nil
	}
	free := room - child.Margin[3] - child.W - child.Margin[1]
	how = aligned(how, free)
	dx := 0.0
	switch {
	case free > 0 && before && after:
		dx = free / 2
	case free > 0 && before:
		dx = free
	case free > 0 && after:
	case how == "center":
		dx = free / 2
	case how == "flex-end":
		dx = free
	}
	if dx != 0 {
		shiftBox(child, dx, 0)
	}
	return child
}

// GridRows is how tall the rows of a grid are.
func (b *Box) GridRows() []float64 {
	if b.tracks != nil && len(b.tracks.size) == len(b.gridRows) {
		return b.tracks.size
	}
	return b.gridRows
}
