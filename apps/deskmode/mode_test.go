package deskmode

import (
	"context"
	"testing"

	"godeep/apps/keybind"
	"godeep/fs/memfs"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// The built-in modes are whole: they pass their own check, their bar and
// key profile exist, no two keys clash, and the menus their keys open are there.
func TestBuiltins(t *testing.T) {
	for _, n := range Names {
		m, err := Builtin(n)
		if err != nil {
			t.Fatal(err)
		}
		if m.Name != n {
			t.Errorf("%s calls itself %q", n, m.Name)
		}
		if _, err := wm.Doc(m.Bar); err != nil {
			t.Errorf("%s: %v", n, err)
		}
		if _, ok := keybind.Builtin(m.Profile); !ok {
			t.Errorf("%s: no keybinding profile %s", n, m.Profile)
		}
		seen := map[string]string{}
		for _, k := range m.AllKeys() {
			c, err := keybind.NormalizeCombo(k.Combo)
			if err != nil {
				t.Fatal(err)
			}
			if was := seen[c]; was != "" {
				t.Errorf("%s: %s does both %s and %s", n, c, was, k.Action)
			}
			seen[c] = k.Action
			if k.Label == "" || k.Group == "" {
				t.Errorf("%s: %s has no label or group", n, k.Combo)
			}
			if len(k.Action) > 5 && k.Action[:5] == "menu:" && m.Menu(k.Action[5:]) == nil {
				t.Errorf("%s: %s opens no menu", n, k.Action)
			}
		}
	}
}

func TestCheck(t *testing.T) {
	for what, f := range map[string]func(*Mode){
		"windows":     func(m *Mode) { m.Windows = "stack" },
		"no title":    func(m *Mode) { m.TitleHeight = 0 },
		"menu twice":  func(m *Mode) { m.Menus = append(m.Menus, m.Menus[0]) },
		"empty item":  func(m *Mode) { m.Menus[0].Items = append(m.Menus[0].Items, Item{Label: "x"}) },
		"two things":  func(m *Mode) { m.Menus[0].Items = []Item{{Label: "x", Action: "close", Rule: true}} },
		"list":        func(m *Mode) { m.Menus[0].Items = []Item{{Label: "x", List: "nope"}} },
		"combo":       func(m *Mode) { m.Keys = []Key{{Combo: "SUPER + NOSUCH", Action: "close"}} },
		"key, no act": func(m *Mode) { m.Keys = []Key{{Combo: "SUPER + W"}} },
	} {
		m, err := Builtin("macos")
		if err != nil {
			t.Fatal(err)
		}
		if f(&m); m.Check() == nil {
			t.Errorf("%s: passes", what)
		}
	}
}

func TestKeycaps(t *testing.T) {
	mac, _ := Builtin("macos")
	om, _ := Builtin("omarchy")
	for _, c := range []struct{ combo, mac, om string }{
		{"SUPER + SHIFT + 3", "⇧⌘3", "Super+Shift+3"},
		{"SUPER + ALT + ESCAPE", "⌥⌘⎋", "Super+Alt+Escape"},
		{"SUPER + COMMA", "⌘,", "Super+,"},
		{"CTRL + UP", "⌃↑", "Ctrl+Up"},
		{"SUPER + F5", "⌘F5", "Super+F5"},
		{"SUPER + 1..0", "⌘1..0", "Super+1..0"},
	} {
		if g := mac.Keycap(c.combo); g != c.mac {
			t.Errorf("macos %s: %s", c.combo, g)
		}
		if g := om.Keycap(c.combo); g != c.om {
			t.Errorf("omarchy %s: %s", c.combo, g)
		}
	}
	if g := mac.Shortcut("close"); g != "⌘W" {
		t.Errorf("close: %s", g)
	}
	if k := om.AllKeys(); len(k) < 30 {
		t.Errorf("%d keys", len(k))
	}
}

// A mode someone changed stays theirs; one nobody changed follows the image.
func TestSeed(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	// As an older image wrote it.
	old, _ := Builtin("macos")
	old.Label = "Old"
	if err := st.Put(ctx, settings.DesktopModes, "macos", row{old, hash(old)}); err != nil {
		t.Fatal(err)
	}
	// As someone changed it.
	var mine row
	if ok, err := st.Get(ctx, settings.DesktopModes, "omarchy", &mine); err != nil || !ok {
		t.Fatal(ok, err)
	}
	mine.Label = "Mine"
	if err := st.Put(ctx, settings.DesktopModes, "omarchy", mine); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	if m, err := Load(ctx, st, "macos"); err != nil || m.Label != "macOS" {
		t.Errorf("not refreshed: %q %v", m.Label, err)
	}
	if m, err := Load(ctx, st, "omarchy"); err != nil || m.Label != "Mine" {
		t.Errorf("an edit was lost: %q %v", m.Label, err)
	}
	if err := Reset(ctx, st, "omarchy"); err != nil {
		t.Fatal(err)
	}
	if m, err := Load(ctx, st, "omarchy"); err != nil || m.Label != "Omarchy" {
		t.Errorf("not reset: %q %v", m.Label, err)
	}
}

func TestSwitch(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	if n := Current(ctx, st); n != "macos" {
		t.Errorf("at first %s", n)
	}
	if err := keybind.SetActive(ctx, st, keybind.Active{Profile: "macos", Target: "both"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Switch(ctx, st, "omarchy"); err != nil {
		t.Fatal(err)
	}
	if n := Current(ctx, st); n != "omarchy" {
		t.Errorf("then %s", n)
	}
	if a, _, _ := keybind.GetActive(ctx, st); a.Profile != "omarchy" || a.Target != "both" {
		t.Errorf("keys %+v", a)
	}
	r, err := st.Query(ctx, "SELECT name, keys, windows FROM desktop_modes WHERE active", false)
	if err != nil || len(r.Rows) != 1 || r.Rows[0][0] != "omarchy" || r.Rows[0][2] != "tile" {
		t.Errorf("view: %v %v", r.Rows, err)
	}
	if _, err := Switch(ctx, st, "nope"); err == nil {
		t.Error("switched to a mode that doesn't exist")
	}
}
