package menu

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Frame is the boot picker as one console write. clear erases the screen
// first; that is only for the opening paint. Later paints (a selection
// change) start at the home position and overwrite each line, so the
// panel is never blanked. The countdown itself is not a Frame: use
// CountdownPatch, which rewrites the two digit cells and nothing else.
func Frame(st *State, banner string, clear bool) string {
	var b strings.Builder
	if clear {
		b.WriteString("\x1b[2J")
	}
	b.WriteString("\x1b[H\x1b[?25l")
	line := func(format string, args ...any) {
		fmt.Fprintf(&b, format, args...)
		b.WriteString("\x1b[K\n")
	}
	line("\x1b[1;36m  GoBoot %s\x1b[0m  \x1b[90m—  Apple Silicon Direct Boot (zero m1n1 / U-Boot / GRUB)\x1b[0m", banner)
	line("\x1b[90m  ──────────────────────────────────────────────────────────────────────\x1b[0m")
	line("")
	for i, e := range st.Entries {
		num := i + 1
		if i == st.Selected {
			line("  \x1b[1;32m▸ [%d] %s\x1b[0m", num, e.Title)
			switch {
			case e.Action == "macos":
				line("        \x1b[36maction:\x1b[0m boot macOS directly (one-shot NVRAM alt-boot-volume)")
			case e.Action != "":
				line("        \x1b[36maction:\x1b[0m %s", e.Action)
			case e.Initrd != "":
				line("        \x1b[36mkernel:\x1b[0m %s  \x1b[36minitrd:\x1b[0m %s", e.Kernel, e.Initrd)
			default:
				line("        \x1b[36mkernel:\x1b[0m %s", e.Kernel)
			}
		} else {
			line("    \x1b[37m[%d] %s\x1b[0m", num, e.Title)
		}
	}
	line("")
	line("\x1b[90m  ──────────────────────────────────────────────────────────────────────\x1b[0m")
	if st.TimerStopped {
		line("  \x1b[33mCountdown paused\x1b[0m  •  ↑/↓ or j/k: select  •  Enter: boot  •  1-9: quick boot")
	} else if len(st.Entries) > 0 {
		line("  \x1b[36mBooting %s in %s s\x1b[0m  •  ↑/↓: select  •  Space: pause  •  Enter: boot now",
			st.Entries[st.Selected].Title, countdownField(st.RemainingSec))
	}
	return b.String()
}

// CountdownPatch moves the cursor onto the remaining-seconds field and
// writes that field. It does not clear or redraw the menu. The field is
// two columns, the same width Frame uses, so 10 becoming 9 does not leave
// a digit behind.
func CountdownPatch(st *State) string {
	if st == nil || len(st.Entries) == 0 || st.TimerStopped {
		return ""
	}
	row, col := countdownCell(st)
	return fmt.Sprintf("\x1b[%d;%dH\x1b[36m%s", row, col, countdownField(st.RemainingSec))
}

// countdownField is the seconds as they occupy the footer. Two columns
// until 100, which this menu does not count.
func countdownField(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 100 {
		return fmt.Sprintf("%2d", n)
	}
	return fmt.Sprintf("%d", n)
}

// countdownCell is the 1-based row and column of the seconds field.
// The row follows the menu: three preamble lines, one line per entry,
// one extra line for the selected entry's kernel, a blank line and the
// rule, then the footer. The column follows "  Booting TITLE in ".
func countdownCell(st *State) (row, col int) {
	entryLines := len(st.Entries) + 1 // the selected entry has a kernel line
	// preamble is 3 lines (banner, rule, blank), then the entries, a
	// blank, and the rule. The footer is the next line. 1-based.
	row = 3 + entryLines + 2 + 1
	title := st.Entries[st.Selected].Title
	// "  Booting " is 10 columns, " in " is 4. ANSI colors take none.
	// The console advances one column per rune, so an em dash in a
	// title is one column, not three bytes.
	col = 10 + utf8.RuneCountInString(title) + 4 + 1
	return row, col
}

func visibleLine(frame string, row, _ int) string {
	lines := strings.Split(stripANSI(frame), "\n")
	// Frame starts with a cursor-home, so line 0 is menu row 1.
	i := row - 1
	if i < 0 || i >= len(lines) {
		return ""
	}
	return lines[i]
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i < len(s) && s[i] == '[' {
			for i+1 < len(s) && !finalCSI(s[i+1]) {
				i++
			}
			if i+1 < len(s) {
				i++ // the final byte
			}
		}
	}
	return b.String()
}

func finalCSI(c byte) bool { return c >= 0x40 && c <= 0x7e }
