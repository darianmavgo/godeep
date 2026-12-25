package layout

import (
	"strings"

	"godeep/pkg/web/css"
)

// gridCells is where the tracks of a grid are, from the corner of its content,
// for the elements out of the flow that are placed in it.
type gridCells struct {
	cols, rows         *gridLines
	colAt, rowAt, colW []float64
}

// edges are the ends of the area between the lines from and to. One that isn't
// said, or isn't there, is that of the padding box, from least to most.
func edges(lines *gridLines, from, to string, at, size []float64, least, most float64) (a, z float64) {
	start, end := -1, -1
	n := len(at)
	line := func(s, side string) int {
		l := parseGridLine(s)
		if l.span || l == (gridLine{}) {
			return -1
		}
		if i := lines.find(l, side); i >= 0 && i <= n {
			return i
		}
		return -1
	}
	start, end = line(from, "-start"), line(to, "-end")
	if l := parseGridLine(to); start >= 0 && l.span {
		_, span, _ := lines.place(from, to)
		if end = start + span; end > n {
			end = -1
		}
	} else if l := parseGridLine(from); end >= 0 && l.span {
		start, _, _ = lines.place(from, to)
	}
	if start >= 0 && end >= 0 && start > end {
		start, end = end, start
	} else if start == end {
		end = -1
	}
	a, z = least, most
	switch {
	case start >= 0 && start < n:
		a = at[start]
	case start == n && n > 0:
		a = at[n-1] + size[n-1]
	}
	switch {
	case end > 0:
		z = at[end-1] + size[end-1]
	case end == 0 && n > 0:
		z = at[0]
	}
	return a, max(a, z)
}

// placeInCells places c in its area of the grid b.
func (e *engine) placeInCells(b *Box, c *absChild) {
	st, cells := c.box.Style, b.cells
	bw, pad := b.BorderW, b.Pad
	rowH := b.GridRows()
	x0, x1 := edges(cells.cols, st.GridColumnStart, st.GridColumnEnd, cells.colAt, cells.colW, -pad[3], b.ContentW+pad[1])
	if b.Style.RTL {
		x0, x1 = edges(cells.cols, st.GridColumnStart, st.GridColumnEnd, cells.colAt, cells.colW, -pad[1], b.ContentW+pad[3])
		x0, x1 = b.ContentW-x1, b.ContentW-x0
	}
	y0, y1 := edges(cells.rows, st.GridRowStart, st.GridRowEnd, cells.rowAt, rowH, -pad[0], b.ContentH+pad[2])
	left, top := b.X+bw[3]+pad[3], b.Y+bw[0]+pad[0]
	if c.cell == b { // it goes by its area too where nothing says a place
		c.placed = true
		c.sx, c.sy, c.roomW, c.roomH = 0, 0, x1-x0, y1-y0
	} else if c.placed {
		c.sx, c.sy = c.sx+c.cornerX-x0, c.sy+c.cornerY-y0
	}
	c.cornerX, c.cornerY = x0, y0
	e.place(c, left+x0, top+y0, x1-x0, y1-y0)
}

// inCell is where a grid with the style in puts something of the style st, out
// of its flow, that has room: 0 for the left and the top, 1 for the other ends.
func inCell(in, st *css.Style) (x, y float64) {
	share := func(how string) float64 {
		switch strings.TrimPrefix(how, "safe ") {
		case "center":
			return 0.5
		case "flex-end":
			return 1
		}
		return 0
	}
	how := st.JustifySelf
	if how == "" || how == "auto" {
		how = in.JustifyItems
	}
	if how == "" || how == "stretch" || how == "normal" {
		how = "flex-start"
	}
	down := st.AlignSelf
	if down == "" || down == "auto" {
		down = in.AlignItems
	}
	return share(css.Across(how, in.RTL, st.RTL)), share(down)
}

// toRight moves an item of a grid that goes from right to left, and that
// nothing places, to the right end of its room from x.
func (e *engine) toRight(b *Box, x, room float64) {
	if b == nil || b.Anon || b.Style.Margin[3].Unit == css.UnitAuto || b.Style.Margin[1].Unit == css.UnitAuto {
		return
	}
	if d := x + room - b.Margin[1] - b.W - b.X; d != 0 {
		shiftBox(b, d, 0)
	}
}
