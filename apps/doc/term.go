package doc

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Decoder turns a terminal's bytes into Keys. A terminal can't send
// Ctrl+1 or Ctrl+Shift+L, so Alt (Esc then the key) stands in:
// Alt+0..3 are the headings, Alt+L/Q/C/X list, quote, code, to-do,
// Alt+K/D delete and duplicate the line. Arrows carry xterm's modifier
// numbers (Ctrl, Alt, Shift).
type Decoder struct{ buf []byte }

// Feed takes one byte; it returns the keys it completes.
func (d *Decoder) Feed(b byte) []Key {
	d.buf = append(d.buf, b)
	k, n, ok := decode(d.buf, false)
	if !ok {
		return nil
	}
	d.buf = d.buf[n:]
	if k == nil {
		return nil
	}
	return []Key{*k}
}

// Flush ends a sequence a lone Esc started (no more bytes came).
func (d *Decoder) Flush() []Key {
	var out []Key
	for len(d.buf) > 0 {
		k, n, ok := decode(d.buf, true)
		if !ok || n == 0 {
			d.buf = nil
			break
		}
		d.buf = d.buf[n:]
		if k != nil {
			out = append(out, *k)
		}
	}
	return out
}

var altStyle = map[byte]Key{
	'0': {Rune: '0', Ctrl: true}, '1': {Rune: '1', Ctrl: true}, '2': {Rune: '2', Ctrl: true}, '3': {Rune: '3', Ctrl: true},
	'l': {Rune: 'l', Ctrl: true, Shift: true}, 'q': {Rune: 'q', Ctrl: true, Shift: true},
	'c': {Rune: 'c', Ctrl: true, Shift: true}, 'x': {Rune: 'x', Ctrl: true, Shift: true},
	'k': {Rune: 'k', Ctrl: true, Shift: true}, 'd': {Rune: 'd', Ctrl: true, Shift: true},
}

// decode reads one key from the start of b: n bytes used; ok false: wait
// for more (unless flush).
func decode(b []byte, flush bool) (*Key, int, bool) {
	c := b[0]
	switch {
	case c == 0x1b:
		if len(b) == 1 {
			if flush {
				return &Key{Name: "Escape"}, 1, true
			}
			return nil, 0, false
		}
		if b[1] == '[' || b[1] == 'O' {
			return csi(b, flush)
		}
		if k, ok := altStyle[b[1]]; ok {
			return &k, 2, true
		}
		if b[1] == 0x7f {
			return &Key{Name: "Backspace", Ctrl: true}, 2, true // Alt+Backspace: a word
		}
		k, n, ok := decode(b[1:], flush)
		if !ok {
			return nil, 0, false
		}
		if k != nil {
			k.Alt = true
		}
		return k, n + 1, true
	case c == '\r' || c == '\n':
		return &Key{Name: "Enter"}, 1, true
	case c == '\t':
		return &Key{Name: "Tab"}, 1, true
	case c == 0x7f || c == 0x08:
		return &Key{Name: "Backspace"}, 1, true
	case c < 0x20:
		return &Key{Rune: rune('a' + c - 1), Ctrl: true}, 1, true
	case c < 0x80:
		return &Key{Rune: rune(c)}, 1, true
	}
	if !utf8.FullRune(b) {
		if flush {
			return nil, len(b), true
		}
		return nil, 0, false
	}
	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError {
		return nil, n, true
	}
	return &Key{Rune: r}, n, true
}

// csi reads ESC [ params final.
func csi(b []byte, flush bool) (*Key, int, bool) {
	i := 2
	for i < len(b) && (b[i] >= '0' && b[i] <= '9' || b[i] == ';') {
		i++
	}
	if i >= len(b) {
		if flush {
			return nil, len(b), true
		}
		return nil, 0, false
	}
	params := strings.Split(string(b[2:i]), ";")
	k := Key{}
	if len(params) == 2 { // xterm: 1 + shift(1) + alt(2) + ctrl(4)
		var m int
		fmt.Sscan(params[1], &m)
		m--
		k.Shift, k.Alt, k.Ctrl = m&1 != 0, m&2 != 0, m&4 != 0
	}
	switch b[i] {
	case 'A':
		k.Name = "Up"
	case 'B':
		k.Name = "Down"
	case 'C':
		k.Name = "Right"
	case 'D':
		k.Name = "Left"
	case 'H':
		k.Name = "Home"
	case 'F':
		k.Name = "End"
	case 'Z':
		k.Name, k.Shift = "Tab", true
	case '~':
		switch params[0] {
		case "1", "7":
			k.Name = "Home"
		case "4", "8":
			k.Name = "End"
		case "3":
			k.Name = "Delete"
		case "5":
			k.Name = "PageUp"
		case "6":
			k.Name = "PageDown"
		default:
			return nil, i + 1, true
		}
	default:
		return nil, i + 1, true
	}
	return &k, i + 1, true
}

// GutterWidth is the line numbers' columns (with a space after them).
func GutterWidth(lines int) int { return max(3, len(fmt.Sprint(lines))) + 2 }

// Screen draws v for a terminal of cols x rows from row top: ANSI rows
// (the last is the status line, holding status) and where the cursor is.
// Line numbers run down the left, as in Zed.
func Screen(v View, lines, cols, rows, top int, status string) (out []string, curRow, curCol int) {
	g := GutterWidth(lines)
	h := max(1, rows-1)
	last := -1
	if top > 0 && top < len(v.Rows) {
		last = v.Rows[top-1].Line
	}
	for i := top; i < top+h; i++ {
		if i >= len(v.Rows) {
			out = append(out, "\x1b[0m\x1b[K")
			continue
		}
		r := v.Rows[i]
		num := strings.Repeat(" ", g)
		if r.Line != last {
			num = fmt.Sprintf("%*d  ", g-2, r.Line+1)
		}
		last = r.Line
		text := []rune(r.Text)
		if len(text) > cols-g {
			text = text[:max(0, cols-g)]
		}
		numStyle := "\x1b[0;2m"
		if i == v.CurRow {
			numStyle = "\x1b[0m"
		}
		out = append(out, numStyle+num+"\x1b[0m"+sgr(r)+string(text)+"\x1b[0m\x1b[K")
	}
	st := []rune(status)
	if len(st) > cols {
		st = st[:cols]
	}
	out = append(out, "\x1b[0;7m"+string(st)+strings.Repeat(" ", max(0, cols-len(st)))+"\x1b[0m")
	return out, v.CurRow - top, g + v.CurColumn
}

// sgr is a row's look on a terminal.
func sgr(r Row) string {
	if r.Border {
		return "\x1b[2m"
	}
	var s []string
	switch Block(r.Style) {
	case "h1":
		s = append(s, "1", "4")
	case "h2", "h3":
		s = append(s, "1")
	case "quote":
		s = append(s, "3")
	case "code":
		s = append(s, "36")
	case "done":
		s = append(s, "2", "9")
	}
	if Has(r.Style, "bold") {
		s = append(s, "1")
	}
	if Has(r.Style, "italic") {
		s = append(s, "3")
	}
	if len(s) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(s, ";") + "m"
}

// Scroll is the first row to show so the cursor's row is on a screen of
// h rows, moving top as little as it can.
func Scroll(top, cur, h, total int) int {
	h = max(1, h)
	if cur < top {
		top = cur
	}
	if cur >= top+h {
		top = cur - h + 1
	}
	return min(max(top, 0), max(0, total-1))
}
