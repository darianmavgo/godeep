package sh

import (
	"slices"
	"strings"
	"testing"

	"godeep/apps/deskmode"
	"godeep/kernel/input"
)

func TestBarMenusForApp(t *testing.T) {
	mac, err := deskmode.Builtin("macos")
	if err != nil {
		t.Fatal(err)
	}
	labels := func(app string) []string {
		var out []string
		for _, bm := range barMenusForApp(&mac, app) {
			out = append(out, bm.Label)
		}
		return out
	}

	g := labels("Gomium")
	if !slices.Contains(g, "History") || !slices.Contains(g, "Tabs") {
		t.Fatalf("Gomium menus missing History/Tabs: %v", g)
	}
	if !slices.Contains(labels("Files"), "Folder") {
		t.Fatalf("Files menus missing Folder")
	}
	if !slices.Contains(labels("Terminal"), "Shell") {
		t.Fatalf("Terminal menus missing Shell")
	}
	if !slices.Contains(labels("Edit"), "Find") {
		t.Fatalf("Edit menus missing Find")
	}
	base := labels("Settings")
	if slices.Contains(base, "History") || slices.Contains(base, "Folder") {
		t.Fatalf("Settings should not have app extras: %v", base)
	}
}

func TestHelpMenuSearch(t *testing.T) {
	mac, err := deskmode.Builtin("macos")
	if err != nil {
		t.Fatal(err)
	}
	items := helpSearchItems(&mac, "Gomium")
	if len(items) == 0 {
		t.Fatal("expected searchable items")
	}
	m := &openMenu{
		id:         "help",
		anchor:     "menu help",
		searchable: true,
		levels:     []menuLevel{{title: "Help", items: items, sel: -1}},
	}
	// Type "half"
	for _, ch := range "half" {
		m.key(input.Event{Kind: input.KeyDown, Typed: true, Text: string(ch)})
	}
	shown := m.shown()
	if len(shown) < 2 {
		t.Fatalf("searching 'half' returned %d items: %+v", len(shown), shown)
	}
	found := false
	for _, it := range shown {
		if strings.Contains(it.Label, "Window") && strings.Contains(it.Label, "Left Half") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected 'Window ▸ Left Half' in %+v", shown)
	}
}
