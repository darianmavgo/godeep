package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/apps/deskmode"
	"godeep/apps/keybind"
	"godeep/kernel/input"
)

// Everything the built-in modes and key profiles ask for is something the
// desktop does.
func TestModeActions(t *testing.T) {
	check := func(where, a string) {
		if _, err := parseAction(a); err != nil {
			t.Errorf("%s: %v", where, err)
		}
	}
	for _, n := range deskmode.Names {
		m, err := deskmode.Builtin(n)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range m.AllKeys() {
			check(n+" "+k.Combo, k.Action)
		}
		var walk func(items []deskmode.Item)
		walk = func(items []deskmode.Item) {
			for _, it := range items {
				if it.Action != "" {
					check(n+" "+it.Label, it.Action)
				}
				if pane, ok := strings.CutPrefix(it.Action, "settings:"); ok {
					found := false
					for _, p := range settingsPanes {
						found = found || p.id == pane
					}
					if !found {
						t.Errorf("%s: no Settings pane %s", it.Label, pane)
					}
				}
				walk(it.Items)
			}
		}
		for _, u := range m.Menus {
			walk(u.Items)
		}
	}
	for _, p := range keybind.BuiltinProfiles() {
		for _, r := range p.Bindings {
			check(p.Name+" "+r.Combo, r.Action)
			check(p.Name+" "+r.Combo, r.FallbackAction)
		}
	}
	for _, bad := range []string{"nope", "workspace:11", "workspace:", "app:Nope", "key:SUPER + NOPE", "x:y"} {
		if _, err := parseAction(bad); err == nil {
			t.Errorf("%q is an action", bad)
		}
	}
	if a, err := parseAction("Files:/Volumes/Some Dir"); err != nil || a.kind != "files" || a.name != "/Volumes/Some Dir" {
		t.Errorf("%+v %v", a, err)
	}
}

func testMenu(anchor string) *openMenu {
	leaf := func(l string) menuItem { return menuItem{Item: deskmode.Item{Label: l, Action: "do " + l}} }
	sub := deskmode.Item{Label: "More", Items: []deskmode.Item{{Label: "Deep", Action: "deep"}}}
	m := &openMenu{id: "x", anchor: anchor, expand: func(it deskmode.Item) []menuItem {
		var out []menuItem
		for _, i := range it.Items {
			out = append(out, menuItem{Item: i})
		}
		return out
	}}
	m.levels = []menuLevel{{title: "X", sel: -1, items: []menuItem{
		leaf("One"), {Item: deskmode.Item{Rule: true}}, {Item: deskmode.Item{Label: "Off", Action: "off"}, off: true}, leaf("Two"), {Item: sub}}}}
	return m
}

func press(m *openMenu, codes ...uint16) (do string, beside int) {
	for _, c := range codes {
		do, beside = m.key(input.Event{Kind: input.KeyDown, Code: c})
	}
	return
}

func TestMenuKeys(t *testing.T) {
	const down, up, left, right, ret, esc, bs = 0x51, 0x52, 0x50, 0x4f, 0x28, 0x29, 0x2a
	for _, c := range []struct {
		anchor string
		keys   []uint16
		do     string
		beside int
	}{
		{"menu x", []uint16{ret}, "", 0}, // nothing is chosen yet
		{"menu x", []uint16{down, ret}, "do One", 0},
		{"menu x", []uint16{down, down, ret}, "do Two", 0}, // over the line and what is off
		{"menu x", []uint16{up, ret, ret}, "deep", 0},      // round the end, into the submenu
		{"menu x", []uint16{up, right, left, down, ret}, "do One", 0},
		{"menu x", []uint16{left}, "", -1},
		{"menu x", []uint16{down, right}, "", 1},
		{"menu x", []uint16{0x17, ret}, "do Two", 0}, // t
		{"menu x", []uint16{down, esc}, menuEsc, 0},
		{"", []uint16{0x17, 0x1a, ret}, "do Two", 0},            // tw
		{"", []uint16{0x07, 0x08, ret}, "deep", 0},              // de: from the submenu
		{"", []uint16{0x1b, ret}, "", 0},                        // x: nothing
		{"", []uint16{0x1b, bs, ret}, "do One", 0},              // and back
		{"", []uint16{left}, "", 0},                             // no bar menu beside it
		{"", []uint16{0x10, ret, bs, bs, bs, ret}, "do One", 0}, // m: More, in, out, untype
	} {
		do, beside := press(testMenu(c.anchor), c.keys...)
		if do != c.do || beside != c.beside {
			t.Errorf("%q %#x: %q %d, want %q %d", c.anchor, c.keys, do, beside, c.do, c.beside)
		}
	}
	// No menu to choose from: nothing moves, nothing fails.
	m := &openMenu{levels: []menuLevel{{sel: -1}}}
	if do, _ := press(m, down, up, ret); do != "" {
		t.Error(do)
	}
	if v := m.view(); len(v.Items) != 1 || !v.Items[0].Off {
		t.Errorf("%+v", v)
	}
}

func TestAppName(t *testing.T) {
	for title, want := range map[string]string{"": "Files", "term1 · sh": "Terminal", "term12 · top": "Terminal", "term · x": "term",
		"Settings": "Settings", "gio3 · Gio": "Gio Demo", "Gomium: a page": "Gomium"} {
		if got := appName(title); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
}

func TestLiveModeKeys(t *testing.T) {
	for name, want := range map[string]map[string]string{
		"macos":   {"super+space": "search", "super+q": "quit_app", "ctrl+3": "workspace:3", "ctrl+up": "mission", "super+k": ""},
		"omarchy": {"super+space": "menu:root", "super+shift+0": "move_ws:10", "super+k": "help", "ctrl+up": ""},
	} {
		m, err := deskmode.Builtin(name)
		if err != nil {
			t.Fatal(err)
		}
		dk := &desktop{}
		dk.mode.Store(newLiveMode(m))
		for combo, action := range want {
			code, mods, err := parseCombo(combo)
			if err != nil {
				t.Fatal(err)
			}
			if got := dk.modeKey(input.Event{Code: code, Mods: mods}); got != action {
				t.Errorf("%s %s: %q, want %q", name, combo, got, action)
			}
			if got := dk.modeKey(input.Event{Code: code, Mods: mods << 4}); got != action {
				t.Errorf("%s right-hand %s: %q, want %q", name, combo, got, action)
			}
		}
	}
}

func TestModeCmd(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := modeCmd(ctx, env, nil, args); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if s := run(); !strings.Contains(s, "* macos") || !strings.Contains(s, "  omarchy") {
		t.Errorf("%s", s)
	}
	run("omarchy")
	if s := run(); !strings.Contains(s, "* omarchy") {
		t.Errorf("%s", s)
	}
	run("reset", "omarchy")
	if err := modeCmd(ctx, env, nil, []string{"windows"}); err == nil {
		t.Error("there is no such mode")
	}
	var _ *bytes.Buffer = out
}
