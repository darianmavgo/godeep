package sh

import (
	"fmt"
	"image"

	"godeep/kernel/vt"
)

// termPaint draws a terminal's screen into its window's pixels: the rows
// that changed, and those the cursor left or came to.
type termPaint struct {
	dk     *desktop
	st     *deskStyle
	pix    []byte
	stride int

	curX, curY int // where the cursor was drawn; curY is -1 for nowhere
	tableKey   string
	rows       int // drawn by the last draw
}

// draw returns the part of the window it painted. sa to sb is selected, if sel
// is set; a change of the selection makes every row dirty (vt.Invalidate).
func (tp *termPaint) draw(s vt.Screen, sel bool, sa, sb image.Point) (damage image.Rectangle) {
	st := tp.st
	ft := detectFrozenTable(s)
	key := ""
	if ft != nil {
		key = fmt.Sprintf("%s|%d|%d|%d|%v", ft.headerText, ft.headerVisRow, ft.dataStartVis, ft.dataEndVis, ft.pinned)
	}
	all := key != tp.tableKey
	tp.tableKey, tp.rows = key, 0
	cx, cy := s.CursorX, s.CursorY
	if !s.CursorOn {
		cx, cy = 0, -1
	}
	moved := cx != tp.curX || cy != tp.curY
	for y := range s.Rows {
		if !all && !s.Dirty[y] && !(moved && (y == cy || y == tp.curY)) {
			continue
		}
		cursorX := -1
		if y == cy {
			cursorX = cx
		}
		selX0, selX1 := -1, -1
		if sel && y >= sa.Y && y <= sb.Y {
			selX0 = 0
			if y == sa.Y {
				selX0 = sa.X
			}
			selX1 = len(s.Rows[y]) - 1
			if y == sb.Y {
				selX1 = sb.X
			}
		}
		cells, bg, header := s.Rows[y], st.bg, false
		if ft != nil {
			if ft.pinned && y == 0 {
				cells, bg, header = ft.header, st.head, true
				cursorX = -1
			} else if y == ft.headerVisRow {
				bg, header = st.head, true
			} else if y >= ft.dataStartVis && y <= ft.dataEndVis && (y-ft.headerVisRow-1)%2 == 1 {
				// Stripes follow the data rows, not the screen: they
				// stay put on the text as it scrolls.
				bg = st.stripe
			}
		}
		tp.dk.drawRowStyled(st, tp.pix, tp.stride, y, cells, cursorX, selX0, selX1, bg, header)
		tp.rows++
		ch := st.mono.Height
		damage = damage.Union(image.Rect(0, st.pad+y*ch, tp.stride/4, st.pad+(y+1)*ch))
	}
	tp.curX, tp.curY = cx, cy
	return damage
}
