package sh

import (
	"testing"
	"time"

	"godeep/kernel/wm"
)

func TestGroupSwitcherItems(t *testing.T) {
	wins := []wm.WindowState{
		{Title: "term1 · sh", Hidden: true},
		{Title: "Files", Hidden: false},
		{Title: "Gomium: docs", Hidden: true},
		{Title: "term2 · top", Hidden: false},
	}
	got := groupSwitcherItems(wins)
	if len(got) != 3 {
		t.Fatalf("got %d items: %+v", len(got), got)
	}
	// MRU order: bottom-to-top in WindowState means last window is frontmost.
	if got[0].App != "Terminal" || got[0].Windows != 2 || got[0].Hidden {
		t.Errorf("got[0] = %+v, want Terminal (2, visible)", got[0])
	}
	if got[1].App != "Gomium" || got[1].Windows != 1 || !got[1].Hidden {
		t.Errorf("got[1] = %+v, want Gomium (1, hidden)", got[1])
	}
	if got[2].App != "Files" || got[2].Windows != 1 || got[2].Hidden {
		t.Errorf("got[2] = %+v, want Files (1, visible)", got[2])
	}
}

func TestFilterAndSortProcRows(t *testing.T) {
	rows := []actProcRow{
		{PID: 10, Name: "sshd", State: "running", Goroutines: 4, Uptime: time.Minute},
		{PID: 2, Name: "desktop", State: "running", Goroutines: 12, Uptime: 2 * time.Minute},
		{PID: 5, Name: "netd", State: "running", Goroutines: 3, Uptime: 2 * time.Minute},
	}

	byPID := filterAndSortProcRows(rows, "", sortByPID)
	if byPID[0].PID != 2 || byPID[1].PID != 5 || byPID[2].PID != 10 {
		t.Errorf("sortByPID: %+v", byPID)
	}

	byName := filterAndSortProcRows(rows, "", sortByName)
	if byName[0].Name != "desktop" || byName[1].Name != "netd" || byName[2].Name != "sshd" {
		t.Errorf("sortByName: %+v", byName)
	}

	byG := filterAndSortProcRows(rows, "", sortByG)
	if byG[0].PID != 2 || byG[1].PID != 10 || byG[2].PID != 5 {
		t.Errorf("sortByG: %+v", byG)
	}

	filtered := filterAndSortProcRows(rows, "ssh", sortByPID)
	if len(filtered) != 1 || filtered[0].Name != "sshd" {
		t.Errorf("filter ssh: %+v", filtered)
	}
}

func TestFormatCPUPercent(t *testing.T) {
	if got := formatCPUPercent(0, false); got != "—" {
		t.Errorf("not ok: %q", got)
	}
	if got := formatCPUPercent(42.6, true); got != "43%" {
		t.Errorf("ok: %q", got)
	}
}
