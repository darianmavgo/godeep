package notes

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Colours: Tokyo Night, as the desktop's terminals (24-bit SGR).
const (
	sgrReset   = "\x1b[0m"
	sgrHeader  = "\x1b[0;1;38;2;26;27;38;48;2;122;162;247m" // dark on blue
	sgrHeadDim = "\x1b[0;38;2;26;27;38;48;2;122;162;247m"
	sgrTitle   = "\x1b[0;1;38;2;192;202;245m"
	sgrMeta    = "\x1b[0;38;2;86;95;137m"
	sgrSelT    = "\x1b[0;1;38;2;192;202;245;48;2;40;52;87m"
	sgrSelM    = "\x1b[0;38;2;154;165;206;48;2;40;52;87m"
	sgrBarOn   = "\x1b[0;38;2;122;162;247;48;2;40;52;87m"
	sgrBarOff  = "\x1b[0;38;2;86;95;137;48;2;40;52;87m"
	sgrRule    = "\x1b[0;38;2;59;66;97m"
	sgrText    = "\x1b[0;38;2;192;202;245m"
	sgrStatus  = "\x1b[0;38;2;169;177;214;48;2;36;40;59m"
	sgrMsg     = "\x1b[0;1;38;2;224;175;104m"
)

// Screen is the terminal's rows (each exactly w columns once escapes are
// left out, ending in a reset) and where the cursor goes; showCursor is
// false while the list has the keyboard.
func (a *App) Screen() (rows []string, curRow, curCol int, showCursor bool) {
	lw, ew := a.listW(), a.editW()
	// header
	left := " ✎ Notes"
	right := fmt.Sprintf("%d notes   ^N new  ^D delete  Esc list  ^Q quit ", len(a.notes))
	if a.focus == onList {
		right = fmt.Sprintf("%d notes   ↑↓ pick  ⏎ edit  ^N new  ^D delete  ^Q quit ", len(a.notes))
	}
	mid := ""
	if a.msg != "" {
		mid = "  " + a.msg
	}
	hdr := sgrHeader + left + sgrHeadDim + fit(mid, a.w-width(left)-width(right)) + right
	if width(left)+width(right) > a.w {
		hdr = sgrHeader + fit(left+mid, a.w)
	}
	rows = append(rows, hdr+sgrReset)

	body := a.h - 1
	list := a.listRows(lw, body)
	var ed []string
	var er, ec int
	if a.ed != nil {
		ed, er, ec = a.ed.Screen()
	}
	for i := range body {
		var b strings.Builder
		b.WriteString(list[i])
		b.WriteString(sgrRule + "│")
		switch {
		case i >= len(ed):
			b.WriteString(sgrText + strings.Repeat(" ", ew))
		case i == len(ed)-1:
			b.WriteString(sgrStatus + fit(ed[i], ew))
		default:
			l := ed[i]
			if l == "~"+strings.Repeat(" ", max(0, ew-1)) {
				l = strings.Repeat(" ", ew) // no vi tildes past the end
			}
			b.WriteString(sgrText + fit(l, ew))
		}
		b.WriteString(sgrReset)
		rows = append(rows, b.String())
	}
	if a.ed != nil && a.focus == onEditor {
		return rows, er + 1, lw + 1 + ec, true
	}
	return rows, 0, 0, false
}

// listRows draws the list: two rows per note (title; date and preview),
// the selected one highlighted, scrolled to keep it in view.
func (a *App) listRows(lw, n int) []string {
	per := 2
	fits := max(1, n/per)
	if a.sel >= 0 {
		if a.sel < a.listTop {
			a.listTop = a.sel
		} else if a.sel >= a.listTop+fits {
			a.listTop = a.sel - fits + 1
		}
	}
	a.listTop = max(0, min(a.listTop, len(a.notes)-fits))
	var out []string
	for i := a.listTop; i < len(a.notes) && len(out)+per <= n; i++ {
		nt := a.notes[i]
		if nt.ID == a.edID {
			nt.Text = a.live
		}
		meta := a.when(nt) + "  " + nt.Preview()
		if i == a.sel {
			bar := sgrBarOff
			if a.focus == onList {
				bar = sgrBarOn
			}
			out = append(out, bar+"▌"+sgrSelT+fit(nt.Title(), lw-1), bar+"▌"+sgrSelM+fit(meta, lw-1))
		} else {
			out = append(out, sgrTitle+" "+fit(nt.Title(), lw-1), sgrMeta+" "+fit(meta, lw-1))
		}
	}
	for len(out) < n {
		out = append(out, sgrText+strings.Repeat(" ", lw))
	}
	return out
}

// when is the note's last change: the time today, else the date.
func (a *App) when(n Note) string {
	t := n.Updated.Local()
	if y, m, d := t.Date(); y == a.now.Year() && m == a.now.Month() && d == a.now.Day() {
		return t.Format("15:04")
	}
	if t.Year() == a.now.Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2 2006")
}

// width is s's width in columns: one per rune (the terminal's font is
// monospaced and the editor counts the same way).
func width(s string) int { return utf8.RuneCountInString(s) }

// fit cuts s to w columns (with … when cut) or pads it with spaces.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if n := width(s); n <= w {
		return s + strings.Repeat(" ", w-n)
	}
	r := []rune(s)
	return string(r[:w-1]) + "…"
}
