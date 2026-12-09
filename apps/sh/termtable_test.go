package sh

import (
	"testing"

	"godeep/kernel/vt"
)

func makeVTCols(lines ...string) [][]vt.Cell {
	rows := make([][]vt.Cell, len(lines))
	for i, line := range lines {
		cells := make([]vt.Cell, 80)
		for j := range cells {
			cells[j] = vt.Cell{R: ' ', FG: vt.Default, BG: vt.Default}
		}
		for j, r := range []rune(line) {
			if j < len(cells) {
				cells[j].R = r
			}
		}
		rows[i] = cells
	}
	return rows
}

func TestTermTableMultiColumnAndFrozenHeader(t *testing.T) {
	// Visible table with header at row 1.
	ft := detectFrozenTable(vt.Screen{
		Rows: makeVTCols(
			"godeep$ ps",
			"PID   PPID  NAME      STATE     UPTIME",
			"1     0     initd     running   12m1s",
			"52    0     goshared  running   12m0s",
			"godeep$ ",
		),
	})
	if ft == nil {
		t.Fatal("expected frozenTable for ps output")
	}
	if ft.headerVisRow != 1 || ft.pinned {
		t.Fatalf("got headerVisRow=%d pinned=%v, want 1 false", ft.headerVisRow, ft.pinned)
	}
	if ft.dataStartVis != 2 || ft.dataEndVis != 3 {
		t.Fatalf("got data [%d..%d], want [2..3]", ft.dataStartVis, ft.dataEndVis)
	}

	// Scrolled table: prompt + header scrolled above visible Rows into AboveRows.
	ft2 := detectFrozenTable(vt.Screen{
		AboveRows: makeVTCols(
			"godeep$ lsdev",
			"DEVICE  COMPATIBLE       STATE   PID",
		),
		Rows: makeVTCols(
			"nvme0   apple,ans2       ready   14",
			"wlan0   pciclass,028000  ready   58",
			"bt0     pci14e4,5f71     ready   59",
			"godeep$ ",
		),
	})
	if ft2 == nil {
		t.Fatal("expected frozenTable when header scrolled into AboveRows")
	}
	if !ft2.pinned || ft2.headerVisRow >= 0 {
		t.Fatalf("expected pinned=true headerVisRow<0, got pinned=%v headerVisRow=%d", ft2.pinned, ft2.headerVisRow)
	}
	if got := rowPlainText(ft2.header); got != "DEVICE  COMPATIBLE       STATE   PID" {
		t.Fatalf("pinned header = %q", got)
	}
}

func TestTermTableHidesHeaderOnSingleColumnOrAltScreen(t *testing.T) {
	// Single-column command: header must stay hidden even if prose has double spaces.
	ft := detectFrozenTable(vt.Screen{
		Rows: makeVTCols(
			"godeep$ dmesg",
			"[0.000] godeep 0.1.0",
			"[0.005] gpu0 ready",
			"[1.045] bt0 ready",
			"godeep$ ",
		),
	})
	if ft != nil {
		t.Fatalf("single-column output unexpectedly produced header %q", ft.headerText)
	}

	// Single-column output after an earlier table must hide the earlier table header.
	ft2 := detectFrozenTable(vt.Screen{
		AboveRows: makeVTCols(
			"godeep$ ps",
			"PID   NAME",
			"1     initd",
		),
		Rows: makeVTCols(
			"godeep$ echo hello world",
			"hello world",
			"hello again",
			"godeep$ ",
		),
	})
	if ft2 != nil {
		t.Fatalf("subsequent single-column command leaked prior header %q", ft2.headerText)
	}

	// Alternate-screen TUI apps (top, edit, micro) never get frozen table chrome.
	ftAlt := detectFrozenTable(vt.Screen{
		AltScreen: true,
		Rows: makeVTCols(
			"PID   PPID  NAME      STATE",
			"1     0     initd     running",
		),
	})
	if ftAlt != nil {
		t.Fatalf("alt screen should not freeze header, got %q", ftAlt.headerText)
	}
}
