package simplefb

import (
	"bytes"
	"fmt"
	"image"
	"strings"
	"sync"

	"golang.org/x/image/font/basicfont"

	"godeep/kernel/font"
	"godeep/kernel/vt"
)

// History is how many lines scrolled off the top the console keeps.
const History = 2000

// Tokyo Night palette matching apps/sh/desktop.go and kernel/wm.Night.
var (
	tnBackdropTop = [3]uint8{0x1f, 0x23, 0x35}
	tnBackdropBot = [3]uint8{0x10, 0x11, 0x1a}
	tnTitleBG     = [3]uint8{0x24, 0x28, 0x3b}
	tnTitleLine   = [3]uint8{0x29, 0x2e, 0x42}
	tnBorder      = [3]uint8{0x7a, 0xa2, 0xf7}
	tnShadow      = [3]uint8{0x08, 0x09, 0x0e}
	tnDotRed      = [3]uint8{0xf7, 0x76, 0x8e}
	tnDotYellow   = [3]uint8{0xe0, 0xaf, 0x68}
	tnDotGreen    = [3]uint8{0x9e, 0xce, 0x6a}
	tnMuted       = [3]uint8{0x56, 0x5f, 0x89}
	tnAccent      = [3]uint8{0x7a, 0xa2, 0xf7}

	tnBG     = [3]uint8{0x1a, 0x1b, 0x26}
	tnFG     = [3]uint8{0xc0, 0xca, 0xf5}
	tnCursor = [3]uint8{0xc0, 0xca, 0xf5}
	tnSelBG  = [3]uint8{0x36, 0x4a, 0x82}
	tnSelFG  = [3]uint8{0xc0, 0xca, 0xf5}
	tnANSI   = [16][3]uint8{
		{0x15, 0x16, 0x1e}, {0xf7, 0x76, 0x8e}, {0x9e, 0xce, 0x6a}, {0xe0, 0xaf, 0x68},
		{0x7a, 0xa2, 0xf7}, {0xbb, 0x9a, 0xf7}, {0x7d, 0xcf, 0xff}, {0xa9, 0xb1, 0xd6},
		{0x41, 0x48, 0x68}, {0xf7, 0x76, 0x8e}, {0x9e, 0xce, 0x6a}, {0xe0, 0xaf, 0x68},
		{0x7a, 0xa2, 0xf7}, {0xbb, 0x9a, 0xf7}, {0x7d, 0xcf, 0xff}, {0xc0, 0xca, 0xf5},
	}
)

// cellAttr stores per-cell SGR style alongside the rune text.
type cellAttr struct {
	fg, bg vt.Color
	attr   uint8
}

var defaultAttr = cellAttr{fg: vt.Default, bg: vt.Default}

// Console renders text onto a firmware framebuffer, keeping History lines of
// scrollback, mouse pointer, click-drag text selection, and ANSI colors.
//
// On full-sized screens (scale == 0), Console renders with anti-aliased Go
// Mono TrueType text, full 256/24-bit Tokyo Night colors, and window chrome
// matching the WM desktop terminal. On compact explicit-scale screens (unit
// tests), it uses the compact 7x13 bitmap grid.
//
// All methods are safe for concurrent use.
type Console struct {
	mu     sync.Mutex
	fb     *Framebuffer // where drawing goes: the screen, or a shadow while suspended
	screen *Framebuffer // the real framebuffer while suspended (display.go); nil otherwise

	dispOnce sync.Once
	disp     *display
	scale    int
	styled   bool       // true: Tokyo Night TrueType chrome + anti-aliased Go Mono
	mono     *font.Face // Go Mono (Regular/Bold) when styled
	ui       *font.Face // Go Regular for title bar when styled

	// Window & text viewport geometry (in pixels).
	winRect        image.Rectangle // outer window rect (inside border)
	titleH         int             // title bar height (0 when !styled)
	borderW        int             // border thickness (0 when !styled)
	shadowOff      int             // drop shadow offset (0 when !styled)
	textX0, textY0 int             // top-left pixel of cell (0, 0)

	cw, ch       int // character cell in pixels
	cols         int
	rows         int
	col, row     int // cursor, on screen
	fg, bg       uint32
	selFg, selBg uint32
	fgRGB, bgRGB [3]uint8
	selFgRGB     [3]uint8
	selBgRGB     [3]uint8

	lines [][]rune     // scrollback, then the screen (the last rows lines)
	attrs [][]cellAttr // parallel SGR attributes for each line
	base  int          // absolute number of lines[0]
	view  int          // lines scrolled back from the live screen

	ptrOn        bool // a pointer device has moved: draw the pointer
	ptrShown     bool
	px, py       int      // pointer hotspot, pixels
	under        []uint32 // pixels under the drawn pointer
	sel          bool     // selection active
	drag         bool     // a selection is being dragged out
	selA, selB   pos      // anchor and moving end (absolute line, column)
	ptrX0, ptrY0 int      // where the pointer was drawn

	// ANSI escapes (ansi.go): parser state, current pen attributes, and text cursor.
	esc       int // 0: text; 1: after ESC; 2: in CSI; 3: in OSC; 4: ESC in OSC
	escParams []byte
	reverse   bool
	pen       cellAttr
	cursorOn  bool
	curShown  bool
	curCol    int
	curRow    int

	// Write batches painting. deferPaint means the write scrolls by more
	// than one line: the text buffer is updated, then the visible screen
	// is drawn once. Otherwise dirty* is the cells to draw at the next
	// flush (one line of a log is a few cells plus one scroll, not a
	// cell redraw per character and a full-screen copy per line).
	deferPaint       bool
	dirtyLo, dirtyHi int
	dirtyC0, dirtyC1 int

	// splash is the boot screen while it is up (splash.go): the console is
	// suspended and draws off screen meanwhile.
	splash *splash
	// splashOwns: the splash suspended the console and nobody else has
	// since, so EndSplash must give the screen back (Resume). A compositor's
	// Suspend takes that over: its Show(nil) resumes.
	splashOwns bool
}

// pos is a character position in the whole text: absolute line, column.
type pos struct{ line, col int }

func (a pos) less(b pos) bool { return a.line < b.line || a.line == b.line && a.col < b.col }

var face = basicfont.Face7x13

// NewConsole clears the screen and returns a console on it. scale 0 selects
// the Tokyo Night TrueType console sized for the screen (matching the WM
// terminal); explicit scale > 0 on compact screens keeps the 7x13 bitmap grid.
func NewConsole(fb *Framebuffer, scale int) (*Console, error) {
	if err := fb.Validate(); err != nil {
		return nil, err
	}
	styled := scale <= 0 && fb.Width >= 480 && fb.Height >= 240
	if scale <= 0 {
		if styled {
			scale = max(1, fb.Width/1600)
		} else {
			scale = max(1, fb.Width/1200)
		}
	}

	c := &Console{
		fb:       fb,
		scale:    scale,
		fg:       fb.RGB(tnFG[0], tnFG[1], tnFG[2]),
		bg:       fb.RGB(tnBG[0], tnBG[1], tnBG[2]),
		selFg:    fb.RGB(tnSelFG[0], tnSelFG[1], tnSelFG[2]),
		selBg:    fb.RGB(tnSelBG[0], tnSelBG[1], tnSelBG[2]),
		fgRGB:    tnFG,
		bgRGB:    tnBG,
		selFgRGB: tnSelFG,
		selBgRGB: tnSelBG,
		pen:      defaultAttr,
	}

	if styled {
		mono, err1 := font.Mono(float64(15 * scale))
		ui, err2 := font.UI(float64(13 * scale))
		if err1 == nil && err2 == nil && mono.Advance > 0 && mono.Height > 0 {
			c.styled = true
			c.mono = mono
			c.ui = ui
			c.cw, c.ch = mono.Advance, mono.Height
			c.borderW = scale
			c.shadowOff = 6 * scale
			c.titleH = 28 * scale
			margin := 10 * scale
			pad := 10 * scale
			c.winRect = image.Rect(margin, margin, fb.Width-margin, fb.Height-margin)
			c.textX0 = c.winRect.Min.X + c.borderW + pad
			c.textY0 = c.winRect.Min.Y + c.borderW + c.titleH + pad
			availW := c.winRect.Max.X - c.borderW - pad - c.textX0
			availH := c.winRect.Max.Y - c.borderW - pad - c.textY0
			c.cols = availW / c.cw
			c.rows = availH / c.ch
			c.cursorOn = true
		}
	}
	if !c.styled {
		c.cw, c.ch = face.Advance*scale, face.Height*scale
		c.cols, c.rows = fb.Width/c.cw, fb.Height/c.ch
		c.winRect = image.Rect(0, 0, fb.Width, fb.Height)
	}
	if c.cols < 1 || c.rows < 1 {
		return nil, fmt.Errorf("simplefb: %dx%d is too small for text", fb.Width, fb.Height)
	}
	c.dirtyLo, c.dirtyHi = c.rows, -1
	for range c.rows {
		l, a := c.blank()
		c.lines = append(c.lines, l)
		c.attrs = append(c.attrs, a)
	}
	c.px, c.py = fb.Width/2, fb.Height/2
	c.paintChrome()
	c.showCursor()
	c.fb.Sync()
	return c, nil
}

func (c *Console) blank() ([]rune, []cellAttr) {
	l := make([]rune, c.cols)
	a := make([]cellAttr, c.cols)
	for i := range l {
		l[i] = ' '
		a[i] = defaultAttr
	}
	return l, a
}

// Size returns the console size in characters.
func (c *Console) Size() (cols, rows int) { return c.cols, c.rows }

// top is the index in lines of the live screen's first row.
func (c *Console) top() int { return len(c.lines) - c.rows }

// paintChrome paints the backdrop, window shadow/border, title bar, and inner
// terminal background (or a flat background in compact bitmap mode).
func (c *Console) paintChrome() {
	if !c.styled {
		c.fb.fill(0, c.fb.Height, c.bg)
		return
	}
	// 1. Subtle Tokyo Night desktop gradient (matches wm.Night).
	h := max(1, c.fb.Height-1)
	for y := 0; y < c.fb.Height; y++ {
		r := uint8(int(tnBackdropTop[0]) + (int(tnBackdropBot[0])-int(tnBackdropTop[0]))*y/h)
		g := uint8(int(tnBackdropTop[1]) + (int(tnBackdropBot[1])-int(tnBackdropTop[1]))*y/h)
		b := uint8(int(tnBackdropTop[2]) + (int(tnBackdropBot[2])-int(tnBackdropTop[2]))*y/h)
		c.fillRectRGB(image.Rect(0, y, c.fb.Width, y+1), [3]uint8{r, g, b})
	}
	// 2. Drop shadow behind the console window.
	if c.shadowOff > 0 {
		c.fillRectRGB(c.winRect.Add(image.Pt(c.shadowOff, c.shadowOff)), tnShadow)
	}
	// 3. Crisp Tokyo Night focused border around the window.
	c.fillRectRGB(c.winRect, tnBorder)
	inner := c.winRect.Inset(c.borderW)
	// 4. Inner terminal background (#1a1b26).
	c.fillRectRGB(inner, tnBG)
	// 5. Title bar.
	c.drawTitleBar()
}

func (c *Console) drawTitleBar() {
	if !c.styled {
		return
	}
	inner := c.winRect.Inset(c.borderW)
	bar := image.Rect(inner.Min.X, inner.Min.Y, inner.Max.X, inner.Min.Y+c.titleH)
	c.fillRectRGB(bar, tnTitleBG)
	// Hairline divider between title bar and terminal body.
	c.fillRectRGB(image.Rect(bar.Min.X, bar.Max.Y-c.scale, bar.Max.X, bar.Max.Y), tnTitleLine)

	// Three window indicator dots (Tokyo Night coral, amber, green).
	dotR := 4 * c.scale
	dotY := bar.Min.Y + c.titleH/2
	dotX := bar.Min.X + 14*c.scale
	for i, col := range [3][3]uint8{tnDotRed, tnDotYellow, tnDotGreen} {
		c.fillCircleRGB(dotX+i*(18*c.scale), dotY, dotR, col)
	}

	// Title text (Go Regular, anti-aliased).
	title := "godeep · console"
	ty := bar.Min.Y + (c.titleH-c.ui.Height)/2
	tx := dotX + 3*(18*c.scale) + 4*c.scale
	c.drawStringUI(bar, tx, ty, title, tnFG, tnTitleBG)

	// Right-aligned status badge: scrollback indicator when scrolled, else geometry.
	right := fmt.Sprintf("%dx%d · Tokyo Night", c.cols, c.rows)
	rightCol := tnMuted
	if c.view > 0 {
		right = fmt.Sprintf("SCROLL -%d", c.view)
		rightCol = tnAccent
	}
	rw := c.ui.Width(right)
	rx := bar.Max.X - rw - 12*c.scale
	if rx > tx+c.ui.Width(title)+16*c.scale {
		c.drawStringUI(bar, rx, ty, right, rightCol, tnTitleBG)
	}
}

func (c *Console) fillRectRGB(r image.Rectangle, rgb [3]uint8) {
	r = r.Intersect(image.Rect(0, 0, c.fb.Width, c.fb.Height))
	if r.Empty() {
		return
	}
	px := c.fb.RGB(rgb[0], rgb[1], rgb[2])
	if c.fb.Format == X8R8G8B8 {
		px |= 0xff << 24
	}
	c.fb.fillRect(r.Min.X, r.Min.Y, r.Max.X, r.Max.Y, px)
}

func (c *Console) fillCircleRGB(cx, cy, rad int, rgb [3]uint8) {
	px := c.fb.RGB(rgb[0], rgb[1], rgb[2])
	r2 := rad * rad
	for dy := -rad; dy <= rad; dy++ {
		y := cy + dy
		if y < 0 || y >= c.fb.Height {
			continue
		}
		for dx := -rad; dx <= rad; dx++ {
			x := cx + dx
			if x < 0 || x >= c.fb.Width {
				continue
			}
			if dx*dx+dy*dy <= r2 {
				c.fb.set(x, y, px)
			}
		}
	}
}

func blend8(dst, src uint8, a uint32) uint8 {
	return uint8((uint32(src)*a + uint32(dst)*(255-a) + 127) / 255)
}

func (c *Console) drawGlyphFace(f *font.Face, clip image.Rectangle, x, y int, r rune, st font.Style, fg, bg [3]uint8) int {
	mask, off, adv := f.Raster(r, st)
	if mask == nil {
		return adv
	}
	at := image.Pt(x, y+f.Ascent).Add(off)
	dst := mask.Bounds().Add(at).Intersect(clip).Intersect(image.Rect(0, 0, c.fb.Width, c.fb.Height))
	if dst.Empty() {
		return adv
	}
	if c.fb.Format == X8R8G8B8 {
		for py := dst.Min.Y; py < dst.Max.Y; py++ {
			mrow := mask.Pix[(py-at.Y)*mask.Stride:]
			prow := c.fb.Pix[py*c.fb.Stride:]
			for px := dst.Min.X; px < dst.Max.X; px++ {
				a := uint32(mrow[px-at.X])
				if a == 0 {
					continue
				}
				p := prow[4*px : 4*px+4]
				if a == 0xff {
					p[0], p[1], p[2], p[3] = fg[2], fg[1], fg[0], 0xff
					continue
				}
				p[0] = blend8(bg[2], fg[2], a)
				p[1] = blend8(bg[1], fg[1], a)
				p[2] = blend8(bg[0], fg[0], a)
				p[3] = 0xff
			}
		}
		return adv
	}
	fgPx := c.fb.RGB(fg[0], fg[1], fg[2])
	for py := dst.Min.Y; py < dst.Max.Y; py++ {
		mrow := mask.Pix[(py-at.Y)*mask.Stride:]
		for px := dst.Min.X; px < dst.Max.X; px++ {
			a := uint32(mrow[px-at.X])
			if a == 0 {
				continue
			}
			if a == 0xff {
				c.fb.set(px, py, fgPx)
				continue
			}
			c.fb.set(px, py, c.fb.RGB(
				blend8(bg[0], fg[0], a),
				blend8(bg[1], fg[1], a),
				blend8(bg[2], fg[2], a),
			))
		}
	}
	return adv
}

func (c *Console) drawStringUI(clip image.Rectangle, x, y int, s string, fg, bg [3]uint8) {
	for _, r := range s {
		x += c.drawGlyphFace(c.ui, clip, x, y, r, font.Regular, fg, bg)
	}
}

func (c *Console) cellColors(ca cellAttr, rev, sel, cursor bool) (fg, bg [3]uint8) {
	if sel {
		return c.selFgRGB, c.selBgRGB
	}
	fg = vt.Palette(ca.fg, &tnANSI, c.fgRGB)
	if ca.attr&vt.Bold != 0 && ca.fg < 8 {
		fg = tnANSI[ca.fg+8]
	}
	bg = vt.Palette(ca.bg, &tnANSI, c.bgRGB)
	if rev || ca.attr&vt.Reverse != 0 {
		fg, bg = bg, fg
	}
	if cursor {
		fg, bg = c.bgRGB, tnCursor
	}
	return fg, bg
}

func (c *Console) glyph(r rune, ca cellAttr, col, row int, sel, cursor bool) {
	rev := r&revBit != 0
	r &^= revBit
	fgRGB, bgRGB := c.cellColors(ca, rev, sel, cursor)
	x0, y0 := c.textX0+col*c.cw, c.textY0+row*c.ch

	if c.styled {
		cellRect := image.Rect(x0, y0, x0+c.cw, y0+c.ch)
		c.fillRectRGB(cellRect, bgRGB)
		if r != ' ' && r != 0 {
			st := font.Regular
			if ca.attr&vt.Bold != 0 {
				st = font.Bold
			}
			c.drawGlyphFace(c.mono, cellRect, x0, y0, r, st, fgRGB, bgRGB)
		}
		if ca.attr&vt.Underline != 0 {
			u := max(1, c.scale)
			c.fillRectRGB(image.Rect(x0, y0+c.mono.Ascent+2*u, x0+c.cw, y0+c.mono.Ascent+3*u), fgRGB)
		}
		return
	}

	fg, bg := c.fb.RGB(fgRGB[0], fgRGB[1], fgRGB[2]), c.fb.RGB(bgRGB[0], bgRGB[1], bgRGB[2])
	c.fb.fillRect(x0, y0, x0+c.cw, y0+c.ch, bg)
	idx := -1
	for _, rg := range face.Ranges {
		if r >= rg.Low && r < rg.High {
			idx = rg.Offset + int(r-rg.Low)
			break
		}
	}
	if idx < 0 {
		idx = 0 // the font's placeholder glyph
	}
	for gy := 0; gy < face.Height; gy++ {
		for gx := 0; gx < face.Width; gx++ {
			if face.Mask.At(gx, idx*face.Height+gy) == nil || !alpha(face, gx, idx*face.Height+gy) {
				continue
			}
			for sy := 0; sy < c.scale; sy++ {
				for sx := 0; sx < c.scale; sx++ {
					c.fb.set(x0+gx*c.scale+sx, y0+gy*c.scale+sy, fg)
				}
			}
		}
	}
}

func alpha(f *basicfont.Face, x, y int) bool {
	_, _, _, a := f.Mask.At(x, y).RGBA()
	return a > 0x7fff
}

// cell draws one character of the visible screen from the text.
func (c *Console) cell(col, row int) {
	i := c.top() - c.view + row
	sel := c.selected(pos{c.base + i, col})
	c.glyph(c.lines[i][col], c.attrs[i][col], col, row, sel, false)
}

func (c *Console) drawRow(row int) {
	i := c.top() - c.view + row
	if c.plainRow(i) {
		// One rectangle for the row, then ink only where there is a
		// character. A blank row scrolled in at the bottom used to
		// repaint every cell a pixel at a time.
		y0 := c.textY0 + row*c.ch
		c.fillRectRGB(image.Rect(c.textX0, y0, c.textX0+c.cols*c.cw, y0+c.ch), c.bgRGB)
		line := c.lines[i]
		for col := 0; col < c.cols; col++ {
			r := line[col]
			if r != ' ' && r != 0 {
				c.glyph(r, defaultAttr, col, row, false, false)
			}
		}
		return
	}
	for col := 0; col < c.cols; col++ {
		c.cell(col, row)
	}
}

// plainRow is a row with the default pen, no reverse cells and no selection,
// so its background is one colour.
func (c *Console) plainRow(i int) bool {
	if i < 0 || i >= len(c.lines) {
		return false
	}
	if c.rowSelected(i) {
		return false
	}
	for _, a := range c.attrs[i] {
		if a != defaultAttr {
			return false
		}
	}
	for _, r := range c.lines[i] {
		if r&revBit != 0 {
			return false
		}
	}
	return true
}

func (c *Console) rowSelected(i int) bool {
	if !c.sel {
		return false
	}
	line := c.base + i
	a, b := c.selA, c.selB
	if b.less(a) {
		a, b = b, a
	}
	return line >= a.line && line <= b.line
}

func (c *Console) redraw() {
	for row := 0; row < c.rows; row++ {
		c.drawRow(row)
	}
}

// shiftRows moves the text area's pixels up (n > 0) or down by n rows.
func (c *Console) shiftRows(n int) {
	if !c.styled {
		line := c.ch * c.fb.Stride
		used := c.rows * line
		if n > 0 {
			copy(c.fb.Pix[:used-n*line], c.fb.Pix[n*line:used])
			c.fb.touch(0, used-n*line)
		} else {
			copy(c.fb.Pix[-n*line:used], c.fb.Pix[:used+n*line])
			c.fb.touch(-n*line, used+n*line)
		}
		return
	}
	bpp := c.fb.bpp()
	xOff := c.textX0 * bpp
	rowBytes := c.cols * c.cw * bpp
	totalH := c.rows * c.ch
	shiftPx := n * c.ch
	if shiftPx > 0 {
		for y := 0; y < totalH-shiftPx; y++ {
			dst := (c.textY0+y)*c.fb.Stride + xOff
			src := (c.textY0+y+shiftPx)*c.fb.Stride + xOff
			copy(c.fb.Pix[dst:dst+rowBytes], c.fb.Pix[src:src+rowBytes])
		}
		if totalH > shiftPx {
			c.fb.touch(c.textY0*c.fb.Stride+xOff, (totalH-shiftPx-1)*c.fb.Stride+rowBytes)
		}
	} else if shiftPx < 0 {
		d := -shiftPx
		for y := totalH - 1; y >= d; y-- {
			dst := (c.textY0+y)*c.fb.Stride + xOff
			src := (c.textY0+y-d)*c.fb.Stride + xOff
			copy(c.fb.Pix[dst:dst+rowBytes], c.fb.Pix[src:src+rowBytes])
		}
		if totalH > d {
			c.fb.touch((c.textY0+d)*c.fb.Stride+xOff, (totalH-d-1)*c.fb.Stride+rowBytes)
		}
	}
}

// scrollLine keeps the cursor on the last row and appends a blank line to
// the text. It does not move pixels.
func (c *Console) scrollLine() {
	c.row = c.rows - 1
	l, a := c.blank()
	c.lines = append(c.lines, l)
	c.attrs = append(c.attrs, a)
	if drop := len(c.lines) - c.rows - History; drop > 0 {
		c.lines = append(c.lines[:0:0], c.lines[drop:]...)
		c.attrs = append(c.attrs[:0:0], c.attrs[drop:]...)
		c.base += drop
		if c.sel && min(c.selA.line, c.selB.line) < c.base {
			c.sel = false // scrolled out of history
		}
	}
}

func (c *Console) newline() {
	c.col = 0
	if c.row++; c.row < c.rows {
		return
	}
	if !c.deferPaint {
		// Paint the line that is about to leave the bottom, then slide
		// the pixels up once. The new blank row is drawn by the flush
		// after this write (or by the next characters on it).
		c.flushDirty()
		c.shiftRows(1)
	}
	c.scrollLine()
	if !c.deferPaint {
		c.markRow(c.rows - 1)
	}
}

func (c *Console) markCell(row, col int) {
	if c.deferPaint || row < 0 || row >= c.rows || col < 0 || col >= c.cols {
		return
	}
	if c.dirtyHi < c.dirtyLo {
		c.dirtyLo, c.dirtyHi = row, row
		c.dirtyC0, c.dirtyC1 = col, col+1
		return
	}
	if row < c.dirtyLo {
		c.dirtyLo = row
	}
	if row > c.dirtyHi {
		c.dirtyHi = row
	}
	if c.dirtyLo == c.dirtyHi {
		if col < c.dirtyC0 {
			c.dirtyC0 = col
		}
		if col+1 > c.dirtyC1 {
			c.dirtyC1 = col + 1
		}
	}
}

func (c *Console) markRow(row int) {
	c.markCell(row, 0)
	c.markCell(row, c.cols-1)
}

func (c *Console) flushDirty() {
	if c.dirtyHi < c.dirtyLo {
		return
	}
	full := c.dirtyC0 == 0 && c.dirtyC1 == c.cols
	if c.dirtyLo == c.dirtyHi && !full {
		for col := c.dirtyC0; col < c.dirtyC1; col++ {
			c.cell(col, c.dirtyLo)
		}
	} else if c.dirtyLo == c.dirtyHi {
		c.drawRow(c.dirtyLo)
	} else {
		for row := c.dirtyLo; row <= c.dirtyHi; row++ {
			c.drawRow(row)
		}
	}
	c.dirtyLo, c.dirtyHi = c.rows, -1
}

// Write draws text. It understands \n, \r, \b, \t and ANSI escape sequences.
// Output returns a scrolled-back view to the live screen.
//
// Characters land in the text buffer first. A single line paints its cells
// once and, if the screen scrolls, copies the framebuffer once. A multi-line
// write (the boot log) paints the visible screen once at the end.
func (c *Console) Write(p []byte) (int, error) {
	defer c.splashWrote(p) // after the text is in, with c.mu free
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.fb.Sync()
	c.hidePointer()
	defer c.showPointer()
	c.hideCursor()
	defer c.showCursor()
	if c.view != 0 {
		c.view = 0
		c.drawTitleBar()
		c.redraw()
	}
	c.deferPaint = bytes.Count(p, []byte{'\n'}) > 1
	defer func() { c.deferPaint = false }()
	put := func(r rune) {
		if c.reverse {
			r |= revBit
		}
		idx := c.top() + c.row
		c.lines[idx][c.col] = r
		c.attrs[idx][c.col] = c.pen
		c.markCell(c.row, c.col)
		c.col++
	}
	for _, b := range string(p) {
		if c.esc != 0 || b == 0x1b {
			c.escape(b)
			continue
		}
		switch b {
		case '\n':
			c.newline()
		case '\r':
			c.col = 0
		case '\b':
			if c.col > 0 {
				c.col--
			}
		case '\t':
			for c.col%8 != 7 && c.col < c.cols-1 {
				put(' ')
			}
			put(' ')
		default:
			if b < 0x20 {
				continue
			}
			if c.col >= c.cols {
				c.newline()
			}
			put(b)
		}
	}
	if c.deferPaint {
		c.redraw()
	} else {
		c.flushDirty()
	}
	return len(p), nil
}

// ScrollView scrolls the view n lines back into history (n < 0: forward),
// within what's there. It returns the new distance from the live screen.
func (c *Console) ScrollView(n int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.fb.Sync()
	v := min(max(c.view+n, 0), c.top())
	d := v - c.view
	if d == 0 {
		return v
	}
	c.hidePointer()
	defer c.showPointer()
	c.hideCursor()
	defer c.showCursor()
	c.view = v
	c.drawTitleBar()
	if d >= c.rows || -d >= c.rows {
		c.redraw()
		return v
	}
	// Scrolling back moves the text down: new (older) rows appear on top.
	c.shiftRows(-d)
	if d > 0 {
		for row := 0; row < d; row++ {
			c.drawRow(row)
		}
	} else {
		for row := c.rows + d; row < c.rows; row++ {
			c.drawRow(row)
		}
	}
	return v
}

// ---- pointer ----

// The pointer: an arrow, '#' outline and '.' fill, hotspot top left.
var arrow = []string{
	"#",
	"##",
	"#.#",
	"#..#",
	"#...#",
	"#....#",
	"#.....#",
	"#......#",
	"#.......#",
	"#........#",
	"#.....#####",
	"#..#..#",
	"#.# #..#",
	"##  #..#",
	"#    #..#",
	"     #..#",
	"      ##",
}

func (c *Console) ptrScale() int { return max(1, c.scale) }

// hidePointer restores the pixels under the pointer (before drawing text).
func (c *Console) hidePointer() {
	if !c.ptrShown {
		return
	}
	s, i := c.ptrScale(), 0
	for ay, line := range arrow {
		for ax := range line {
			if line[ax] == ' ' {
				continue
			}
			for sy := 0; sy < s; sy++ {
				for sx := 0; sx < s; sx++ {
					x, y := c.ptrX0+ax*s+sx, c.ptrY0+ay*s+sy
					if x < c.fb.Width && y < c.fb.Height {
						c.fb.set(x, y, c.under[i])
					}
					i++
				}
			}
		}
	}
	c.ptrShown = false
}

// showPointer saves the pixels under the pointer and draws it.
func (c *Console) showPointer() {
	if !c.ptrOn || c.ptrShown {
		return
	}
	s := c.ptrScale()
	c.under = c.under[:0]
	black, white := c.fb.RGB(0x08, 0x09, 0x0e), c.fb.RGB(0xf0, 0xf4, 0xff)
	c.ptrX0, c.ptrY0 = c.px, c.py
	for ay, line := range arrow {
		for ax := range line {
			if line[ax] == ' ' {
				continue
			}
			v := white
			if line[ax] == '#' {
				v = black
			}
			for sy := 0; sy < s; sy++ {
				for sx := 0; sx < s; sx++ {
					x, y := c.px+ax*s+sx, c.py+ay*s+sy
					if x < c.fb.Width && y < c.fb.Height {
						c.under = append(c.under, c.fb.get(x, y))
						c.fb.set(x, y, v)
					} else {
						c.under = append(c.under, 0) // keeps hidePointer's indices aligned
					}
				}
			}
		}
	}
	c.ptrShown = true
}

// MovePointer moves the pointer by dx, dy pixels, within the screen, and
// shows it (it stays hidden until a pointing device first moves).
func (c *Console) MovePointer(dx, dy int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	oldY := c.py
	c.hidePointer()
	c.ptrOn = true
	c.px = min(max(c.px+dx, 0), c.fb.Width-1)
	c.py = min(max(c.py+dy, 0), c.fb.Height-1)
	drag := c.sel && c.dragging()
	if drag {
		c.extend(c.pointerPos())
	}
	c.showPointer()
	if drag {
		c.fb.Sync()
		return
	}
	s := c.ptrScale()
	top, bot := oldY, c.py
	if bot < top {
		top, bot = bot, top
	}
	c.fb.SyncRect(0, top, c.fb.Width, bot+len(arrow)*s)
}

// PointTo moves the pointer to a position given as a fraction of the
// screen (x, y in 0..max: an absolute pointing device), and shows it.
func (c *Console) PointTo(x, y, max int) {
	if max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	oldY := c.py
	c.hidePointer()
	c.ptrOn = true
	c.px = min(max0(x)*(c.fb.Width-1)/max, c.fb.Width-1)
	c.py = min(max0(y)*(c.fb.Height-1)/max, c.fb.Height-1)
	drag := c.sel && c.dragging()
	if drag {
		c.extend(c.pointerPos())
	}
	c.showPointer()
	if drag {
		c.fb.Sync()
		return
	}
	s := c.ptrScale()
	top, bot := oldY, c.py
	if bot < top {
		top, bot = bot, top
	}
	c.fb.SyncRect(0, top, c.fb.Width, bot+len(arrow)*s)
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// Pointer returns the pointer's position in pixels and whether it's shown.
func (c *Console) Pointer() (x, y int, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.px, c.py, c.ptrOn
}

// pointerPos is the character under the pointer.
func (c *Console) pointerPos() pos {
	row := min(max(0, c.py-c.textY0)/c.ch, c.rows-1)
	col := min(max(0, c.px-c.textX0)/c.cw, c.cols-1)
	return pos{c.base + c.top() - c.view + row, col}
}

// ---- selection ----

// dragging is true between SelectStart and SelectEnd.
func (c *Console) dragging() bool { return c.drag }

func (c *Console) selected(p pos) bool {
	if !c.sel {
		return false
	}
	a, b := c.selA, c.selB
	if b.less(a) {
		a, b = b, a
	}
	return !p.less(a) && !b.less(p)
}

// redrawLines redraws the visible rows showing absolute lines l0..l1.
func (c *Console) redrawLines(l0, l1 int) {
	if l1 < l0 {
		l0, l1 = l1, l0
	}
	first := c.base + c.top() - c.view
	for row := max(l0-first, 0); row <= min(l1-first, c.rows-1); row++ {
		c.drawRow(row)
	}
}

// extend moves the selection's end to p, redrawing what changed.
func (c *Console) extend(p pos) {
	old := c.selB
	c.selB = p
	c.redrawLines(min(old.line, p.line), max(old.line, p.line))
}

// SelectAll highlights every line the console is holding and returns that
// text. Cmd+A on the console.
func (c *Console) SelectAll() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.fb.Sync()
	c.hidePointer()
	defer c.showPointer()
	if len(c.lines) == 0 {
		return ""
	}
	c.clearSelection()
	c.sel = true
	c.selA = pos{line: c.base, col: 0}
	c.selB = pos{line: c.base + len(c.lines) - 1, col: c.cols - 1}
	c.redrawLines(c.selA.line, c.selB.line)
	return c.selectionText()
}

// SelectStart starts a selection at the pointer (dropping any old one).
func (c *Console) SelectStart() {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.fb.Sync()
	c.hidePointer()
	defer c.showPointer()
	c.clearSelection()
	p := c.pointerPos()
	c.sel, c.drag, c.selA, c.selB = true, true, p, p
	c.redrawLines(p.line, p.line)
}

// SelectEnd finishes a selection and returns its text. A click without
// movement selects nothing (and clears).
func (c *Console) SelectEnd() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.fb.Sync()
	c.hidePointer()
	defer c.showPointer()
	c.drag = false
	if !c.sel {
		return ""
	}
	if c.selA == c.selB {
		c.clearSelection()
		return ""
	}
	return c.selectionText()
}

// ClearSelection removes the selection's highlight.
func (c *Console) ClearSelection() {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.fb.Sync()
	c.hidePointer()
	defer c.showPointer()
	c.clearSelection()
}

func (c *Console) clearSelection() {
	if !c.sel {
		return
	}
	c.sel, c.drag = false, false
	c.redrawLines(c.selA.line, c.selB.line)
}

// selectionText is the selected text: lines without trailing blanks,
// joined with newlines.
func (c *Console) selectionText() string {
	a, b := c.selA, c.selB
	if b.less(a) {
		a, b = b, a
	}
	var out []string
	for l := max(a.line, c.base); l <= b.line && l-c.base < len(c.lines); l++ {
		line := c.lines[l-c.base]
		c0, c1 := 0, c.cols-1
		if l == a.line {
			c0 = a.col
		}
		if l == b.line {
			c1 = b.col
		}
		seg := make([]rune, 0, c1+1-c0)
		for _, r := range line[c0 : c1+1] {
			seg = append(seg, r&^revBit)
		}
		out = append(out, strings.TrimRight(string(seg), " "))
	}
	return strings.Join(out, "\n")
}

// Status is the lsdev view: size, history, view, pointer, selection.
func (c *Console) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := fmt.Sprintf("%dx%d text (%dx%d px), %d lines of history", c.cols, c.rows, c.fb.Width, c.fb.Height, c.top())
	if c.view > 0 {
		s += fmt.Sprintf(", viewing %d back", c.view)
	}
	if c.ptrOn {
		s += fmt.Sprintf(", pointer at %d,%d", c.px, c.py)
	} else {
		s += ", no pointer yet"
	}
	if c.sel {
		s += fmt.Sprintf(", %d characters selected", len(c.selectionText()))
	}
	switch {
	case c.splash != nil:
		s += ", boot screen up (the text is off screen)"
	case c.screen != nil:
		s += ", screen lent to a compositor"
	}
	return s
}
