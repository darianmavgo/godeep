package simplefb

import (
	"strconv"
	"strings"

	"godeep/kernel/vt"
)

// The console understands ECMA-48 / ANSI sequences used by shells, editors,
// and colored CLI output:
//
//	ESC [ row ; col H   (or f) move the cursor (1-based; default 1;1)
//	ESC [ n A/B/C/D     cursor up/down/right/left
//	ESC [ 2 J           clear the screen (0 J: from the cursor on)
//	ESC [ K             erase to the end of the line (1/2 K: start/whole line)
//	ESC [ ... m         SGR: reset, bold, underline, reverse, 16/256/24-bit colors
//	ESC [ ? 25 h / l    show / hide the text cursor
//	ESC ] ... BEL/ST    OSC sequences (consumed cleanly)
//
// Anything else is swallowed whole.

// revBit marks a reverse-video cell in the stored text.
const revBit = 1 << 30

// escape feeds one character of an escape sequence (the first is ESC).
func (c *Console) escape(r rune) {
	switch c.esc {
	case 0:
		c.esc, c.escParams = 1, c.escParams[:0]
	case 1:
		switch r {
		case '[':
			c.esc = 2
		case ']':
			c.esc = 3
		default:
			c.esc = 0 // ESC x: two-character sequence, ignored
		}
	case 2:
		if r >= 0x40 && r <= 0x7e {
			c.esc = 0
			c.csi(string(c.escParams), byte(r))
		} else if len(c.escParams) < 64 {
			c.escParams = append(c.escParams, byte(r))
		}
	case 3: // OSC ... BEL or ESC \
		if r == 0x07 {
			c.esc = 0
		} else if r == 0x1b {
			c.esc = 4
		}
	case 4:
		c.esc = 0
	}
}

func (c *Console) csi(params string, final byte) {
	private := strings.HasPrefix(params, "?")
	params = strings.TrimPrefix(params, "?")
	var n []int
	for _, f := range strings.Split(params, ";") {
		v, err := strconv.Atoi(f)
		if err != nil {
			v = 0
		}
		n = append(n, v)
	}
	arg := func(i, def int) int {
		if i < len(n) && n[i] > 0 {
			return n[i]
		}
		return def
	}
	if private {
		if params == "25" && (final == 'h' || final == 'l') {
			c.cursorOn = final == 'h'
		}
		return
	}
	switch final {
	case 'H', 'f':
		c.row = min(arg(0, 1), c.rows) - 1
		c.col = min(arg(1, 1), c.cols) - 1
	case 'A':
		c.row = max(c.row-arg(0, 1), 0)
	case 'B':
		c.row = min(c.row+arg(0, 1), c.rows-1)
	case 'C':
		c.col = min(c.col+arg(0, 1), c.cols-1)
	case 'D':
		c.col = max(min(c.col, c.cols-1)-arg(0, 1), 0)
	case 'J':
		from := 0
		switch n[0] {
		case 0:
			c.clearCells(c.row, min(c.col, c.cols), c.cols)
			from = c.row + 1
		case 2, 3:
		default:
			return
		}
		for row := from; row < c.rows; row++ {
			c.clearCells(row, 0, c.cols)
		}
	case 'K':
		switch n[0] {
		case 0:
			c.clearCells(c.row, min(c.col, c.cols), c.cols)
		case 1:
			c.clearCells(c.row, 0, min(c.col+1, c.cols))
		case 2:
			c.clearCells(c.row, 0, c.cols)
		}
	case 'm':
		c.sgr(n)
	}
}

func (c *Console) sgr(n []int) {
	for i := 0; i < len(n); i++ {
		v := n[i]
		switch {
		case v == 0:
			c.reverse = false
			c.pen = defaultAttr
		case v == 1:
			c.pen.attr |= vt.Bold
		case v == 4:
			c.pen.attr |= vt.Underline
		case v == 7:
			c.reverse = true
		case v == 22:
			c.pen.attr &^= vt.Bold
		case v == 24:
			c.pen.attr &^= vt.Underline
		case v == 27:
			c.reverse = false
		case v >= 30 && v <= 37:
			c.pen.fg = vt.Color(v - 30)
		case v == 38:
			if i+2 < len(n) && n[i+1] == 5 {
				c.pen.fg = vt.Color(n[i+2] & 0xff)
				i += 2
			} else if i+4 < len(n) && n[i+1] == 2 {
				c.pen.fg = vt.RGB(uint8(n[i+2]), uint8(n[i+3]), uint8(n[i+4]))
				i += 4
			}
		case v == 39:
			c.pen.fg = vt.Default
		case v >= 40 && v <= 47:
			c.pen.bg = vt.Color(v - 40)
		case v == 48:
			if i+2 < len(n) && n[i+1] == 5 {
				c.pen.bg = vt.Color(n[i+2] & 0xff)
				i += 2
			} else if i+4 < len(n) && n[i+1] == 2 {
				c.pen.bg = vt.RGB(uint8(n[i+2]), uint8(n[i+3]), uint8(n[i+4]))
				i += 4
			}
		case v == 49:
			c.pen.bg = vt.Default
		case v >= 90 && v <= 97:
			c.pen.fg = vt.Color(v - 90 + 8)
		case v >= 100 && v <= 107:
			c.pen.bg = vt.Color(v - 100 + 8)
		}
	}
}

// clearCells blanks columns c0..c1-1 of a screen row.
func (c *Console) clearCells(row, c0, c1 int) {
	idx := c.top() + row
	line := c.lines[idx]
	attrs := c.attrs[idx]
	for col := c0; col < c1; col++ {
		if line[col] != ' ' || attrs[col] != defaultAttr {
			line[col] = ' '
			attrs[col] = defaultAttr
			c.cell(col, row)
		}
	}
}

// The text cursor is drawn as an inverted block cell on the live screen.
func (c *Console) showCursor() {
	if !c.cursorOn || c.view != 0 {
		return
	}
	col, row := min(c.col, c.cols-1), c.row
	idx := c.top() + row
	r := c.lines[idx][col]
	if c.styled {
		c.glyph(r, c.attrs[idx][col], col, row, false, true)
	} else {
		c.glyph(r^revBit, c.attrs[idx][col], col, row, false, false)
	}
	c.curShown, c.curCol, c.curRow = true, col, row
}

func (c *Console) hideCursor() {
	if c.curShown {
		c.curShown = false
		c.cell(c.curCol, c.curRow)
	}
}
