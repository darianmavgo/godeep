package sh

import (
	"slices"
	"testing"

	"godeep/apps/keybind"
)

func labels(items []menuItem) []string {
	var out []string
	for _, it := range items {
		if !it.Rule {
			out = append(out, it.Label)
		}
	}
	return out
}

// Files offers what can be done where the right click went, as Finder does.
func TestFilesMenu(t *testing.T) {
	for _, c := range []struct {
		place string
		onRow bool
		n     int
		want  []string
	}{
		{"/Volumes/GODEEPDATA", true, 1, []string{"Open", "Rename", "Copy", "Move to Trash"}},
		{"/Volumes/GODEEPDATA", true, 3, []string{"Open", "Copy", "Move to Trash"}},
		{"/Volumes/GODEEPDATA", false, 0, []string{"New Folder", "Paste"}},
		{inTrash, true, 1, []string{"Put Back", "Delete Now"}},
		{inTrash, false, 0, []string{"Empty Trash"}},
		{"/", true, 1, []string{"Open"}},
		{"/", false, 0, nil},
	} {
		if got := labels(filesMenu(c.place, c.onRow, c.n)); !slices.Equal(got, c.want) {
			t.Errorf("%s, on a row %v, %d chosen: %q, want %q", c.place, c.onRow, c.n, got, c.want)
		}
	}
}

// Every action in the desktop's own right-click menus is one the desktop
// knows; the Edit menu's are keys or window actions.
func TestRightClickActions(t *testing.T) {
	for name, items := range map[string][]menuItem{"desktop": desktopMenu, "window": windowMenu, "terminal": terminalMenu} {
		for _, it := range items {
			if it.Rule {
				continue
			}
			if a, err := parseAction(it.Action); err != nil || a.kind == "" {
				t.Errorf("%s menu: %q does %q: %v", name, it.Label, it.Action, err)
			}
		}
	}
	for _, it := range editMenu {
		if it.Rule {
			continue
		}
		if _, ok := plainActions[it.Action]; !ok && !combo(it.Action) {
			t.Errorf("edit menu: %q does %q, neither a key nor an action", it.Label, it.Action)
		}
	}
}

func combo(s string) bool { _, err := keybind.ParseCombo(s); return err == nil }
