// Package vt is a terminal emulator's core: it parses what programs write
// (text, UTF-8, the xterm subset of ECMA-48 escapes full-screen programs
// use) into a grid of cells, and keeps scrollback. It draws nothing:
// a renderer (apps/sh's desktop terminals) reads the cells through
// View and redraws the rows marked dirty.
//
// Supported: CR, LF (also returns the carriage, as godeep's shell writes
// bare "\n"), BS, TAB, BEL (ignored); ESC 7/8 (save/restore cursor),
// D/E/M (index, next line, reverse index), c (reset); CSI A-G, H/f, d,
// J, K, L, M, P, @, X, S, T, m (SGR: bold, underline, reverse, 16 and 256
// colors, 24-bit color), r (scroll region), s/u, ?25 h/l (cursor),
// ?1049/?1047/?47 h/l (alternate screen), ?7 h/l (autowrap); OSC 0/2
// (title). Anything else is consumed and ignored.
//
// A Term is safe for concurrent use: the shell writes from its goroutines
// while the renderer reads.
package vt

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Color is a cell color: Default, an indexed color (0-255: the 16 ANSI
// colors, the 6x6x6 cube, the gray ramp), or 24-bit RGB (RGB flag).
type Color uint32

const (
	Default Color = 1 << 31
	RGBFlag Color = 1 << 30
)

// RGB makes a 24-bit color.
func RGB(r, g, b uint8) Color { return RGBFlag | Color(r)<<16 | Color(g)<<8 | Color(b) }

// Attribute bits.
const (
	Bold      = 1 << 0
	Underline = 1 << 1
	Reverse   = 1 << 2
	Italic    = 1 << 3
)

// Cell is one character position.
type Cell struct {
	R      rune // 0 or ' ' for blank
	FG, BG Color
	Attr   uint8
}

// History is how many lines scrolled off the top a Term keeps.
const History = 2000

// Term is a terminal screen.
type Term struct {
	mu         sync.Mutex
	cols, rows int
	main, alt         [][]Cell // the screens; cur points at one
	cur               *[][]Cell
	mainWrap, altWrap []bool // per-row soft-wrap flag (true if row wrapped onto next row)
	curWrap           *[]bool
	hist              [][]Cell // scrollback of the main screen
	histWrap          []bool   // soft-wrap flag for each row in hist
	x, y       int
	wrapNext   bool // xterm's deferred wrap: the next printable goes to the next line
	pen        Cell // attributes for new text
	savedX     int
	savedY     int
	savedPen   Cell
	top, bot   int // scroll region, inclusive rows
	cursorOn   bool
	autowrap   bool
	title      string
	dirty      []bool
	changed    chan struct{}
	writes     uint64 // Write calls: output, as opposed to Invalidate or Resize

	// parser
	state  int
	params []byte
	inter  byte // '?' or '>' private marker
	osc    []byte
	utf    []byte // a partial UTF-8 sequence
}

const (
	stGround = iota
	stEsc
	stCSI
	stOSC
	stOSCEsc  // ESC inside an OSC (ST is ESC \)
	stCharset // ESC ( X etc.: one more byte
)

// New returns a cols x rows terminal.
func New(cols, rows int) *Term {
	t := &Term{cols: max(1, cols), rows: max(1, rows), changed: make(chan struct{}, 1), cursorOn: true, autowrap: true}
	t.pen = Cell{R: ' ', FG: Default, BG: Default}
	t.main = t.blankScreen()
	t.mainWrap = make([]bool, t.rows)
	t.alt = t.blankScreen()
	t.altWrap = make([]bool, t.rows)
	t.cur = &t.main
	t.curWrap = &t.mainWrap
	t.top, t.bot = 0, t.rows-1
	t.dirty = make([]bool, t.rows)
	t.allDirty()
	return t
}

func blankLineN(cols int, bg Color) []Cell {
	l := make([]Cell, cols)
	for i := range l {
		l[i] = Cell{R: ' ', FG: Default, BG: bg}
	}
	return l
}

func (t *Term) blankLine() []Cell {
	return blankLineN(t.cols, t.pen.BG)
}

func isBlankCell(c Cell) bool {
	return (c.R == 0 || c.R == ' ') && c.BG == Default && c.Attr == 0
}

func rowTrimLen(row []Cell) int {
	n := len(row)
	for n > 0 && isBlankCell(row[n-1]) {
		n--
	}
	return n
}

func (t *Term) blankScreen() [][]Cell {
	s := make([][]Cell, t.rows)
	for i := range s {
		s[i] = t.blankLine()
	}
	return s
}

func (t *Term) allDirty() {
	for i := range t.dirty {
		t.dirty[i] = true
	}
}

func (t *Term) notify() {
	select {
	case t.changed <- struct{}{}:
	default:
	}
}

// Writes counts Write calls. Changed also fires for Invalidate and
// Resize; a renderer that leaves scrollback on new output compares Writes.
func (t *Term) Writes() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.writes
}

// Changed receives a value after writes change the screen.
func (t *Term) Changed() <-chan struct{} { return t.changed }

// Size is the terminal's size in cells.
func (t *Term) Size() (cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cols, t.rows
}

// Resize makes the terminal cols x rows (its window changed size). On the
// primary screen, soft-wrapped logical lines across scrollback and the active
// screen are re-wrapped to the new width while preserving hard line breaks,
// cursor position, and scrollback (up to History). The alternate screen uses
// standard crop/pad without reflow. The scroll region becomes the whole screen
// and every row is marked dirty.
func (t *Term) Resize(cols, rows int) {
	cols, rows = max(1, cols), max(1, rows)
	t.mu.Lock()
	if cols == t.cols && rows == t.rows {
		t.mu.Unlock()
		return
	}
	onMain := t.cur == &t.main
	t.reflowMain(cols, rows, onMain)
	t.fitAlt(cols, rows, !onMain)
	t.cols = cols
	t.rows = rows
	t.top, t.bot = 0, rows-1
	t.dirty = make([]bool, rows)
	t.allDirty()
	t.mu.Unlock()
	t.notify()
}

func (t *Term) fitAlt(cols, rows int, onAlt bool) {
	drop := 0
	if onAlt {
		drop = max(0, t.y+1-rows)
	}
	s := t.alt
	w := t.altWrap
	if drop > 0 {
		s = s[drop:]
		w = w[drop:]
	}
	s = s[:min(len(s), rows)]
	w = w[:min(len(w), rows)]
	for i, l := range s {
		switch {
		case len(l) > cols:
			s[i] = l[:cols:cols]
			w[i] = false
		case len(l) < cols:
			n := blankLineN(cols, Default)
			copy(n, l)
			s[i] = n
			w[i] = false
		}
	}
	for len(s) < rows {
		s = append(s, blankLineN(cols, Default))
		w = append(w, false)
	}
	t.alt = s
	t.altWrap = w
	if onAlt {
		t.y = max(0, min(t.y-drop, rows-1))
		t.x = min(t.x, cols-1)
		t.wrapNext = false
	}
}

func (t *Term) reflowMain(cols, rows int, onMain bool) {
	histLen := len(t.hist)
	allRows := make([][]Cell, histLen+len(t.main))
	allWrap := make([]bool, histLen+len(t.main))
	copy(allRows, t.hist)
	copy(allRows[histLen:], t.main)
	copy(allWrap, t.histWrap)
	copy(allWrap[histLen:], t.mainWrap)

	var curAbsY, curX int
	var curWrapNext bool
	if onMain {
		curAbsY = histLen + t.y
		curX = t.x
		curWrapNext = t.wrapNext
	} else {
		curAbsY = histLen + t.savedY
		curX = t.savedX
	}
	savedAbsY := histLen + t.savedY
	savedX := t.savedX

	lastUsed := min(curAbsY, len(allRows)-1)
	for i := len(allRows) - 1; i > lastUsed; i-- {
		if rowTrimLen(allRows[i]) > 0 || allWrap[i] {
			lastUsed = i
			break
		}
	}

	var newRows [][]Cell
	var newWrap []bool
	newCurRow, newCurCol, newWrapNext := 0, 0, false
	newSavedRow, newSavedCol := 0, 0
	savedMapped := false

	for r := 0; r <= lastUsed; {
		startRow := r
		endRow := r
		for endRow < lastUsed && allWrap[endRow] {
			endRow++
		}
		r = endRow + 1

		hasCur := curAbsY >= startRow && curAbsY <= endRow
		hasSaved := savedAbsY >= startRow && savedAbsY <= endRow

		var curOff, savedOff int
		if hasCur {
			for k := startRow; k < curAbsY; k++ {
				curOff += len(allRows[k])
			}
			if curWrapNext {
				curOff += len(allRows[curAbsY])
			} else {
				curOff += curX
			}
		}
		if hasSaved {
			for k := startRow; k < savedAbsY; k++ {
				savedOff += len(allRows[k])
			}
			savedOff += savedX
		}

		var logical []Cell
		for k := startRow; k < endRow; k++ {
			logical = append(logical, allRows[k]...)
		}
		endLen := rowTrimLen(allRows[endRow])
		if hasCur && curAbsY == endRow && (endLen > 0 || startRow < endRow) {
			target := curX
			if curWrapNext {
				target = len(allRows[endRow])
			}
			if target > endLen {
				endLen = min(target, len(allRows[endRow]))
			}
		}
		logical = append(logical, allRows[endRow][:endLen]...)

		baseRow := len(newRows)
		if len(logical) == 0 {
			newRows = append(newRows, blankLineN(cols, Default))
			newWrap = append(newWrap, false)
			if hasCur {
				newCurRow = baseRow
				newCurCol = min(curOff, cols-1)
				newWrapNext = false
			}
			if hasSaved {
				newSavedRow = baseRow
				newSavedCol = min(savedOff, cols-1)
				savedMapped = true
			}
			continue
		}

		numRows := (len(logical) + cols - 1) / cols
		for k := 0; k < numRows; k++ {
			start := k * cols
			end := min(start+cols, len(logical))
			row := blankLineN(cols, Default)
			copy(row, logical[start:end])
			newRows = append(newRows, row)
			newWrap = append(newWrap, k < numRows-1)
		}

		if hasCur {
			if curOff == len(logical) && len(logical)%cols == 0 {
				newCurRow = baseRow + numRows - 1
				newCurCol = cols - 1
				newWrapNext = true
			} else if curOff < numRows*cols {
				newCurRow = baseRow + curOff/cols
				newCurCol = curOff % cols
				newWrapNext = false
			} else {
				newCurRow = baseRow + numRows - 1
				newCurCol = cols - 1
				newWrapNext = false
			}
		}
		if hasSaved {
			if savedOff < numRows*cols {
				newSavedRow = baseRow + savedOff/cols
				newSavedCol = savedOff % cols
			} else {
				newSavedRow = baseRow + numRows - 1
				newSavedCol = cols - 1
			}
			savedMapped = true
		}
	}

	total := len(newRows)
	var screenStart int
	if total <= rows {
		screenStart = 0
		t.hist = nil
		t.histWrap = nil
		t.main = make([][]Cell, rows)
		t.mainWrap = make([]bool, rows)
		copy(t.main, newRows)
		copy(t.mainWrap, newWrap)
		for i := total; i < rows; i++ {
			t.main[i] = blankLineN(cols, Default)
		}
	} else {
		screenStart = total - rows
		if newCurRow < screenStart {
			screenStart = newCurRow
		}
		histCount := screenStart
		if histCount > History {
			drop := histCount - History
			t.hist = make([][]Cell, History)
			t.histWrap = make([]bool, History)
			copy(t.hist, newRows[drop:screenStart])
			copy(t.histWrap, newWrap[drop:screenStart])
		} else if histCount > 0 {
			t.hist = make([][]Cell, histCount)
			t.histWrap = make([]bool, histCount)
			copy(t.hist, newRows[:screenStart])
			copy(t.histWrap, newWrap[:screenStart])
		} else {
			t.hist = nil
			t.histWrap = nil
		}
		t.main = make([][]Cell, rows)
		t.mainWrap = make([]bool, rows)
		copy(t.main, newRows[screenStart:screenStart+rows])
		copy(t.mainWrap, newWrap[screenStart:screenStart+rows])
	}

	if onMain {
		t.y = max(0, min(newCurRow-screenStart, rows-1))
		t.x = max(0, min(newCurCol, cols-1))
		t.wrapNext = newWrapNext
	}
	if savedMapped {
		t.savedY = max(0, min(newSavedRow-screenStart, rows-1))
		t.savedX = max(0, min(newSavedCol, cols-1))
	} else {
		t.savedY = max(0, min(t.savedY, rows-1))
		t.savedX = max(0, min(t.savedX, cols-1))
	}
}

// Title is the last title set with OSC 0 or 2 ("" if none).
func (t *Term) Title() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.title
}

// Screen describes what to draw.
type Screen struct {
	Rows      [][]Cell // the visible rows (the live screen, or scrollback when scrolled)
	AboveRows [][]Cell // rows immediately above the viewport in history (for frozen table headers)
	AltScreen bool     // true when displaying the alternate screen buffer (full-screen TUIs)
	Dirty     []bool   // rows changed since the last View
	CursorX   int
	CursorY   int
	CursorOn  bool // the cursor is visible (and the view is the live screen)
}

// View calls f with the screen scrolled back by back lines (0: live), with
// the terminal locked: f must not keep the slices. It clears the dirty
// marks. Scrolling the view marks every row dirty.
func (t *Term) View(back int, f func(Screen)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	back = max(0, min(back, t.scrollbackLen()))
	rows := *t.cur
	if back > 0 {
		h := t.hist[len(t.hist)-back:]
		rows = append(append([][]Cell(nil), h...), (*t.cur)[:t.rows-min(back, t.rows)]...)
		rows = rows[:t.rows]
	}
	var above [][]Cell
	alt := t.cur == &t.alt
	if !alt {
		histEnd := len(t.hist) - back
		if histEnd > 0 {
			histStart := max(0, histEnd-64)
			above = t.hist[histStart:histEnd]
		}
	}
	f(Screen{
		Rows:      rows,
		AboveRows: above,
		AltScreen: alt,
		Dirty:     t.dirty,
		CursorX:   min(t.x, t.cols-1),
		CursorY:   t.y,
		CursorOn:  t.cursorOn && back == 0,
	})
	for i := range t.dirty {
		t.dirty[i] = false
	}
}

// Peek calls f with the live screen, like View(0, f), but leaves the
// dirty marks alone (inspection must not hide changes from the renderer).
func (t *Term) Peek(f func(Screen)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var above [][]Cell
	alt := t.cur == &t.alt
	if !alt && len(t.hist) > 0 {
		histStart := max(0, len(t.hist)-64)
		above = t.hist[histStart:]
	}
	f(Screen{
		Rows:      *t.cur,
		AboveRows: above,
		AltScreen: alt,
		Dirty:     t.dirty,
		CursorX:   min(t.x, t.cols-1),
		CursorY:   t.y,
		CursorOn:  t.cursorOn,
	})
}

// Scrollback is how many lines of history the view can go back.
func (t *Term) Scrollback() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scrollbackLen()
}

func (t *Term) scrollbackLen() int {
	if t.cur != &t.main {
		return 0
	}
	return len(t.hist)
}

// Invalidate marks every row dirty (the renderer lost its pixels, or the
// view scrolled).
func (t *Term) Invalidate() {
	t.mu.Lock()
	t.allDirty()
	t.mu.Unlock()
	t.notify()
}

// Text returns the live screen as text, trailing blanks trimmed (tests,
// copy).
func (t *Term) Text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	for _, row := range *t.cur {
		var l []rune
		for _, c := range row {
			r := c.R
			if r == 0 {
				r = ' '
			}
			l = append(l, r)
		}
		b.WriteString(strings.TrimRight(string(l), " "))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// Write parses p.
func (t *Term) Write(p []byte) (int, error) {
	t.mu.Lock()
	for _, b := range p {
		t.byte(b)
	}
	t.writes++
	t.mu.Unlock()
	t.notify()
	return len(p), nil
}

func (t *Term) byte(b byte) {
	switch t.state {
	case stEsc:
		t.escape(b)
		return
	case stCSI:
		switch {
		case b >= 0x30 && b <= 0x3f:
			if (b == '?' || b == '>' || b == '=') && len(t.params) == 0 && t.inter == 0 {
				t.inter = b
			} else {
				t.params = append(t.params, b)
			}
		case b >= 0x20 && b <= 0x2f: // intermediates: ignored
		case b >= 0x40 && b <= 0x7e:
			t.state = stGround
			t.csi(b)
		case b == 0x1b:
			t.state = stEsc
		case b < 0x20:
			t.control(b) // C0 inside a sequence is executed
		default:
			t.state = stGround
		}
		return
	case stOSC:
		switch b {
		case 0x07:
			t.endOSC()
		case 0x1b:
			t.state = stOSCEsc
		default:
			if len(t.osc) < 512 {
				t.osc = append(t.osc, b)
			}
		}
		return
	case stOSCEsc:
		t.endOSC() // ESC \ (or anything): the OSC ends
		if b != '\\' {
			t.byte(b)
		}
		return
	case stCharset:
		t.state = stGround
		return
	}
	// ground
	if len(t.utf) > 0 {
		t.utf = append(t.utf, b)
		if utf8.FullRune(t.utf) {
			r, _ := utf8.DecodeRune(t.utf)
			t.utf = t.utf[:0]
			t.print(r)
		} else if len(t.utf) >= utf8.UTFMax {
			t.utf = t.utf[:0]
			t.print(utf8.RuneError)
		}
		return
	}
	switch {
	case b == 0x1b:
		t.state = stEsc
	case b < 0x20 || b == 0x7f:
		t.control(b)
	case b < 0x80:
		t.print(rune(b))
	default:
		t.utf = append(t.utf[:0], b)
	}
}

func (t *Term) control(b byte) {
	switch b {
	case '\r':
		t.x, t.wrapNext = 0, false
	case '\n', 0x0b, 0x0c:
		(*t.curWrap)[t.y] = false
		t.x, t.wrapNext = 0, false
		t.lineFeed()
	case '\b':
		if t.wrapNext {
			t.wrapNext = false
		} else if t.x > 0 {
			t.x--
		}
	case '\t':
		t.x = min(t.cols-1, (t.x/8+1)*8)
		t.wrapNext = false
	}
}

func (t *Term) escape(b byte) {
	t.state = stGround
	switch b {
	case '[':
		t.state, t.params, t.inter = stCSI, t.params[:0], 0
	case ']':
		t.state, t.osc = stOSC, t.osc[:0]
	case '(', ')', '*', '+':
		t.state = stCharset
	case '7':
		t.savedX, t.savedY, t.savedPen = t.x, t.y, t.pen
	case '8':
		t.x, t.y, t.pen, t.wrapNext = t.savedX, t.savedY, t.savedPen, false
	case 'D':
		t.lineFeed()
	case 'E':
		t.x = 0
		t.lineFeed()
	case 'M':
		t.reverseIndex()
	case 'c':
		t.reset()
	}
}

func (t *Term) endOSC() {
	t.state = stGround
	s := string(t.osc)
	if n, rest, ok := strings.Cut(s, ";"); ok && (n == "0" || n == "2") {
		t.title = rest
	}
}

func (t *Term) reset() {
	t.pen = Cell{R: ' ', FG: Default, BG: Default}
	t.main, t.alt = t.blankScreen(), t.blankScreen()
	t.mainWrap, t.altWrap = make([]bool, t.rows), make([]bool, t.rows)
	t.cur = &t.main
	t.curWrap = &t.mainWrap
	t.hist = nil
	t.histWrap = nil
	t.x, t.y, t.wrapNext = 0, 0, false
	t.top, t.bot = 0, t.rows-1
	t.cursorOn, t.autowrap = true, true
	t.allDirty()
}

func (t *Term) print(r rune) {
	if t.wrapNext && t.autowrap {
		(*t.curWrap)[t.y] = true
		t.x = 0
		t.lineFeed()
	}
	t.wrapNext = false
	c := t.pen
	c.R = r
	(*t.cur)[t.y][t.x] = c
	t.dirty[t.y] = true
	if t.x == t.cols-1 {
		t.wrapNext = true
	} else {
		t.x++
	}
}

// lineFeed moves down, scrolling the region at its bottom.
func (t *Term) lineFeed() {
	if t.y == t.bot {
		t.scrollUp(1, true)
	} else if t.y < t.rows-1 {
		t.y++
	}
}

func (t *Term) reverseIndex() {
	if t.y == t.top {
		t.scrollDown(1)
	} else if t.y > 0 {
		t.y--
	}
}

// scrollUp moves the region's lines up n. With history, lines leaving the
// top of a region that starts at the top of the main screen go to the
// scrollback (a line feed); CSI S and M don't keep them.
func (t *Term) scrollUp(n int, history bool) {
	s := *t.cur
	w := *t.curWrap
	n = min(n, t.bot-t.top+1)
	for i := 0; i < n; i++ {
		gone := s[t.top]
		goneWrap := w[t.top]
		if history && t.cur == &t.main && t.top == 0 {
			t.hist = append(t.hist, gone)
			t.histWrap = append(t.histWrap, goneWrap)
			if len(t.hist) > History {
				drop := len(t.hist) - History
				t.hist = t.hist[drop:]
				t.histWrap = t.histWrap[drop:]
			}
		}
		copy(s[t.top:t.bot], s[t.top+1:t.bot+1])
		copy(w[t.top:t.bot], w[t.top+1:t.bot+1])
		s[t.bot] = t.blankLine()
		w[t.bot] = false
	}
	for i := t.top; i <= t.bot; i++ {
		t.dirty[i] = true
	}
}

func (t *Term) scrollDown(n int) {
	s := *t.cur
	w := *t.curWrap
	n = min(n, t.bot-t.top+1)
	for i := 0; i < n; i++ {
		copy(s[t.top+1:t.bot+1], s[t.top:t.bot])
		copy(w[t.top+1:t.bot+1], w[t.top:t.bot])
		s[t.top] = t.blankLine()
		w[t.top] = false
	}
	for i := t.top; i <= t.bot; i++ {
		t.dirty[i] = true
	}
}

// param returns parameter i (default def when missing or 0).
func param(ps []int, i, def int) int {
	if i < len(ps) && ps[i] > 0 {
		return ps[i]
	}
	return def
}

func parseParams(b []byte) []int {
	if len(b) == 0 {
		return nil
	}
	var out []int
	for _, s := range strings.Split(string(b), ";") {
		if i := strings.IndexByte(s, ':'); i >= 0 { // 38:2:r:g:b subparameters: take them as separate
			for _, sub := range strings.Split(s, ":") {
				v, _ := strconv.Atoi(sub)
				out = append(out, v)
			}
			continue
		}
		v, _ := strconv.Atoi(s)
		out = append(out, min(v, 65535))
	}
	return out
}

func (t *Term) csi(final byte) {
	ps := parseParams(t.params)
	if t.inter == '?' {
		on := final == 'h'
		if final != 'h' && final != 'l' {
			return
		}
		for _, p := range ps {
			switch p {
			case 25:
				t.cursorOn = on
				t.dirty[t.y] = true
			case 7:
				t.autowrap = on
			case 47, 1047, 1049:
				t.altScreen(on, p == 1049)
			}
		}
		return
	}
	if t.inter != 0 {
		return // > and = private sequences: ignored
	}
	t.wrapNext = false
	n := param(ps, 0, 1)
	switch final {
	case 'A':
		t.y = max(t.y-n, 0)
		if t.y < t.top && t.y+n >= t.top {
			t.y = t.top
		}
	case 'B':
		t.y = min(t.y+n, t.rows-1)
	case 'C':
		t.x = min(t.x+n, t.cols-1)
	case 'D':
		t.x = max(t.x-n, 0)
	case 'E':
		t.x, t.y = 0, min(t.y+n, t.rows-1)
	case 'F':
		t.x, t.y = 0, max(t.y-n, 0)
	case 'G':
		t.x = min(n, t.cols) - 1
	case 'd':
		t.y = min(n, t.rows) - 1
	case 'H', 'f':
		t.y = min(param(ps, 0, 1), t.rows) - 1
		t.x = min(param(ps, 1, 1), t.cols) - 1
	case 'J':
		t.eraseDisplay(param(ps, 0, 0))
	case 'K':
		t.eraseLine(param(ps, 0, 0))
	case 'L':
		if t.y >= t.top && t.y <= t.bot {
			saved := t.top
			t.top = t.y
			t.scrollDown(n)
			t.top = saved
		}
	case 'M':
		if t.y >= t.top && t.y <= t.bot {
			saved := t.top
			t.top = t.y
			t.scrollUp(n, false)
			t.top = saved
		}
	case 'P':
		row := (*t.cur)[t.y]
		n = min(n, t.cols-t.x)
		copy(row[t.x:], row[t.x+n:])
		for i := t.cols - n; i < t.cols; i++ {
			row[i] = t.blankCell()
		}
		(*t.curWrap)[t.y] = false
		t.dirty[t.y] = true
	case '@':
		row := (*t.cur)[t.y]
		n = min(n, t.cols-t.x)
		copy(row[t.x+n:], row[t.x:t.cols-n])
		for i := t.x; i < t.x+n; i++ {
			row[i] = t.blankCell()
		}
		t.dirty[t.y] = true
	case 'X':
		row := (*t.cur)[t.y]
		for i := t.x; i < min(t.x+n, t.cols); i++ {
			row[i] = t.blankCell()
		}
		t.dirty[t.y] = true
	case 'S':
		t.scrollUp(n, false)
	case 'T':
		t.scrollDown(n)
	case 'm':
		t.sgr(ps)
	case 'r':
		top, bot := param(ps, 0, 1)-1, param(ps, 1, t.rows)-1
		if top < bot && bot < t.rows {
			t.top, t.bot = top, bot
			t.x, t.y = 0, 0
		}
	case 's':
		t.savedX, t.savedY, t.savedPen = t.x, t.y, t.pen
	case 'u':
		t.x, t.y, t.pen = t.savedX, t.savedY, t.savedPen
	}
}

// blankCell is an erased cell: the current background (xterm's "bce").
func (t *Term) blankCell() Cell { return Cell{R: ' ', FG: Default, BG: t.pen.BG} }

func (t *Term) eraseLine(mode int) {
	row := (*t.cur)[t.y]
	from, to := t.x, t.cols
	switch mode {
	case 0:
		(*t.curWrap)[t.y] = false
	case 1:
		from, to = 0, min(t.x+1, t.cols)
	case 2:
		from, to = 0, t.cols
		(*t.curWrap)[t.y] = false
	}
	for i := from; i < to; i++ {
		row[i] = t.blankCell()
	}
	t.dirty[t.y] = true
}

func (t *Term) eraseDisplay(mode int) {
	switch mode {
	case 0:
		t.eraseLine(0)
		for y := t.y + 1; y < t.rows; y++ {
			(*t.cur)[y] = t.blankLine()
			(*t.curWrap)[y] = false
			t.dirty[y] = true
		}
	case 1:
		t.eraseLine(1)
		for y := 0; y < t.y; y++ {
			(*t.cur)[y] = t.blankLine()
			(*t.curWrap)[y] = false
			t.dirty[y] = true
		}
	case 2, 3:
		for y := 0; y < t.rows; y++ {
			(*t.cur)[y] = t.blankLine()
			(*t.curWrap)[y] = false
		}
		if mode == 3 {
			t.hist = nil
			t.histWrap = nil
		}
		t.allDirty()
	}
}

func (t *Term) altScreen(on, saveCursor bool) {
	if on == (t.cur == &t.alt) {
		return
	}
	if on {
		if saveCursor {
			t.savedX, t.savedY, t.savedPen = t.x, t.y, t.pen
		}
		t.alt = t.blankScreen()
		t.altWrap = make([]bool, t.rows)
		t.cur = &t.alt
		t.curWrap = &t.altWrap
	} else {
		t.cur = &t.main
		t.curWrap = &t.mainWrap
		if saveCursor {
			t.x, t.y, t.pen = t.savedX, t.savedY, t.savedPen
		}
	}
	t.wrapNext = false
	t.allDirty()
}

func (t *Term) sgr(ps []int) {
	if len(ps) == 0 {
		ps = []int{0}
	}
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		switch {
		case p == 0:
			t.pen.FG, t.pen.BG, t.pen.Attr = Default, Default, 0
		case p == 1:
			t.pen.Attr |= Bold
		case p == 3:
			t.pen.Attr |= Italic
		case p == 4:
			t.pen.Attr |= Underline
		case p == 7:
			t.pen.Attr |= Reverse
		case p == 22:
			t.pen.Attr &^= Bold
		case p == 23:
			t.pen.Attr &^= Italic
		case p == 24:
			t.pen.Attr &^= Underline
		case p == 27:
			t.pen.Attr &^= Reverse
		case p >= 30 && p <= 37:
			t.pen.FG = Color(p - 30)
		case p == 39:
			t.pen.FG = Default
		case p >= 40 && p <= 47:
			t.pen.BG = Color(p - 40)
		case p == 49:
			t.pen.BG = Default
		case p >= 90 && p <= 97:
			t.pen.FG = Color(p - 90 + 8)
		case p >= 100 && p <= 107:
			t.pen.BG = Color(p - 100 + 8)
		case p == 38 || p == 48:
			var c Color
			var ok bool
			c, i, ok = extColor(ps, i)
			if ok {
				if p == 38 {
					t.pen.FG = c
				} else {
					t.pen.BG = c
				}
			}
		}
	}
}

// extColor reads 38;5;N or 38;2;R;G;B starting at ps[i] (the 38/48); it
// returns the index of the last parameter used.
func extColor(ps []int, i int) (Color, int, bool) {
	if i+1 >= len(ps) {
		return 0, i, false
	}
	switch ps[i+1] {
	case 5:
		if i+2 < len(ps) {
			return Color(ps[i+2] & 0xff), i + 2, true
		}
	case 2:
		if i+4 < len(ps) {
			return RGB(uint8(ps[i+2]), uint8(ps[i+3]), uint8(ps[i+4])), i + 4, true
		}
	}
	return 0, len(ps), false
}

// Palette resolves a cell color to RGB with a 16-color theme (the
// 6x6x6 cube and the gray ramp are xterm's).
func Palette(c Color, ansi *[16][3]uint8, def [3]uint8) [3]uint8 {
	switch {
	case c == Default:
		return def
	case c&RGBFlag != 0:
		return [3]uint8{uint8(c >> 16), uint8(c >> 8), uint8(c)}
	case c < 16:
		return ansi[c]
	case c < 232:
		i := int(c) - 16
		lv := func(v int) uint8 {
			if v == 0 {
				return 0
			}
			return uint8(55 + 40*v)
		}
		return [3]uint8{lv(i / 36), lv(i / 6 % 6), lv(i % 6)}
	case c < 256:
		g := uint8(8 + 10*(int(c)-232))
		return [3]uint8{g, g, g}
	}
	return def
}
