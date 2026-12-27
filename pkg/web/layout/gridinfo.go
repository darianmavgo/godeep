package layout

import (
	"slices"
	"strings"

	"godeep/pkg/web/css"
)

// For the developer tools: how grids and flex boxes were laid out.

// GridAxis is the columns or the rows of a grid.
type GridAxis struct {
	Lines    []float64 // where each track begins, from the edge of the border box, and where the last one ends
	Gap      float64   // that the style asks for
	Between  float64   // that there is between two tracks
	Explicit int       // how many tracks the template has
	Names    map[string][]int
	Implied  map[string][]int // the names that areas give lines
	Authored []string         // the sizes in the template
}

// GridArea is a named area, by its first and its last lines.
type GridArea struct{ Col0, Row0, Col1, Row1 int }

// Grid tells the tracks of a grid. ok is false if b isn't one, or has none.
func (b *Box) Grid() (cols, rows GridAxis, areas map[string]GridArea, ok bool) {
	c, st := b.cells, b.Style
	if c == nil || st == nil || len(c.colAt) == 0 || len(c.rowAt) == 0 {
		return cols, rows, nil, false
	}
	axis := func(lines *gridLines, at, size []float64, edge, gap float64, tmpl string) (a GridAxis) {
		for _, v := range at {
			a.Lines = append(a.Lines, edge+v)
		}
		n := len(at)
		if len(size) < n {
			return a
		}
		a.Lines = append(a.Lines, edge+at[n-1]+size[n-1])
		if a.Gap, a.Between = gap, gap; n > 1 {
			a.Between = at[1] - at[0] - size[0]
		}
		if b.shares {
			a.Gap = a.Between
		}
		a.Explicit = lines.tracks
		a.Authored = authoredTracks(template(tmpl), lines.tracks)
		a.Names, a.Implied = map[string][]int{}, map[string][]int{}
		for name, l := range lines.at {
			a.Names[name] = l
		}
		return a
	}
	cols = axis(c.cols, c.colAt, c.colW, b.BorderW[3]+b.Pad[3], st.ColGap.In(b.ContentW), st.GridTemplateCols)
	rows = axis(c.rows, c.rowAt, b.GridRows(), b.BorderW[0]+b.Pad[0], st.RowGap.In(b.ContentH), st.GridTemplateRows)
	if len(cols.Lines) <= len(c.colAt) || len(rows.Lines) <= len(c.rowAt) {
		return cols, rows, nil, false
	}
	areas = map[string]GridArea{}
	if g := parseGridAreas(st.GridTemplateAreas); g != nil {
		for name, a := range g.at {
			areas[name] = GridArea{a.c0, a.r0, a.c1 + 1, a.r1 + 1}
			for i, l := range []*GridAxis{&cols, &rows} {
				for side, at := range map[string]int{"-start": [2]int{a.c0, a.r0}[i], "-end": [2]int{a.c1 + 1, a.r1 + 1}[i]} {
					if len(l.Names[name+side]) == 1 {
						delete(l.Names, name+side)
					}
					l.Implied[name+side] = []int{at}
				}
			}
		}
	}
	return cols, rows, areas, true
}

// authoredTracks are the sizes that a template with n tracks says, as they are written.
func authoredTracks(tmpl string, n int) (l []string) {
	if s := strings.ToLower(strings.TrimSpace(tmpl)); s == "none" || strings.HasPrefix(s, "subgrid") {
		return nil
	}
	fill, at := []string(nil), 0
	for _, tok := range splitGridTracks(tmpl) {
		if strings.HasPrefix(tok, "[") {
			continue
		}
		low := strings.ToLower(tok)
		if !strings.HasPrefix(low, "repeat(") || !strings.HasSuffix(low, ")") {
			l = append(l, tok)
			continue
		}
		count, list, ok := splitMinMaxArgs(tok[len("repeat(") : len(tok)-1])
		if !ok {
			continue
		}
		var in []string
		for _, t := range splitGridTracks(list) {
			if !strings.HasPrefix(t, "[") {
				in = append(in, t)
			}
		}
		if count = strings.ToLower(count); count == "auto-fill" || count == "auto-fit" {
			fill, at = in, len(l)
			continue
		}
		for range repeatCount(count) {
			l = append(l, in...)
		}
	}
	if len(fill) > 0 {
		var all []string
		for len(l)+len(all)+len(fill) <= n {
			all = append(all, fill...)
		}
		l = append(l[:at:at], append(all, l[at:]...)...)
	}
	return l
}

// FlexItem is an item of a flex box: where it is with its margins, from the corner of
// the border box, and how far its baseline is below that.
type FlexItem struct{ X, Y, W, H, Baseline float64 }

// FlexLines are the items of a flex box on its lines, in the order they are laid out.
func (b *Box) FlexLines() (lines [][]FlexItem) {
	st := b.Style
	if st == nil {
		return nil
	}
	column := strings.HasPrefix(st.FlexDirection, "column")
	var items []*Box
	for _, c := range b.Children {
		if c == nil || c.Style != nil && !c.Anon && outOfFlow(c.Style) {
			continue
		}
		at := len(items)
		for at > 0 && order(items[at-1]) > order(c) {
			at--
		}
		items = append(items, nil)
		copy(items[at+1:], items[at:])
		items[at] = c
	}
	last := 0.0
	for _, c := range items {
		cs := c.Style
		if cs == nil {
			cs = st
		}
		rise, ok := baseline(c, cs)
		if !ok {
			rise = c.H
		}
		if column {
			rise = -c.Margin[0]
		} else if st.FlexWrap == "wrap-reverse" {
			rise = c.H - rise
		}
		it := FlexItem{c.X - b.X - c.Margin[3], c.Y - b.Y - c.Margin[0], c.W + c.Margin[1] + c.Margin[3], c.H + c.Margin[0] + c.Margin[2], rise + c.Margin[0]}
		from, to := it.X, it.X+it.W
		if column {
			from, to = it.Y, it.Y+it.H
		}
		if len(lines) == 0 || from < last-0.1 {
			lines = append(lines, nil)
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], it)
		last = to
	}
	if st.FlexDirection == "column-reverse" { // whose boxes are all in the other order
		slices.Reverse(lines)
	}
	return lines
}

func order(b *Box) int {
	if b.Style == nil || b.Anon {
		return 0
	}
	return b.Style.Order
}

// BaseSize is the width or height that a flex item starts from, if its style fixes it.
func BaseSize(st *css.Style, column bool) (float64, bool) {
	l := st.Width
	if column {
		l = st.Height
	}
	if st.FlexBasis.Unit != css.UnitAuto {
		l = st.FlexBasis
	}
	if l.Unit == css.UnitAuto || l.Unit == css.UnitPercent || l.OfRoom() {
		return 0, false
	}
	return css.Resolve(l, st.FontSize, 0)
}
