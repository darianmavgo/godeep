package sh

import (
	"testing"
	"time"

	"godeep/pkg/settings"
)

func TestMonthGrid(t *testing.T) {
	// December 2026 starts on Tuesday (column 2) and has 31 days.
	g := monthGrid(2026, time.December)
	if g[0][0] != 0 || g[0][1] != 0 || g[0][2] != 1 {
		t.Fatalf("Dec 2026 row 0 = %v, want [0 0 1 ...]", g[0])
	}
	count := 0
	for r := range 6 {
		for c := range 7 {
			if g[r][c] != 0 {
				count++
			}
		}
	}
	if count != 31 {
		t.Fatalf("Dec 2026 days = %d, want 31", count)
	}

	// Leap year Feb 2024 has 29 days; Feb 2026 has 28 days.
	countDays := func(y int, m time.Month) int {
		gr := monthGrid(y, m)
		n := 0
		for r := range 6 {
			for c := range 7 {
				if gr[r][c] != 0 {
					n++
				}
			}
		}
		return n
	}
	if got := countDays(2024, time.February); got != 29 {
		t.Errorf("Feb 2024 = %d, want 29", got)
	}
	if got := countDays(2026, time.February); got != 28 {
		t.Errorf("Feb 2026 = %d, want 28", got)
	}
}

func TestGroupNotifications(t *testing.T) {
	list := []settings.Notification{
		{ID: 1, App: "Mail", Title: "A"},
		{ID: 2, App: "System", Title: "B"},
		{ID: 3, App: "Mail", Title: "C"},
		{ID: 4, App: "", Title: "D"},
	}
	groups := groupNotifications(list)
	if len(groups) != 2 {
		t.Fatalf("got %d groups: %+v", len(groups), groups)
	}
	if groups[0].App != "Mail" || len(groups[0].Items) != 2 {
		t.Errorf("group[0] = %+v, want Mail (2)", groups[0])
	}
	if groups[1].App != "System" || len(groups[1].Items) != 2 {
		t.Errorf("group[1] = %+v, want System (2)", groups[1])
	}
}
