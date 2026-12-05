// Package less is a Linux-like terminal pager, kept free of I/O so it can run
// over any terminal (serial, SSH, framebuffer console) and be unit-tested
// directly. The shell's `less` builtin feeds it terminal bytes via Decoder and
// draws Screen() with ANSI sequences.
package less

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TabWidth is how many columns a tab advances to.
const TabWidth = 8

// Key is one keypress.
type Key struct {
	Rune rune // a printable character, or 0
	Code Code // a special key, or 0
}

// Code is a non-printing key.
type Code int

const (
	None Code = iota
	Up
	Down
	Left
	Right
	Home
	End
	PageUp
	PageDown
	Backspace
	Delete
	Enter
	Tab
	Escape
	CtrlB
	CtrlC
	CtrlD
	CtrlE
	CtrlF
	CtrlG
	CtrlL
	CtrlN
	CtrlP
	CtrlU
	CtrlV
	CtrlY
)

// Action is what the caller must do after a key.
type Action int

const (
	Continue Action = iota
	Redraw          // force full screen clear and redraw
	Quit
)

// Options configures the pager.
type Options struct {
	LineNumbers   bool   // -N: show line numbers
	ChopLongLines bool   // -S: truncate long lines instead of wrapping
	IgnoreCase    bool   // -i: case-insensitive search unless pattern has uppercase
	IgnoreCaseAll bool   // -I: always case-insensitive search
	RawControl    bool   // -R: pass through ANSI SGR escape sequences
	QuitIfOne     bool   // -F: quit if entire file fits on one screen
	NoInit        bool   // -X: don't clear screen on exit
	QuitAtEOF     bool   // -E: quit automatically at EOF
	StartLine     int    // +N: 1-based starting line (0 = top)
	StartEnd      bool   // +G: start at end of file
	StartSearch   string // +/PATTERN: jump to first match
}

// Doc is one document loaded into the pager.
type Doc struct {
	Name string
	Text []byte
}

// Pager is the full state of a less session.
type Pager struct {
	docs   []docState
	docIdx int
	opts   Options
	w, h   int // screen width and height (last row is status/prompt)

	topRow int // index into visual rows of the current doc
	left   int // horizontal scroll offset (used when ChopLongLines is true)

	// Numeric prefix accumulator (e.g. "42" before 'g', 'j', '%').
	count    int
	hasCount bool

	// Multi-key prefix state (':', '-', 'Z').
	prefix rune

	// Interactive prompt ('/' or '?').
	promptMode rune // 0, '/', or '?'
	promptBuf  []rune

	// Search state.
	searchPat   string
	searchDir   int // +1 forward, -1 backward
	searchRe    *regexp.Regexp
	searchClear bool

	// Transient status message shown on the bottom line.
	msg      string
	showInfo bool
	first    bool // show filename on initial draw

	// Help overlay.
	inHelp  bool
	helpTop int
}

type docState struct {
	name  string
	lines []string
	// visual rows cache for current (w, opts.LineNumbers, opts.ChopLongLines, opts.RawControl)
	vrows      []vrow
	cacheW     int
	cacheNum   bool
	cacheChop  bool
	cacheRaw   bool
	gutterW    int
	totalLines int
}

type vrow struct {
	lineIdx int    // 0-based source line index
	first   bool   // true if this is the first wrapped segment of lineIdx
	text    string // expanded text (tabs expanded; ANSI preserved if RawControl)
	plain   string // plain text without ANSI escapes (for search & width)
}

// New creates a Pager over one or more documents for a w x h terminal.
func New(docs []Doc, opts Options, w, h int) *Pager {
	p := &Pager{
		opts:  opts,
		first: true,
	}
	for _, d := range docs {
		p.docs = append(p.docs, makeDocState(d))
	}
	if len(p.docs) == 0 {
		p.docs = append(p.docs, makeDocState(Doc{Name: ""}))
	}
	p.Resize(w, h)
	p.applyStartOptions()
	return p
}

func makeDocState(d Doc) docState {
	s := strings.ReplaceAll(string(d.Text), "\r\n", "\n")
	var lines []string
	if len(s) == 0 {
		lines = nil
	} else {
		s = strings.TrimSuffix(s, "\n")
		lines = strings.Split(s, "\n")
	}
	return docState{
		name:       d.Name,
		lines:      lines,
		totalLines: len(lines),
	}
}

func (p *Pager) applyStartOptions() {
	if p.opts.StartEnd {
		p.jumpBottom()
	} else if p.opts.StartLine > 0 {
		p.jumpLine(p.opts.StartLine)
	}
	if p.opts.StartSearch != "" {
		p.startSearch(p.opts.StartSearch, +1)
	}
}

// FitsOneScreen reports whether the current document fits completely on one screen.
func (p *Pager) FitsOneScreen() bool {
	d := p.curDoc()
	p.ensureLayout(d)
	return len(d.vrows) <= p.bodyHeight()
}

// Resize updates the terminal dimensions (minimum 10x3).
func (p *Pager) Resize(w, h int) {
	p.w = max(w, 10)
	p.h = max(h, 3)
	d := p.curDoc()
	p.ensureLayout(d)
	p.clampTop()
}

func (p *Pager) bodyHeight() int {
	return max(p.h-1, 1)
}

func (p *Pager) curDoc() *docState {
	return &p.docs[p.docIdx]
}

func (p *Pager) ensureLayout(d *docState) {
	if d.cacheW == p.w && d.cacheNum == p.opts.LineNumbers &&
		d.cacheChop == p.opts.ChopLongLines && d.cacheRaw == p.opts.RawControl &&
		d.vrows != nil {
		return
	}
	d.cacheW = p.w
	d.cacheNum = p.opts.LineNumbers
	d.cacheChop = p.opts.ChopLongLines
	d.cacheRaw = p.opts.RawControl

	gutterW := 0
	if p.opts.LineNumbers {
		digits := len(strconv.Itoa(max(len(d.lines), 1)))
		if digits < 4 {
			digits = 4
		}
		gutterW = digits + 1 // "  12 "
	}
	d.gutterW = gutterW
	textW := max(p.w-gutterW, 1)

	vrows := make([]vrow, 0, len(d.lines))
	for i, rawLine := range d.lines {
		expanded, plain := sanitizeLine(rawLine, p.opts.RawControl)
		if p.opts.ChopLongLines {
			vrows = append(vrows, vrow{
				lineIdx: i,
				first:   true,
				text:    expanded,
				plain:   plain,
			})
			continue
		}
		segs := wrapLine(expanded, plain, textW, p.opts.RawControl)
		for j, seg := range segs {
			vrows = append(vrows, vrow{
				lineIdx: i,
				first:   j == 0,
				text:    seg.text,
				plain:   seg.plain,
			})
		}
	}
	d.vrows = vrows
}

func (p *Pager) clampTop() {
	d := p.curDoc()
	p.ensureLayout(d)
	maxTop := max(len(d.vrows)-p.bodyHeight(), 0)
	if p.topRow > maxTop {
		p.topRow = maxTop
	}
	if p.topRow < 0 {
		p.topRow = 0
	}
}

func (p *Pager) atEOF() bool {
	d := p.curDoc()
	p.ensureLayout(d)
	return p.topRow+p.bodyHeight() >= len(d.vrows)
}

// Key handles one keypress and returns the resulting Action.
func (p *Pager) Key(k Key) Action {
	// Help overlay intercepts keys.
	if p.inHelp {
		return p.helpKey(k)
	}

	// Interactive search prompt ('/' or '?').
	if p.promptMode != 0 {
		return p.promptKey(k)
	}

	// Clear transient message on next key.
	p.msg = ""
	p.showInfo = false
	p.first = false

	// Multi-key prefix handling (':', '-', 'Z').
	if p.prefix != 0 {
		pref := p.prefix
		p.prefix = 0
		return p.handlePrefix(pref, k)
	}

	// Numeric prefix accumulation.
	if k.Code == None && k.Rune >= '0' && k.Rune <= '9' {
		if p.hasCount || k.Rune != '0' {
			p.count = p.count*10 + int(k.Rune-'0')
			if p.count > 1_000_000_000 {
				p.count = 1_000_000_000
			}
			p.hasCount = true
			return Continue
		}
	}

	cnt := p.count
	hasCnt := p.hasCount
	p.count = 0
	p.hasCount = false

	// Special keys.
	switch k.Code {
	case CtrlC:
		return Quit
	case Down, Enter, CtrlE, CtrlN:
		n := 1
		if hasCnt {
			n = cnt
		}
		return p.scrollDown(n)
	case Up, CtrlY, CtrlP:
		n := 1
		if hasCnt {
			n = cnt
		}
		p.scrollUp(n)
		return Continue
	case PageDown, CtrlF, CtrlV:
		n := p.bodyHeight()
		if hasCnt {
			n = cnt * p.bodyHeight()
		}
		return p.scrollDown(n)
	case PageUp, CtrlB:
		n := p.bodyHeight()
		if hasCnt {
			n = cnt * p.bodyHeight()
		}
		p.scrollUp(n)
		return Continue
	case CtrlD:
		n := max(p.bodyHeight()/2, 1)
		if hasCnt {
			n = cnt
		}
		return p.scrollDown(n)
	case CtrlU:
		n := max(p.bodyHeight()/2, 1)
		if hasCnt {
			n = cnt
		}
		p.scrollUp(n)
		return Continue
	case Home:
		p.jumpTop()
		return Continue
	case End:
		p.jumpBottom()
		return Continue
	case Right:
		if p.opts.ChopLongLines {
			step := max(p.w/2, 8)
			if hasCnt {
				step = cnt
			}
			p.left += step
		}
		return Continue
	case Left:
		if p.opts.ChopLongLines {
			step := max(p.w/2, 8)
			if hasCnt {
				step = cnt
			}
			p.left = max(p.left-step, 0)
		}
		return Continue
	case CtrlG:
		p.showInfo = true
		return Continue
	case CtrlL:
		p.searchClear = true
		return Redraw
	case Escape:
		p.searchClear = true
		return Continue
	}

	// Printable runes.
	switch k.Rune {
	case 'q', 'Q':
		return Quit
	case 'Z':
		p.prefix = 'Z'
		return Continue
	case ':', '-':
		p.prefix = k.Rune
		return Continue
	case 'j', 'e':
		n := 1
		if hasCnt {
			n = cnt
		}
		return p.scrollDown(n)
	case 'k', 'y':
		n := 1
		if hasCnt {
			n = cnt
		}
		p.scrollUp(n)
		return Continue
	case ' ', 'f', 'z':
		n := p.bodyHeight()
		if hasCnt {
			n = cnt * p.bodyHeight()
		}
		return p.scrollDown(n)
	case 'b', 'w':
		n := p.bodyHeight()
		if hasCnt {
			n = cnt * p.bodyHeight()
		}
		p.scrollUp(n)
		return Continue
	case 'd':
		n := max(p.bodyHeight()/2, 1)
		if hasCnt {
			n = cnt
		}
		return p.scrollDown(n)
	case 'u':
		n := max(p.bodyHeight()/2, 1)
		if hasCnt {
			n = cnt
		}
		p.scrollUp(n)
		return Continue
	case 'g', '<':
		if hasCnt {
			p.jumpLine(cnt)
		} else {
			p.jumpTop()
		}
		return Continue
	case 'G', '>':
		if hasCnt {
			p.jumpLine(cnt)
		} else {
			p.jumpBottom()
		}
		return Continue
	case '%', 'p':
		if hasCnt {
			p.jumpPercent(cnt)
		} else {
			p.jumpTop()
		}
		return Continue
	case 'l':
		if p.opts.ChopLongLines {
			step := max(p.w/2, 8)
			if hasCnt {
				step = cnt
			}
			p.left += step
		}
		return Continue
	case 'h':
		if p.opts.ChopLongLines {
			step := max(p.w/2, 8)
			if hasCnt {
				step = cnt
			}
			p.left = max(p.left-step, 0)
		} else {
			p.inHelp = true
			p.helpTop = 0
		}
		return Continue
	case 'H':
		p.inHelp = true
		p.helpTop = 0
		return Continue
	case '/':
		p.promptMode = '/'
		p.promptBuf = nil
		return Continue
	case '?':
		p.promptMode = '?'
		p.promptBuf = nil
		return Continue
	case 'n':
		p.repeatSearch(+1)
		return Continue
	case 'N':
		p.repeatSearch(-1)
		return Continue
	case '=':
		p.showInfo = true
		return Continue
	case 'r':
		return Redraw
	}

	return Continue
}

func (p *Pager) handlePrefix(pref rune, k Key) Action {
	switch pref {
	case 'Z':
		if k.Rune == 'Z' {
			return Quit
		}
	case ':':
		switch k.Rune {
		case 'n':
			if p.docIdx+1 < len(p.docs) {
				p.docIdx++
				p.topRow = 0
				p.left = 0
				p.first = true
				p.ensureLayout(p.curDoc())
			} else {
				p.msg = "No next file"
			}
		case 'p':
			if p.docIdx > 0 {
				p.docIdx--
				p.topRow = 0
				p.left = 0
				p.first = true
				p.ensureLayout(p.curDoc())
			} else {
				p.msg = "No previous file"
			}
		case 'q', 'Q':
			return Quit
		}
	case '-':
		switch k.Rune {
		case 'N':
			p.opts.LineNumbers = !p.opts.LineNumbers
			p.ensureLayout(p.curDoc())
			p.clampTop()
			if p.opts.LineNumbers {
				p.msg = "Line numbers ON"
			} else {
				p.msg = "Line numbers OFF"
			}
		case 'S':
			p.opts.ChopLongLines = !p.opts.ChopLongLines
			p.left = 0
			p.ensureLayout(p.curDoc())
			p.clampTop()
			if p.opts.ChopLongLines {
				p.msg = "Chop long lines ON"
			} else {
				p.msg = "Fold long lines ON"
			}
		case 'i':
			p.opts.IgnoreCase = !p.opts.IgnoreCase
			if p.opts.IgnoreCase {
				p.msg = "Ignore case in searches"
			} else {
				p.msg = "Case-sensitive searches"
			}
		}
	}
	return Continue
}

func (p *Pager) promptKey(k Key) Action {
	switch k.Code {
	case Escape, CtrlC:
		p.promptMode = 0
		p.promptBuf = nil
		return Continue
	case Enter:
		pat := string(p.promptBuf)
		dir := +1
		if p.promptMode == '?' {
			dir = -1
		}
		p.promptMode = 0
		p.promptBuf = nil
		if pat != "" {
			p.startSearch(pat, dir)
		} else if p.searchPat != "" {
			p.searchDir = dir
			p.repeatSearch(+1)
		}
		return Continue
	case Backspace:
		if len(p.promptBuf) > 0 {
			p.promptBuf = p.promptBuf[:len(p.promptBuf)-1]
		} else {
			p.promptMode = 0
		}
		return Continue
	}
	if k.Code == None && k.Rune != 0 {
		p.promptBuf = append(p.promptBuf, k.Rune)
	}
	return Continue
}

func (p *Pager) scrollDown(n int) Action {
	wasEOF := p.atEOF()
	p.topRow += n
	p.clampTop()
	if p.opts.QuitAtEOF && wasEOF && p.atEOF() {
		return Quit
	}
	return Continue
}

func (p *Pager) scrollUp(n int) {
	p.topRow -= n
	p.clampTop()
}

func (p *Pager) jumpTop() {
	p.topRow = 0
}

func (p *Pager) jumpBottom() {
	d := p.curDoc()
	p.ensureLayout(d)
	p.topRow = max(len(d.vrows)-p.bodyHeight(), 0)
}

func (p *Pager) jumpLine(line1 int) {
	d := p.curDoc()
	p.ensureLayout(d)
	target := max(line1-1, 0)
	for i, vr := range d.vrows {
		if vr.lineIdx >= target {
			p.topRow = i
			p.clampTop()
			return
		}
	}
	p.jumpBottom()
}

func (p *Pager) jumpPercent(pct int) {
	d := p.curDoc()
	p.ensureLayout(d)
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if len(d.vrows) == 0 {
		p.topRow = 0
		return
	}
	p.topRow = (len(d.vrows) * pct) / 100
	p.clampTop()
}

func (p *Pager) startSearch(pat string, dir int) {
	p.searchPat = pat
	p.searchDir = dir
	p.searchClear = false
	p.searchRe = compileSearch(pat, p.opts.IgnoreCase, p.opts.IgnoreCaseAll)
	if !p.findNext(p.topRow, dir, true) {
		p.msg = "Pattern not found"
	}
}

func (p *Pager) repeatSearch(mult int) {
	if p.searchRe == nil {
		p.msg = "No previous regular expression"
		return
	}
	p.searchClear = false
	dir := p.searchDir * mult
	start := p.topRow + dir
	if !p.findNext(start, dir, false) {
		p.msg = "Pattern not found"
	}
}

func (p *Pager) findNext(start int, dir int, includeStart bool) bool {
	d := p.curDoc()
	p.ensureLayout(d)
	if len(d.vrows) == 0 || p.searchRe == nil {
		return false
	}
	if dir >= 0 {
		i := max(start, 0)
		if !includeStart && i == p.topRow {
			i++
		}
		for ; i < len(d.vrows); i++ {
			if p.searchRe.MatchString(d.vrows[i].plain) {
				p.topRow = i
				p.clampTop()
				return true
			}
		}
		return false
	}
	i := min(start, len(d.vrows)-1)
	if !includeStart && i == p.topRow {
		i--
	}
	for ; i >= 0; i-- {
		if p.searchRe.MatchString(d.vrows[i].plain) {
			p.topRow = i
			p.clampTop()
			return true
		}
	}
	return false
}

func compileSearch(pat string, ignoreCase, ignoreCaseAll bool) *regexp.Regexp {
	ci := ignoreCaseAll
	if !ci && ignoreCase {
		ci = !hasUpper(pat)
	}
	expr := pat
	if ci {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		expr = regexp.QuoteMeta(pat)
		if ci {
			expr = "(?i)" + expr
		}
		re = regexp.MustCompile(expr)
	}
	return re
}

func hasUpper(s string) bool {
	for _, r := range s {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

// Screen returns the h rows to display on the terminal and the cursor
// position (0-based row, col). The last row is the status/prompt line.
func (p *Pager) Screen() (rows []string, cursorRow, cursorCol int) {
	if p.inHelp {
		return p.helpScreen()
	}
	d := p.curDoc()
	p.ensureLayout(d)
	bodyH := p.bodyHeight()
	rows = make([]string, p.h)

	for i := 0; i < bodyH; i++ {
		idx := p.topRow + i
		if idx >= len(d.vrows) {
			rows[i] = "~"
			continue
		}
		vr := d.vrows[idx]
		var b strings.Builder
		if p.opts.LineNumbers {
			if vr.first {
				fmt.Fprintf(&b, "%*d ", d.gutterW-1, vr.lineIdx+1)
			} else {
				b.WriteString(strings.Repeat(" ", d.gutterW))
			}
		}
		textW := max(p.w-d.gutterW, 1)
		if p.opts.ChopLongLines {
			b.WriteString(sliceColumns(vr.text, p.left, textW, p.opts.RawControl))
		} else if p.searchRe != nil && !p.searchClear && !p.opts.RawControl {
			b.WriteString(highlightMatches(vr.plain, p.searchRe))
		} else {
			b.WriteString(vr.text)
		}
		if p.opts.RawControl {
			b.WriteString("\x1b[0m")
		}
		rows[i] = b.String()
	}

	status, col := p.statusLine()
	rows[p.h-1] = status
	return rows, p.h - 1, col
}

func (p *Pager) statusLine() (text string, cursorCol int) {
	if p.promptMode != 0 {
		s := string(p.promptMode) + string(p.promptBuf)
		return truncatePlain(s, p.w), min(utf8.RuneCountInString(s), p.w-1)
	}
	if p.msg != "" {
		return "\x1b[7m" + truncatePlain(p.msg, p.w) + "\x1b[0m", 0
	}
	d := p.curDoc()
	if p.showInfo || p.first {
		info := p.formatInfo(d)
		return "\x1b[7m" + truncatePlain(info, p.w) + "\x1b[0m", 0
	}
	if p.atEOF() {
		return "\x1b[7m(END)\x1b[0m", 0
	}
	if p.prefix != 0 {
		return string(p.prefix), 1
	}
	return ":", 1
}

func (p *Pager) formatInfo(d *docState) string {
	var parts []string
	if d.name != "" {
		parts = append(parts, d.name)
	}
	if len(p.docs) > 1 {
		parts = append(parts, fmt.Sprintf("(file %d of %d)", p.docIdx+1, len(p.docs)))
	}
	if len(d.vrows) == 0 {
		parts = append(parts, "(empty)")
	} else {
		firstLine := d.vrows[p.topRow].lineIdx + 1
		lastIdx := min(p.topRow+p.bodyHeight()-1, len(d.vrows)-1)
		lastLine := d.vrows[lastIdx].lineIdx + 1
		pct := (lastIdx + 1) * 100 / len(d.vrows)
		parts = append(parts, fmt.Sprintf("lines %d-%d/%d %d%%", firstLine, lastLine, d.totalLines, pct))
		if p.atEOF() {
			parts = append(parts, "(END)")
		}
	}
	return strings.Join(parts, " ")
}

var helpLines = []string{
	"                   SUMMARY OF LESS COMMANDS",
	"",
	"  h  H                 Display this help.",
	"  q  Q  ZZ  ^C         Exit.",
	"",
	"                           MOVING",
	"  e  ^E  j  ^N  CR  ↓  Forward  one line   (or N lines).",
	"  y  ^Y  k  ^P      ↑  Backward one line   (or N lines).",
	"  f  ^F  ^V  SPACE     Forward  one window (or N pages).",
	"  b  ^B  PgUp          Backward one window (or N pages).",
	"  d  ^D                Forward  one half-window (or N lines).",
	"  u  ^U                Backward one half-window (or N lines).",
	"  g  <  Home           Go to first line (or line N).",
	"  G  >  End            Go to last line  (or line N).",
	"  p  %                 Go to N percent into file.",
	"  →  l / ←  h          Scroll right / left (in -S chop mode).",
	"",
	"                         SEARCHING",
	"  /pattern             Search forward for matching line.",
	"  ?pattern             Search backward for matching line.",
	"  n                    Repeat previous search.",
	"  N                    Repeat previous search in reverse.",
	"  ESC  ^L              Clear search highlight / redraw.",
	"",
	"                      FILES & OPTIONS",
	"  :n / :p              Examine next / previous file.",
	"  -N                   Toggle line numbers.",
	"  -S                   Toggle chop long lines.",
	"  -i                   Toggle ignore-case search.",
	"  =  ^G                Show file position info.",
}

func (p *Pager) helpKey(k Key) Action {
	switch k.Code {
	case Down, Enter:
		p.helpTop = min(p.helpTop+1, max(len(helpLines)-p.bodyHeight(), 0))
	case Up:
		p.helpTop = max(p.helpTop-1, 0)
	case PageDown:
		p.helpTop = min(p.helpTop+p.bodyHeight(), max(len(helpLines)-p.bodyHeight(), 0))
	case PageUp:
		p.helpTop = max(p.helpTop-p.bodyHeight(), 0)
	case CtrlC, Escape:
		p.inHelp = false
	}
	switch k.Rune {
	case 'q', 'Q':
		p.inHelp = false
	case 'j':
		p.helpTop = min(p.helpTop+1, max(len(helpLines)-p.bodyHeight(), 0))
	case 'k':
		p.helpTop = max(p.helpTop-1, 0)
	case ' ', 'f':
		p.helpTop = min(p.helpTop+p.bodyHeight(), max(len(helpLines)-p.bodyHeight(), 0))
	case 'b':
		p.helpTop = max(p.helpTop-p.bodyHeight(), 0)
	}
	return Continue
}

func (p *Pager) helpScreen() ([]string, int, int) {
	bodyH := p.bodyHeight()
	rows := make([]string, p.h)
	for i := 0; i < bodyH; i++ {
		idx := p.helpTop + i
		if idx < len(helpLines) {
			rows[i] = truncatePlain(helpLines[idx], p.w)
		} else {
			rows[i] = "~"
		}
	}
	rows[p.h-1] = "\x1b[7mHELP -- press q to return\x1b[0m"
	return rows, p.h - 1, 0
}

// sanitizeLine expands tabs and strips/escapes control characters.
// If rawControl is true, ANSI SGR sequences (\x1b[...m) are preserved in text
// while plain always has them stripped.
func sanitizeLine(s string, rawControl bool) (text, plain string) {
	var tb, pb strings.Builder
	col := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			// Scan CSI sequence.
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j < len(s) {
				final := s[j]
				seq := s[i : j+1]
				if rawControl && final == 'm' {
					tb.WriteString(seq)
				}
				i = j + 1
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		if r == '\t' {
			spaces := TabWidth - (col % TabWidth)
			for k := 0; k < spaces; k++ {
				tb.WriteByte(' ')
				pb.WriteByte(' ')
			}
			col += spaces
			continue
		}
		if r < 0x20 || r == 0x7f {
			// Render control char safely as ^X.
			ctrl := "^" + string(rune(r^0x40))
			tb.WriteString(ctrl)
			pb.WriteString(ctrl)
			col += 2
			continue
		}
		tb.WriteRune(r)
		pb.WriteRune(r)
		col++
	}
	return tb.String(), pb.String()
}

type wrappedSeg struct {
	text  string
	plain string
}

func wrapLine(text, plain string, width int, rawControl bool) []wrappedSeg {
	if !rawControl {
		runes := []rune(plain)
		if len(runes) == 0 {
			return []wrappedSeg{{text: "", plain: ""}}
		}
		var segs []wrappedSeg
		for start := 0; start < len(runes); start += width {
			end := min(start+width, len(runes))
			s := string(runes[start:end])
			segs = append(segs, wrappedSeg{text: s, plain: s})
		}
		return segs
	}
	// ANSI-aware wrapping.
	if len(plain) == 0 {
		return []wrappedSeg{{text: text, plain: ""}}
	}
	var segs []wrappedSeg
	var tb, pb strings.Builder
	col := 0
	for i := 0; i < len(text); {
		if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '[' {
			j := i + 2
			for j < len(text) && (text[j] < 0x40 || text[j] > 0x7e) {
				j++
			}
			if j < len(text) {
				tb.WriteString(text[i : j+1])
				i = j + 1
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(text[i:])
		i += sz
		if col == width {
			segs = append(segs, wrappedSeg{text: tb.String(), plain: pb.String()})
			tb.Reset()
			pb.Reset()
			col = 0
		}
		tb.WriteRune(r)
		pb.WriteRune(r)
		col++
	}
	if tb.Len() > 0 || len(segs) == 0 {
		segs = append(segs, wrappedSeg{text: tb.String(), plain: pb.String()})
	}
	return segs
}

func sliceColumns(text string, left, width int, rawControl bool) string {
	if !rawControl {
		runes := []rune(text)
		if left >= len(runes) {
			return ""
		}
		end := min(left+width, len(runes))
		return string(runes[left:end])
	}
	var b strings.Builder
	col := 0
	for i := 0; i < len(text); {
		if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '[' {
			j := i + 2
			for j < len(text) && (text[j] < 0x40 || text[j] > 0x7e) {
				j++
			}
			if j < len(text) {
				b.WriteString(text[i : j+1])
				i = j + 1
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(text[i:])
		i += sz
		if col >= left && col < left+width {
			b.WriteRune(r)
		}
		col++
	}
	return b.String()
}

func highlightMatches(plain string, re *regexp.Regexp) string {
	locs := re.FindAllStringIndex(plain, -1)
	if len(locs) == 0 {
		return plain
	}
	var b strings.Builder
	prev := 0
	for _, loc := range locs {
		b.WriteString(plain[prev:loc[0]])
		b.WriteString("\x1b[7m")
		b.WriteString(plain[loc[0]:loc[1]])
		b.WriteString("\x1b[0m")
		prev = loc[1]
	}
	b.WriteString(plain[prev:])
	return b.String()
}

func truncatePlain(s string, w int) string {
	runes := []rune(s)
	if len(runes) <= w {
		return s
	}
	return string(runes[:w])
}
