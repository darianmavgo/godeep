package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// subAxis is what a subgrid has instead of columns, or rows, of its own: those
// of the grid it is an item of.
type subAxis struct {
	span    int
	at, end []float64        // where each begins and ends in the item's area, nil if that isn't known yet
	gap     float64          // between them
	lines   map[string][]int // the names of the grid's lines, from the first that the item is at
}

// subgrid is an item of a grid that shares its columns, its rows or both.
type subgrid struct{ cols, rows *subAxis }

func isSubgrid(tmpl string) bool {
	return len(tmpl) >= 7 && strings.EqualFold(tmpl[:7], "subgrid")
}

// template is the one of a grid without tracks to share: "" for a subgrid.
func template(tmpl string) string {
	if isSubgrid(tmpl) {
		return ""
	}
	return tmpl
}

// subOf is how the item p shares the tracks of its grid, nil if it doesn't.
func subOf(p *gridPlaced, colLines, rowLines *gridLines, colGap, rowGap float64) *subgrid {
	if p.node.Type != dom.TypeElement || p.st.Display != "grid" && p.st.Display != "inline-grid" {
		return nil
	}
	s := &subgrid{}
	if isSubgrid(p.st.GridTemplateCols) {
		s.cols = &subAxis{span: p.colSpan, gap: colGap, lines: colLines.within(p.colStart, p.colSpan)}
	}
	if isSubgrid(p.st.GridTemplateRows) {
		s.rows = &subAxis{span: p.rowSpan, gap: rowGap, lines: rowLines.within(p.rowStart, p.rowSpan)}
	}
	if s.cols == nil && s.rows == nil {
		return nil
	}
	return s
}

// within are the names of the lines around these tracks, counted from the
// first.
func (g *gridLines) within(start, span int) map[string][]int {
	out := map[string][]int{}
	for name, at := range g.at {
		for _, l := range at {
			if l >= start && l <= start+span {
				out[name] = append(out[name], l-start)
			}
		}
	}
	return out
}

// lineNames are the lines of the axis: those with names in the grid, and those
// that the subgrid names, as in subgrid [a] [b].
func (a *subAxis) lineNames(tmpl string, areas *gridAreas, rows bool) *gridLines {
	var names []lineName
	at := 0
	for _, tok := range splitGridTracks(tmpl[7:]) {
		if more, ok := namesIn(tok, at); ok {
			if at++; at <= a.span+1 {
				names = append(names, more...)
			}
		}
	}
	g := gridLinesOf(a.span, names, areas, rows)
	g.tracks = a.span
	for name, lines := range a.lines {
		for _, l := range lines {
			g.name(name, l)
		}
	}
	return g
}

// clamp keeps an item in the tracks there are: a subgrid gets no others.
func (a *subAxis) clamp(start, span *int) {
	*start = min(*start, a.span-1)
	*span = min(*span, a.span-*start)
}

// gapOf is the gap of an axis: the grid's, if the subgrid has none itself.
func (a *subAxis) gapOf(own float64, has bool) float64 {
	if a != nil && !has {
		return a.gap
	}
	return own
}

// insets is how far the content of a subgrid is from the edges of its area,
// from the top on, in a grid that is cbW wide.
func insets(st *css.Style, cbW float64) (in [4]float64) {
	in = resolveSides(st.Padding, st.FontSize, cbW)
	for i := range in {
		m, _ := marginUsed(st.Margin[i], st.FontSize, cbW)
		in[i] += m + st.BorderWidth[i]
	}
	return in
}

// ends are the insets at the two ends of an axis.
func (a *subAxis) ends(st *css.Style, cbW float64, rows bool) (first, last float64) {
	switch in := insets(st, cbW); {
	case rows:
		return in[0], in[2]
	case st.RTL:
		return in[1], in[3]
	default:
		return in[3], in[1]
	}
}

// widen adds to what an item of a subgrid asks for what is around it there:
// the insets at the ends, and what the gap is wider than the grid's.
func (a *subAxis) widen(s gridShare, gap, first, last float64) gridShare {
	more := 0.0
	if s.start == 0 {
		more += first
	} else {
		more += (gap - a.gap) / 2
	}
	if s.start+s.span == a.span {
		more += last
	} else {
		more += (gap - a.gap) / 2
	}
	s.auto, s.min, s.max = max(0, s.auto+more), max(0, s.min+more), max(0, s.max+more)
	return s
}

// tracks are where the tracks begin, for content from from on, and their sizes.
func (a *subAxis) tracks(from, gap, first, last float64) (at, size []float64) {
	at, size = make([]float64, a.span), make([]float64, a.span)
	for i := range at {
		lo, hi := a.at[i]+(gap-a.gap)/2, a.end[i]-(gap-a.gap)/2
		if i == 0 {
			lo = first
		}
		if i == a.span-1 {
			hi = a.end[i] - last
		}
		at[i], size[i] = from-first+lo, max(0, hi-lo)
	}
	return at, size
}

// settle tells the axis where the tracks from start on are.
func (a *subAxis) settle(at, size []float64, start int) {
	a.at, a.end = make([]float64, a.span), make([]float64, a.span)
	for i := range a.at {
		a.at[i] = at[start+i] - at[start]
		a.end[i] = a.at[i] + max(0, size[start+i])
	}
}

// columnShares is what the items ask of the columns of their grid. In a
// subgrid it is its items that do.
func (e *engine) columnShares(placed []gridPlaced, lines *gridLines, gap, cbW float64, most, least bool) []gridShare {
	shares := make([]gridShare, 0, len(placed))
	for i := range placed {
		p := &placed[i]
		s := subOf(p, lines, &gridLines{}, gap, 0)
		if s == nil || s.cols == nil {
			shares = append(shares, e.gridShareOf(p.node, p.colStart, p.colSpan, cbW, most, least))
			continue
		}
		first, last := s.cols.ends(p.st, cbW, false)
		own := s.cols.gapOf(p.st.ColGap.In(cbW), p.st.HasColGap)
		inner, innerLines, _, _, _ := e.gridOf(p.node, p.st, e.gridItems(p.node, nil), s, nil, nil)
		for _, share := range append(e.columnShares(inner, innerLines, own, cbW, most, least), gridShare{span: p.colSpan}) {
			share = s.cols.widen(share, own, first, last)
			share.start += p.colStart
			shares = append(shares, share)
		}
	}
	return shares
}

// gridOf places the items of the grid n, which may be a subgrid. cols and rows
// are what its templates say.
func (e *engine) gridOf(n *dom.Node, st *css.Style, items []*dom.Node, sub *subgrid, cols, rows *gridTemplate) (placed []gridPlaced, colLines, rowLines *gridLines, ncols, nrows int) {
	areas := parseGridAreas(st.GridTemplateAreas)
	if cols == nil {
		cols = readTemplate(st.GridTemplateCols, -1, st.ColGap.In(0), st.FontSize)
	}
	if rows == nil {
		rows = readTemplate(st.GridTemplateRows, -1, st.RowGap.In(0), st.FontSize)
	}
	if sub != nil && sub.cols != nil {
		colLines = sub.cols.lineNames(st.GridTemplateCols, areas, false)
	} else {
		colLines = gridLinesOf(len(cols.tracks), cols.names, areas, false)
	}
	if sub != nil && sub.rows != nil {
		rowLines = sub.rows.lineNames(st.GridTemplateRows, areas, true)
	} else {
		rowLines = gridLinesOf(len(rows.tracks), rows.names, areas, true)
	}
	placed, ncols, nrows = e.placeGridItems(items, areas, colLines, rowLines, st.GridAutoFlow)
	if sub == nil {
		return placed, colLines, rowLines, ncols, nrows
	}
	for i := range placed {
		if sub.cols != nil {
			sub.cols.clamp(&placed[i].colStart, &placed[i].colSpan)
		}
		if sub.rows != nil {
			sub.rows.clamp(&placed[i].rowStart, &placed[i].rowSpan)
		}
	}
	if sub.cols != nil {
		ncols = sub.cols.span
	}
	if sub.rows != nil {
		nrows = sub.rows.span
	}
	return placed, colLines, rowLines, ncols, nrows
}

// gridTemplate is a template that has been read.
type gridTemplate struct {
	tracks []gridTrack
	names  []lineName
}

func readTemplate(tmpl string, room, gap, font float64) *gridTemplate {
	tracks, names := parseGridTemplate(template(tmpl), room, gap, font)
	return &gridTemplate{tracks, names}
}
