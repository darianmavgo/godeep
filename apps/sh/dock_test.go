package sh

import (
	"testing"

	"godeep/kernel/wm"
)

func TestBuildDockItems(t *testing.T) {
	pref := dockPref{
		Enabled: true,
		Side:    "bottom",
		Size:    44,
		Pinned:  []string{"Files", "Terminal"},
	}
	wins := []wm.WindowState{
		{Title: "term1 · sh", Visible: true, Focused: true},
		{Title: "Gomium: home", Visible: false, Hidden: true},
		{Title: "Edit", Visible: true},
	}

	// Disabled automatically in omarchy mode.
	cfg, items := buildDockItems(pref, wins, "omarchy")
	if cfg.Enabled || len(items) != 0 {
		t.Fatalf("omarchy: expected disabled empty dock, got %+v %+v", cfg, items)
	}

	cfg, items = buildDockItems(pref, wins, "macos")
	if !cfg.Enabled {
		t.Fatal("macos: expected enabled dock")
	}
	// Expected: Files (pinned), Terminal (pinned+running+focused), Edit (running),
	// Gomium (running non-pinned), Gomium minimized chip, Trash.
	if len(items) != 6 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	if items[0].App != "Files" || items[0].Running {
		t.Errorf("items[0] = %+v, want Files (not running)", items[0])
	}
	if items[1].App != "Terminal" || !items[1].Running || !items[1].Focused {
		t.Errorf("items[1] = %+v, want Terminal (running+focused)", items[1])
	}
	if !items[4].Hidden || items[4].App != "Gomium: home" {
		t.Errorf("items[4] = %+v, want minimized chip", items[4])
	}
	if !items[5].Trash || items[5].App != "Trash" {
		t.Errorf("items[5] = %+v, want Trash last", items[5])
	}
}

func TestDockDisabledByDefault(t *testing.T) {
	if defDock.Enabled {
		t.Fatal("expected bottom Dock to be disabled by default")
	}
	cfg, items := buildDockItems(defDock, nil, "macos")
	if cfg.Enabled || len(items) != 0 {
		t.Fatalf("expected disabled empty dock for default prefs, got %+v %+v", cfg, items)
	}
}
