package layout

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// table is what the parts of a table are and what its columns ask for.
type table struct {
	st       *css.Style
	groups   []tableGroup
	rows     []tableRow
	cells    []*tableCell
	cols     []tableCol
	given    []colWidth // by the <col>s
	fixed    []fixedCol // the columns, if the first row says how wide they are
	captions []*dom.Node
	abs      []*dom.Node // out of the flow
	at       map[[2]int]*tableCell

	gapX, gapY float64 // border-spacing
	collapse   bool
	item       bool       // of a flex box or a grid
	border     [4]float64 // of the table, when its borders are merged with those of the cells
	across     []tableEdge
	down       []tableEdge

	least, most float64 // widths between the table's borders
}

type tableGroup struct {
	node     *dom.Node
	st       *css.Style
	from, to int
}

type tableRow struct {
	node *dom.Node
	st   *css.Style
	kids []*dom.Node
	end  int // the row after the last one of its group
}

type tableCell struct {
	node             *dom.Node
	st               *css.Style
	row, col         int
	rowSpan, colSpan int
	border           [4]float64
	box              *Box
	needs            float64 // its height
	base             float64 // its baseline, less than 0 if it isn't placed by it
}

// tableCol is what a column asks for.
type tableCol struct {
	min, max float64
	share    float64 // of the table's width, from 0 to 1
	fixed    bool    // max is a width it was given
	cells    bool    // a cell begins in it
}

// colWidth is the width of a <col>.
type colWidth struct {
	width css.Length
	font  float64
}

// tableEdge is a border that cells share.
type tableEdge struct {
	w     float64
	color color.NRGBA
	style css.LineStyle
	order int // of what it is from: cells come before rows, and those before the table
}

// add has the wider border win, then the one whose style is stronger, and then
// the one that came first. A hidden one wins over all and shows nothing.
func (t *tableEdge) add(st *css.Style, side, order int) {
	n := tableEdge{st.BorderWidth[side], st.BorderColors[side], st.BorderStyles[side], order}
	switch n.style {
	case css.LineOutset:
		n.style = css.LineGroove
	case css.LineInset:
		n.style = css.LineRidge
	case css.LineNone:
		if n.w > 0 {
			n.style = css.LineSolid
		}
	}
	if t.style == css.LineHidden || n.style != css.LineHidden && (n.w < t.w || n.w == 0 || n.w == t.w && strength[n.style] <= strength[t.style]) {
		return
	}
	*t = n
}

// strength puts the styles of merged borders in order.
var strength = [...]int{css.LineHidden: 1, css.LineInset: 2, css.LineGroove: 3, css.LineOutset: 4, css.LineRidge: 5, css.LineDotted: 6, css.LineDashed: 7, css.LineSolid: 8, css.LineDouble: 9}

// over reports which of two borders that meet goes on where they do: 1 for t,
// -1 for o, and 0 for both.
func (t *tableEdge) over(o *tableEdge) int {
	by := func(a, b float64) int {
		if a > b {
			return 1
		} else if a < b {
			return -1
		}
		return 0
	}
	switch {
	case t == o:
		return 0
	case t.w != o.w || t.w == 0:
		return by(t.w, o.w)
	case t.style != o.style:
		return by(float64(strength[t.style]), float64(strength[o.style]))
	}
	return by(float64(o.order), float64(t.order))
}

func isTable(st *css.Style) bool { return st.Display == "table" || st.Display == "inline-table" }

// tablePart reports whether something with this display has to be in a table.
func tablePart(display string) bool {
	switch display {
	case "table-row", "table-cell", "table-row-group", "table-header-group", "table-footer-group":
		return true
	}
	return false
}

type anonKey struct {
	first   *dom.Node
	display string
}

// anonymous is the box that kids of parent need around them.
func (e *engine) anonymous(parent *dom.Node, kids []*dom.Node, display string) *dom.Node {
	key := anonKey{kids[0], display}
	if n := e.anons[key]; n != nil {
		n.Children = kids
		return n
	}
	n := &dom.Node{Type: dom.TypeElement, Tag: "::" + display, Parent: parent, Children: kids}
	if e.anons == nil {
		e.anons = map[anonKey]*dom.Node{}
	}
	e.anons[key] = n
	n.Made = &made{style: css.Anonymous(e.style(parent), display)}
	return n
}

// wrapKids gives the children of n, with those in a row for which fits is
// false put in a box of their own. White space between boxes is left out.
func (e *engine) wrapKids(n *dom.Node, display string, abs *[]*dom.Node, fits func(display string) bool) []*dom.Node {
	var out, loose []*dom.Node
	flush := func() {
		for len(loose) > 0 && loose[len(loose)-1].Type == dom.TypeText && strings.TrimSpace(loose[len(loose)-1].Text) == "" {
			loose = loose[:len(loose)-1]
		}
		if len(loose) > 0 {
			out = append(out, e.anonymous(n, loose, display))
			loose = nil
		}
	}
	var walk func(p *dom.Node)
	walk = func(p *dom.Node) {
		for _, c := range e.composedChildren(p) {
			if c.Type == dom.TypeText {
				if len(loose) > 0 || strings.TrimSpace(c.Text) != "" {
					loose = append(loose, c)
				}
				continue
			}
			if c.Type != dom.TypeElement {
				continue
			}
			switch st := e.style(c); {
			case st.Display == "none":
			case st.Display == "contents":
				walk(c)
			case outOfFlow(st):
				*abs = append(*abs, c)
			case fits(st.Display):
				flush()
				out = append(out, c)
			default:
				loose = append(loose, c)
			}
		}
	}
	walk(n)
	flush()
	return out
}

func spanAttr(n *dom.Node, name string, most int) int {
	v, err := strconv.Atoi(strings.TrimSpace(n.Get(name)))
	if err != nil || v < 0 {
		return 1
	}
	return min(v, most)
}

// tableOf measures the table n, which goes in a box cbW wide.
func (e *engine) tableOf(n *dom.Node, cbW float64) *table {
	key := e.widthKey(n, cbW, false)
	if t := e.tables[key]; t != nil {
		return t
	}
	st := e.style(n)
	t := &table{st: st, item: e.isItem(n), collapse: st.BorderCollapse, at: map[[2]int]*tableCell{}}
	if !t.collapse {
		t.gapX, t.gapY = st.BorderSpacing[0], st.BorderSpacing[1]
	}
	t.collect(e, n, cbW)
	if t.collapse {
		t.mergeBorders()
	}
	t.measure(e, cbW)
	if e.tables == nil {
		e.tables = map[intrKey]*table{}
	}
	e.tables[key] = t
	return t
}

func (t *table) collect(e *engine, n *dom.Node, cbW float64) {
	var heads, bodies, feet []*dom.Node
	var colNodes []*dom.Node
	kids := e.wrapKids(n, "table-row", &t.abs, func(d string) bool {
		return d == "table-caption" || d == "table-column" || d == "table-column-group" || tablePart(d) && d != "table-cell"
	})
	for _, c := range kids {
		switch e.style(c).Display {
		case "table-caption":
			t.captions = append(t.captions, c)
		case "table-column", "table-column-group":
			colNodes = append(colNodes, c)
		case "table-header-group":
			heads = append(heads, c)
		case "table-footer-group":
			feet = append(feet, c)
		default:
			bodies = append(bodies, c)
		}
	}
	addRow := func(tr *dom.Node) {
		t.rows = append(t.rows, tableRow{node: tr, st: e.style(tr), kids: e.wrapKids(tr, "table-cell", &t.abs, func(d string) bool { return d == "table-cell" })})
	}
	for _, g := range slices.Concat(heads, bodies, feet) {
		from := len(t.rows)
		if e.style(g).Display == "table-row" {
			addRow(g)
			t.rows[from].end = -1
			continue
		}
		for _, tr := range e.wrapKids(g, "table-row", &t.abs, func(d string) bool { return d == "table-row" }) {
			addRow(tr)
		}
		for i := from; i < len(t.rows); i++ {
			t.rows[i].end = len(t.rows)
		}
		t.groups = append(t.groups, tableGroup{g, e.style(g), from, len(t.rows)})
	}
	end := len(t.rows)
	for i := len(t.rows) - 1; i >= 0; i-- { // rows straight in the table go together
		if t.rows[i].end >= 0 {
			end = i
			continue
		}
		t.rows[i].end = end
	}
	ncols := 0
	for r := range t.rows {
		col := 0
		for _, k := range t.rows[r].kids {
			c := &tableCell{node: k, st: e.style(k), row: r, rowSpan: spanAttr(k, "rowspan", 65534), colSpan: max(1, spanAttr(k, "colspan", 1000)), base: -1}
			if c.rowSpan == 0 {
				c.rowSpan = len(t.rows)
			}
			c.rowSpan = min(c.rowSpan, t.rows[r].end-r)
			for t.at[[2]int{r, col}] != nil {
				col++
			}
			c.col = col
			for y := r; y < r+c.rowSpan; y++ {
				for x := col; x < col+c.colSpan; x++ {
					if t.at[[2]int{y, x}] == nil {
						t.at[[2]int{y, x}] = c
					}
				}
			}
			col += c.colSpan
			ncols = max(ncols, col)
			t.cells = append(t.cells, c)
		}
	}
	// <col> gives widths, and may add columns.
	var widths []css.Length
	var fonts []float64
	addCol := func(c *dom.Node) {
		for range max(1, spanAttr(c, "span", 1000)) {
			widths, fonts = append(widths, e.style(c).Width), append(fonts, e.style(c).FontSize)
		}
	}
	for _, c := range colNodes {
		before := len(widths)
		if e.style(c).Display == "table-column-group" {
			for _, k := range e.composedChildren(c) {
				if k.Type == dom.TypeElement && e.style(k).Display == "table-column" {
					addCol(k)
				}
			}
		}
		if len(widths) == before {
			addCol(c)
		}
	}
	if len(t.rows) > 0 {
		ncols = max(ncols, len(widths))
	}
	t.cols = make([]tableCol, ncols)
	for i := range widths {
		t.given = append(t.given, colWidth{widths[i], fonts[i]})
	}
	for i := range min(ncols, len(widths)) {
		t.cols[i].ask(widths[i], fonts[i], 0)
	}
}

// ask notes the width a column or a cell in it was given.
func (c *tableCol) ask(w css.Length, font, more float64) {
	switch w.Unit {
	case css.UnitAuto:
	case css.UnitPercent:
		c.share = max(c.share, w.Value/100)
	default:
		if v, ok := css.Resolve(w, font, 0); ok && v > 0 {
			c.max, c.fixed = max(c.max, v+more), true
		}
	}
}

// mergeBorders finds which border shows between cells: the widest one, or
// else that of the innermost element.
func (t *table) mergeBorders() {
	rows, cols := len(t.rows), len(t.cols)
	t.across, t.down = make([]tableEdge, (rows+1)*cols), make([]tableEdge, rows*(cols+1))
	start := 3 // the side where the columns begin
	if t.st.RTL {
		start = 1
	}
	order := 0
	add := func(st *css.Style, r0, c0, r1, c1 int) {
		order++
		for c := c0; c < c1; c++ {
			if r0 == 0 || t.at[[2]int{r0, c}] == nil || t.at[[2]int{r0, c}] != t.at[[2]int{r0 - 1, c}] {
				t.across[r0*cols+c].add(st, 0, order)
			}
			if r1 == rows || t.at[[2]int{r1, c}] == nil || t.at[[2]int{r1, c}] != t.at[[2]int{r1 - 1, c}] {
				t.across[r1*cols+c].add(st, 2, order)
			}
		}
		for r := r0; r < r1; r++ {
			t.down[r*(cols+1)+c0].add(st, start, order)
			t.down[r*(cols+1)+c1].add(st, 4-start, order)
		}
	}
	if rows == 0 || cols == 0 {
		t.border = t.st.BorderWidth
		return
	}
	for _, c := range t.cells {
		add(c.st, c.row, c.col, c.row+c.rowSpan, c.col+c.colSpan)
	}
	for r := range t.rows {
		add(t.rows[r].st, r, 0, r+1, cols)
	}
	for _, g := range t.groups {
		if g.to > g.from {
			add(g.st, g.from, 0, g.to, cols)
		}
	}
	add(t.st, 0, 0, rows, cols)
	for _, c := range t.cells {
		for x := c.col; x < c.col+c.colSpan; x++ {
			c.border[0] = max(c.border[0], t.across[c.row*cols+x].w/2)
			c.border[2] = max(c.border[2], t.across[(c.row+c.rowSpan)*cols+x].w/2)
		}
		for y := c.row; y < c.row+c.rowSpan; y++ {
			c.border[start] = max(c.border[start], t.down[y*(cols+1)+c.col].w/2)
			c.border[4-start] = max(c.border[4-start], t.down[y*(cols+1)+c.col+c.colSpan].w/2)
		}
	}
	for c := range cols {
		t.border[0] = max(t.border[0], t.across[c].w/2)
		t.border[2] = max(t.border[2], t.across[rows*cols+c].w/2)
	}
	for r := range rows {
		t.border[start] = max(t.border[start], t.down[r*(cols+1)].w/2)
		t.border[4-start] = max(t.border[4-start], t.down[r*(cols+1)+cols].w/2)
	}
}

// measure works out what the columns ask for.
func (t *table) measure(e *engine, cbW float64) {
	if t.isFixed() && len(t.cols) > 0 {
		t.fixed = t.fixedCols(e, cbW)
		t.least, t.most = fixedAsk(t.fixed)
		gaps := t.gapX * float64(len(t.cols)+1)
		t.least, t.most = t.least+gaps, t.most+gaps
		if t.st.Width.Unit == css.UnitPercent {
			t.most = endless
		}
		t.withCaptions(e, cbW)
		return
	}
	bySpan := slices.Clone(t.cells)
	slices.SortStableFunc(bySpan, func(a, b *tableCell) int { return a.colSpan - b.colSpan })
	for _, c := range bySpan {
		more := 0.0 // merged borders are narrower
		if t.collapse {
			more = c.border[1] + c.border[3] - c.st.BorderWidth[1] - c.st.BorderWidth[3]
		}
		least := max(0, e.leastItemWidth(c.node, cbW)+more)
		most := max(least, e.intrinsicBorderBoxWidth(c.node, cbW)+more)
		given := c.st.Width.Unit != css.UnitAuto && c.st.Width.Unit != css.UnitPercent
		share := 0.0
		if c.st.Width.Unit == css.UnitPercent {
			share = c.st.Width.Value / 100
		}
		if c.colSpan == 1 {
			col := &t.cols[c.col]
			col.cells = true
			col.min = max(col.min, least)
			switch {
			case given && !col.fixed:
				col.max, col.fixed = most, true
			case given || !col.fixed:
				col.max = max(col.max, most)
			}
			col.max = max(col.max, col.min)
			col.share = max(col.share, share)
			continue
		}
		in := t.cols[c.col : c.col+c.colSpan]
		in[0].cells = true
		gaps := t.gapX * float64(c.colSpan-1)
		var free []int // those that take what the cell needs more
		sumMin, sumMax, sumFree, sumShare, shareless := gaps, gaps, 0.0, 0.0, 0
		for i, col := range in {
			sumMin += col.min
			sumMax += col.max
			sumShare += col.share
			if col.share == 0 {
				shareless++
			}
			if !col.fixed {
				free = append(free, i)
				sumFree += col.max
			}
		}
		if len(free) == 0 {
			for i, col := range in {
				free = append(free, i)
				sumFree += col.max
			}
		}
		// Up to the widest they ask for, they grow by how much more they ask
		// than they need, and from there on by how wide they are.
		room := 0.0
		for _, i := range free {
			room += in[i].max - in[i].min
		}
		grow := max(0, least-sumMin)
		toMost := min(grow, room)
		for _, i := range free {
			part := 1 / float64(len(free))
			if sumFree > 0 {
				part = in[i].max / sumFree
			}
			if room > 0 {
				in[i].min += toMost * (in[i].max - in[i].min) / room
			}
			in[i].min += part * (grow - toMost)
			in[i].max = max(in[i].min, in[i].max+part*max(0, most-sumMax))
		}
		if share > sumShare && shareless > 0 {
			for i := range in {
				if in[i].share == 0 {
					in[i].share = (share - sumShare) / float64(shareless)
				}
			}
		}
	}
	gaps := 0.0
	if len(t.cols) > 0 {
		gaps = t.gapX * float64(len(t.cols)+1)
	} else if t.st.Width.Unit != css.UnitAuto || t.st.MinWidth.Unit != css.UnitAuto || outOfFlow(t.st) || t.item {
		gaps = 2 * t.gapX // of an empty one, unless it goes by the room
	}
	sumMin, sumMax, rest, shares := 0.0, 0.0, 0.0, 0.0
	whole := 0.0 // how wide the table is if every share is as wide as it asks
	for i := range t.cols {
		c := &t.cols[i]
		c.max = max(c.max, c.min)
		c.share = min(c.share, 1-shares)
		sumMin += c.min
		sumMax += c.max
		if shares += c.share; c.share > 0 {
			whole = max(whole, c.max/c.share)
		} else {
			rest += c.max
		}
	}
	if shares > 0 && rest > 0 {
		whole = max(whole, rest/max(1-shares, 0.0001))
	}
	t.least, t.most = sumMin+gaps, max(sumMax, whole)+gaps
	t.withCaptions(e, cbW)
}

// withCaptions has the table be as wide as its captions need.
func (t *table) withCaptions(e *engine, cbW float64) {
	for _, c := range t.captions {
		st := e.style(c)
		ml, _ := marginUsed(st.Margin[3], st.FontSize, cbW)
		mr, _ := marginUsed(st.Margin[1], st.FontSize, cbW)
		inner := t.border[1] + t.border[3]
		if !t.collapse {
			pad := resolveSides(t.st.Padding, t.st.FontSize, cbW)
			inner = pad[1] + pad[3] + t.st.BorderWidth[1] + t.st.BorderWidth[3]
		}
		t.least = max(t.least, e.minContentWidth(c, cbW)+ml+mr-inner)
	}
	t.most = max(t.most, t.least)
}

// widths shares room among the columns.
func (t *table) widths(e *engine, room float64) []float64 {
	n := len(t.cols)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	room = max(0, room-t.gapX*float64(n+1))
	if t.fixed != nil {
		return t.fixedWidths(room)
	}
	// Four guesses, each at least as wide as the one before. The table is
	// between two of them, or wider than the last.
	guess := func(level int, c tableCol) float64 {
		switch {
		case level >= 1 && c.share > 0:
			return max(c.min, c.share*room)
		case level >= 2 && c.fixed, level >= 3:
			return c.max
		}
		return c.min
	}
	sum := func(level int) (s float64) {
		for _, c := range t.cols {
			s += guess(level, c)
		}
		return s
	}
	low := sum(0)
	for level := 1; level < 4; level++ {
		high := sum(level)
		if room >= high {
			low = high
			continue
		}
		part := 0.0
		if high > low {
			part = max(0, room-low) / (high - low)
		}
		for i, c := range t.cols {
			a := guess(level-1, c)
			out[i] = a + (guess(level, c)-a)*part
		}
		return out
	}
	for i, c := range t.cols {
		out[i] = guess(3, c)
	}
	more := room - low
	for _, takes := range []func(tableCol) float64{
		func(c tableCol) float64 {
			if c.fixed || c.share > 0 || !c.cells {
				return 0
			}
			return c.max
		},
		func(c tableCol) float64 {
			if !c.fixed || c.share > 0 {
				return 0
			}
			return c.max
		},
		func(c tableCol) float64 { return c.share },
		func(c tableCol) float64 { return 1 },
	} {
		all := 0.0
		for _, c := range t.cols {
			all += takes(c)
		}
		if all > 0 {
			for i, c := range t.cols {
				out[i] += more * takes(c) / all
			}
			break
		}
	}
	return out
}

// tableWidth is how wide the content of a table is. Of its own accord it is
// as wide as its columns ask, if there is room.
func (t *table) tableWidth(room float64, set bool) float64 {
	if set {
		return max(room, t.least)
	}
	return max(t.least, min(t.most, room))
}

func (e *engine) layoutTable(b *Box, t *table, contentX, contentY, contentW, specH float64, heightSet bool, absNodes *[]*dom.Node) float64 {
	*absNodes = append(*absNodes, t.abs...)
	caption := func(c *dom.Node, y float64) float64 {
		e.item = c
		cb := e.layoutBlock(c, b.X, y, contentW+b.Pad[1]+b.Pad[3]+b.BorderW[1]+b.BorderW[3], -1)
		if cb == nil {
			return 0
		}
		b.Children = append(b.Children, cb)
		return cb.Margin[0] + cb.H + cb.Margin[2]
	}
	top := 0.0
	for _, c := range t.captions {
		if !e.style(c).CaptionBottom {
			top += caption(c, b.Y+top)
		}
	}
	b.Caption[0] = top
	contentY += top

	nr, nc := len(t.rows), len(t.cols)
	colW := t.widths(e, contentW)
	colX := make([]float64, nc+1)
	x := contentX + t.gapX
	for i, w := range colW {
		colX[i] = x
		x += w + t.gapX
	}
	colX[nc] = x

	// Where the direction is to the left, the first column is on the right.
	left := func(from, to int) float64 { return colX[from] }
	if b.Style.RTL {
		left = func(from, to int) float64 { return colX[0] + colX[nc] - colX[to] }
	}

	// Cells one row high make the rows, then those that take in several.
	rowH := make([]float64, nr)
	for r, row := range t.rows {
		// A min-height does nothing here, as in Chromium.
		l := row.st.Height
		if l.Unit != css.UnitAuto && l.Unit != css.UnitPercent {
			if h, ok := css.Resolve(l, row.st.FontSize, -1); ok {
				rowH[r] = max(rowH[r], h)
			}
		}
	}
	marks := make([]int, nr+1)
	next := 0
	above, below := make([]float64, nr), make([]float64, nr) // the baseline, in rows
	stands := make([]bool, nr)                               // they have a cell with text on it
	for r := range t.rows {
		marks[r] = len(e.pending)
		for ; next < len(t.cells) && t.cells[next].row == r; next++ {
			c := t.cells[next]
			w := colX[c.col+c.colSpan] - t.gapX - colX[c.col]
			if c.box = e.layoutCell(c, t.collapse, left(c.col, c.col+c.colSpan), contentY, max(0, w)); c.box == nil {
				continue
			}
			c.needs = c.box.H
			if va := c.st.VerticalAlign; va != "top" && va != "middle" && va != "bottom" {
				if y, ok := lineBaseline(c.box, false); ok {
					c.base = y - c.box.Y
					above[r] = max(above[r], c.base)
					stands[r] = true
					if c.rowSpan == 1 {
						below[r] = max(below[r], c.box.H-c.base)
					}
				}
			}
			if c.rowSpan == 1 {
				rowH[r] = max(rowH[r], c.needs)
			}
		}
		rowH[r] = max(rowH[r], above[r]+below[r])
	}
	marks[nr] = len(e.pending)
	tall := func(from, n int) float64 {
		h := t.gapY * float64(n-1)
		for _, v := range rowH[from : from+n] {
			h += v
		}
		return h
	}
	asks := t.rowAsks()
	for _, c := range t.cells {
		if c.rowSpan > 1 && c.box != nil {
			if lack := c.needs - tall(c.row, c.rowSpan); lack > 0 {
				growRows(rowH[c.row:c.row+c.rowSpan], asks[c.row:c.row+c.rowSpan], lack, -1, true)
			}
		}
	}
	// A group that has a height of its own shares it among its rows, or takes it
	// without any.
	bare := make([]float64, nr+1)
	bares := 0.0
	for _, g := range t.groups {
		if g.st.Height.Unit == css.UnitAuto || g.st.Height.Unit == css.UnitPercent {
			continue
		}
		h, ok := css.Resolve(g.st.Height, g.st.FontSize, -1)
		if !ok {
			continue
		}
		if g.to == g.from {
			bare[g.from] += h
			bares += h
		} else if lack := h - tall(g.from, g.to-g.from); lack > 0 {
			growRows(rowH[g.from:g.to], asks[g.from:g.to], lack, h, false)
		}
	}
	gridH := bares
	if nr > 0 {
		gridH += tall(0, nr) + 2*t.gapY
		if heightSet && specH > gridH {
			t.growGroups(rowH, asks, specH-gridH, specH-float64(len(t.groups)+1)*t.gapY, func(i int) float64 {
				if g := t.groups[i]; g.to > g.from {
					return tall(g.from, g.to-g.from)
				}
				return bare[t.groups[i].from]
			}, func(i int, by float64) { bare[t.groups[i].from] += by })
			gridH = specH
		}
	} else if heightSet {
		gridH = max(gridH, specH)
	}
	rowY := make([]float64, nr+1)
	y := contentY + t.gapY
	bareY := make([]float64, nr+1)
	for r, h := range rowH {
		bareY[r] = y
		y += bare[r]
		rowY[r] = y
		y += h + t.gapY
	}
	rowY[nr], bareY[nr] = y, y

	// Groups are behind rows, and rows behind all cells.
	part := func(n *dom.Node, st *css.Style, from, to int) *Box {
		box := &Box{Node: n, Style: st, X: contentX + t.gapX, Y: rowY[from], W: max(0, contentW-2*t.gapX), H: max(0, rowY[to]-t.gapY-rowY[from])}
		box.ContentW, box.ContentH = box.W, box.H
		return box
	}
	// What makes a layer of its own has what is in it, that it's drawn with it.
	holds := func(box *Box) bool { layer, _, _ := box.stacking(false); return layer }
	in := make([]*Box, nr)
	for i := range in {
		in[i] = b
	}
	for _, g := range t.groups {
		if g.to > g.from {
			box := part(g.node, g.st, g.from, g.to)
			b.Children = append(b.Children, box)
			for r := g.from; r < g.to && holds(box); r++ {
				in[r] = box
			}
		} else if h := bare[g.from]; h > 0 {
			box := part(g.node, g.st, g.from, g.from)
			box.Y, box.H, box.ContentH = bareY[g.from], h, h
			b.Children = append(b.Children, box)
		} else { // it has a place, too
			box := part(g.node, g.st, g.from, g.from)
			box.Y, box.H, box.ContentH = contentY+t.gapY, 0, 0
			b.Children = append(b.Children, box)
			if g.from < nr {
				box.Y = rowY[g.from]
			} else if nr > 0 {
				box.Y = rowY[nr-1] + rowH[nr-1] + t.gapY
			}
		}
	}
	rowBoxes := make([]*Box, nr)
	for r, row := range t.rows {
		rowBoxes[r] = part(row.node, row.st, r, r+1)
		in[r].Children = append(in[r].Children, rowBoxes[r])
		if holds(rowBoxes[r]) {
			in[r] = rowBoxes[r]
		}
	}
	for _, c := range t.cells {
		if c.box == nil {
			continue
		}
		h := tall(c.row, c.rowSpan)
		shiftBox(c.box, 0, rowY[c.row]-contentY)
		free := h - c.box.H
		dy := 0.0
		switch {
		case c.base >= 0:
			dy = above[c.row] - c.base
		case c.st.VerticalAlign == "middle":
			dy = free / 2
		case c.st.VerticalAlign == "bottom":
			dy = free
		}
		if free != 0 || dy != 0 {
			shiftBoxContents(c.box, 0, dy)
			c.box.ContentH = max(0, c.box.ContentH+free)
			c.box.H = h
			e.placeAgain(c.box)
		}
		in[c.row].Children = append(in[c.row].Children, c.box)
	}
	for r := nr - 1; r >= 0; r-- { // what is out of the flow in a positioned row
		if holdsAbsolute(t.rows[r].st) && r+1 <= nr {
			later := slices.Clone(e.pending[marks[r+1]:])
			e.pending = e.pending[:marks[r+1]]
			e.placeAll(rowBoxes[r], marks[r])
			gone := marks[r+1] - len(e.pending)
			e.pending = append(e.pending, later...)
			for i := r + 1; i <= nr; i++ {
				marks[i] -= gone
			}
		}
	}
	if t.collapse {
		t.rules(b, colX, rowY)
	}
	if nr > 0 { // the table stands on a line by its first row
		at := above[0]
		if !stands[0] {
			under := math.Inf(1)
			for _, c := range t.cells {
				if c.row == 0 && c.box != nil {
					under = min(under, c.box.Pad[2]+c.box.BorderW[2])
				}
			}
			at = max(0, rowH[0]-under)
		}
		b.base = rowY[0] + at
	}
	bottom := 0.0
	for _, c := range t.captions {
		if e.style(c).CaptionBottom {
			bottom += caption(c, contentY+gridH+b.Pad[2]+b.BorderW[2]+bottom)
		}
	}
	b.Caption[1] = bottom
	return top + gridH + bottom
}

// cellKey says which cells are laid out with the same style: most of a table.
type cellKey struct {
	of     *css.Style
	merged bool
	border [4]float64
}

// style is that of a cell whose table says how wide it is.
func (k cellKey) style() *css.Style {
	st := *k.of
	auto := css.Length{Unit: css.UnitAuto}
	st.MinWidth, st.MaxWidth = auto, auto
	st.Margin = [4]css.Length{}
	if k.merged {
		st.BorderWidth = k.border
	}
	if st.Height.Unit == css.UnitPercent {
		st.Height = auto
	}
	st.Width = auto
	return &st
}

// layoutCell lays out a cell as wide as its columns are.
func (e *engine) layoutCell(c *tableCell, merged bool, x, y, w float64) *Box {
	key := cellKey{of: c.st, merged: merged}
	if merged {
		key.border = c.border
	}
	st := e.cellStyles[key]
	if st == nil {
		st = key.style()
		if e.cellStyles == nil {
			e.cellStyles = map[cellKey]*css.Style{}
		}
		e.cellStyles[key] = st
	}
	own, had := e.styles[c.node]
	was := c.node.Made
	if had {
		e.styles[c.node] = st
	} else {
		c.node.Made = &made{style: st}
	}
	e.item = c.node
	box := e.layoutBlock(c.node, x, y, w, -1)
	if had {
		e.styles[c.node] = own
	} else {
		c.node.Made = was
	}
	if box != nil {
		if box.Style == st {
			box.Style = c.st
		}
		box.open()
		box.Merged = merged
		if box.W > w { // a column can be narrower than the padding of a cell in it
			box.W = w
		}
		if c.st.HideEmpty && !merged && len(box.Lines) == 0 && len(box.Children) == 0 && !e.holdsElement(c.node) {
			box.Bare = true
		}
	}
	return box
}

// holdsElement reports whether an element of n is shown, be it an empty one.
func (e *engine) holdsElement(n *dom.Node) bool {
	for _, c := range n.Children {
		if c.Type == dom.TypeElement && e.style(c).Display != "none" {
			return true
		}
	}
	return false
}

// rules notes the merged borders, which are painted over the cells. Where some
// meet, the strongest goes on and the others end at its side, as in Blink.
func (t *table) rules(b *Box, colX, rowY []float64) {
	rows, cols := len(t.rows), len(t.cols)
	none := new(tableEdge)
	across := func(r, c int) *tableEdge { // the border above row r, along column c
		if c < 0 || c >= cols {
			return none
		}
		return &t.across[r*cols+c]
	}
	down := func(r, c int) *tableEdge { // the one before column c, along row r
		if r < 0 || r >= rows {
			return none
		}
		return &t.down[r*(cols+1)+c]
	}
	// meet is what the borders at the corner above row r and before column c
	// leave to one of them: how far it goes past the corner, less than 0 if it
	// ends before it.
	meet := func(r, c int, isDown, end bool) float64 {
		before, after, above, below := across(r, c-1), across(r, c), down(r-1, c), down(r, c)
		alongWay, downWay := before.over(after), above.over(below)
		along, up := after, below
		if alongWay == 1 {
			along = before
		}
		if downWay == 1 {
			up = above
		}
		way, first, half := along.over(up), alongWay, up.w/2
		if isDown {
			way, first, half = -way, downWay, along.w/2
		}
		if end {
			first = -first
		}
		if way != -1 && first != 1 {
			return half
		}
		return -half
	}
	add := func(e *tableEdge, x0, y0, x1, y1 float64, isDown bool) {
		if b.Style.RTL {
			x0, x1 = colX[0]+colX[cols]-x1, colX[0]+colX[cols]-x0
		}
		b.Rules = append(b.Rules, Rule{X: x0 - b.X, Y: y0 - b.Y, W: x1 - x0, H: y1 - y0, Thick: e.w, Color: e.color, Style: e.style, Down: isDown})
	}
	for r := 0; r <= rows; r++ {
		for c := 0; c <= cols; c++ {
			if e := down(r, c); e.w > 0 && e.color.A > 0 {
				add(e, colX[c]-e.w/2, rowY[r]-meet(r, c, true, false), colX[c]+e.w/2, rowY[r+1]+meet(r+1, c, true, true), true)
			}
			if e := across(r, c); e.w > 0 && e.color.A > 0 {
				add(e, colX[c]-meet(r, c, false, false), rowY[r]-e.w/2, colX[c+1]+meet(r, c+1, false, true), rowY[r]+e.w/2, false)
			}
		}
	}
}

// Rule is a border that cells of a table share. X and Y are from the corner
// of the table's box.
type Rule struct {
	X, Y, W, H float64
	Thick      float64
	Color      color.NRGBA
	Style      css.LineStyle
	Down       bool
}
