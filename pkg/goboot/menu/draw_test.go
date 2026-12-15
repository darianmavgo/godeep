package menu

import (
	"strconv"
	"strings"
	"testing"
)

func twoOS() *State {
	return NewState(&Config{
		Timeout: 5,
		Default: "godeep",
		Entries: []Entry{
			{ID: "godeep", Title: "GoDeep", Part: "a", Kernel: "Image.gz"},
			{ID: "omarchy", Title: "Omarchy", Part: "b", Kernel: "vmlinuz", Initrd: "initramfs"},
		},
	})
}

func TestFrameClearsOnlyWhenAsked(t *testing.T) {
	st := twoOS()
	if !strings.Contains(Frame(st, "dev", true), "\x1b[2J") {
		t.Fatal("the opening paint should clear once")
	}
	again := Frame(st, "dev", false)
	if strings.Contains(again, "\x1b[2J") {
		t.Fatal("a later paint blanked the screen")
	}
	if !strings.Contains(again, "GoDeep") || !strings.Contains(again, "Omarchy") {
		t.Fatal(again)
	}
}

func TestCountdownPatchRewritesOnlyTheNumber(t *testing.T) {
	st := twoOS()
	frame := Frame(st, "dev", true)
	row, col := countdownCell(st)
	footer := visibleLine(frame, row, col)
	if !strings.Contains(footer, "Booting GoDeep in  5 s") {
		t.Fatalf("footer row %d: %q", row, footer)
	}
	// The two digit columns are the field CountdownPatch overwrites.
	if got := runesAt(footer, col, 2); got != " 5" {
		t.Fatalf("digits at column %d: %q in %q", col, got, footer)
	}

	st.RemainingSec = 4
	patch := CountdownPatch(st)
	if strings.Contains(patch, "\x1b[2J") || strings.Contains(patch, "GoDeep") || strings.Contains(patch, "Omarchy") || strings.Contains(patch, "\n") {
		t.Fatalf("patch repaints the menu: %q", patch)
	}
	want := "\x1b[" + strconv.Itoa(row) + ";" + strconv.Itoa(col) + "H\x1b[36m 4"
	if patch != want {
		t.Fatalf("patch = %q, want %q", patch, want)
	}
}

func TestCountdownColumnCountsRunes(t *testing.T) {
	st := twoOS()
	st.Selected = 1
	st.Entries[1].Title = "Omarchy Linux (direct — no U-Boot/GRUB)"
	frame := Frame(st, "dev", false)
	row, col := countdownCell(st)
	footer := visibleLine(frame, row, col)
	if got := runesAt(footer, col, 2); got != " 5" {
		t.Fatalf("digits at column %d: %q in %q", col, got, footer)
	}
	// A byte count of the em dash would land two columns too far.
	if col == 10+len(st.Entries[1].Title)+4+1 {
		t.Fatal("column counted the em dash as three bytes")
	}
}

func runesAt(s string, col, n int) string {
	r := []rune(s)
	i := col - 1
	if i < 0 || i+n > len(r) {
		return ""
	}
	return string(r[i : i+n])
}

func TestCountdownFieldKeepsItsWidth(t *testing.T) {
	if countdownField(10) != "10" || countdownField(9) != " 9" || len(countdownField(9)) != len(countdownField(10)) {
		t.Fatalf("fields %q %q", countdownField(10), countdownField(9))
	}
}
