package keybind

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/input"
	"godeep/pkg/settings"
)

func TestParseComboAndNormalize(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantHID uint16
		hyprKey string
	}{
		{"Cmd+w", "SUPER + W", 0x1a, "SUPER + W"},
		{"Super + Shift + t", "SUPER + SHIFT + T", 0x17, "SUPER + SHIFT + T"},
		{"super+1", "SUPER + 1", 0x1e, "SUPER + code:10"},
		{"Super+Alt+9", "SUPER + ALT + 9", 0x26, "SUPER + ALT + code:18"},
		{"Super+0", "SUPER + 0", 0x27, "SUPER + code:19"},
		{"Super+=", "SUPER + EQUAL", 0x2e, "SUPER + code:21"},
		{"Super+-", "SUPER + MINUS", 0x2d, "SUPER + code:20"},
		{"Super+[", "SUPER + BRACKETLEFT", 0x2f, "SUPER + BRACKETLEFT"},
		{"Ctrl+Shift+Q", "CTRL + SHIFT + Q", 0x14, "CTRL + SHIFT + Q"},
		{"Opt+Left", "ALT + LEFT", 0x50, "ALT + LEFT"},
	}
	for _, tc := range cases {
		ch, err := ParseCombo(tc.in)
		if err != nil {
			t.Fatalf("ParseCombo(%q): %v", tc.in, err)
		}
		if got := ch.String(); got != tc.want {
			t.Errorf("ParseCombo(%q).String() = %q, want %q", tc.in, got, tc.want)
		}
		if ch.Code != tc.wantHID {
			t.Errorf("ParseCombo(%q).Code = %#x, want %#x", tc.in, ch.Code, tc.wantHID)
		}
		if got := ch.HyprBindCombo(); got != tc.hyprKey {
			t.Errorf("ParseCombo(%q).HyprBindCombo() = %q, want %q", tc.in, got, tc.hyprKey)
		}
	}

	if _, err := ParseCombo(""); err == nil {
		t.Error("expected error for empty combo")
	}
	if _, err := ParseCombo("SUPER +"); err == nil {
		t.Error("expected error for modifier-only combo")
	}
	if _, err := ParseCombo("SUPER + A + B"); err == nil {
		t.Error("expected error for multiple keys")
	}
}

func TestMacOSProfileLookupScoping(t *testing.T) {
	p, ok := Builtin("macos")
	if !ok {
		t.Fatal("builtin macos profile missing")
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("macos.Validate(): %v", err)
	}

	browser := WindowContext{IsBrowser: true, Class: "google-chrome", Title: "Google Chrome"}
	term := WindowContext{IsTerminal: true, Class: "com.mitchellh.ghostty", Title: "term1"}
	editor := WindowContext{IsTerminal: false, IsBrowser: false, Class: "code", Title: "main.go"}

	// Super+W in Chrome -> Ctrl+W; in terminal -> close
	superW := input.Event{Kind: input.KeyDown, Code: 0x1a, Mods: input.ModLGUI}
	m, ok := p.Lookup(superW, browser)
	if !ok || !m.HasSend || m.Send != "CTRL + W" {
		t.Fatalf("Super+W in browser = %+v (ok=%v), want Send CTRL + W", m, ok)
	}
	m, ok = p.Lookup(superW, term)
	if !ok || m.Action != "close" {
		t.Fatalf("Super+W in terminal = %+v (ok=%v), want Action close", m, ok)
	}

	// Super+T in Chrome -> Ctrl+T; in terminal -> float
	superT := input.Event{Kind: input.KeyDown, Code: 0x17, Mods: input.ModLGUI}
	m, ok = p.Lookup(superT, browser)
	if !ok || m.Send != "CTRL + T" {
		t.Fatalf("Super+T in browser = %+v, want Send CTRL + T", m)
	}
	m, ok = p.Lookup(superT, term)
	if !ok || m.Action != "float" {
		t.Fatalf("Super+T in terminal = %+v, want Action float", m)
	}

	// Super+Q in Chrome -> close_app; elsewhere -> quit_app
	superQ := input.Event{Kind: input.KeyDown, Code: 0x14, Mods: input.ModLGUI}
	m, ok = p.Lookup(superQ, browser)
	if !ok || m.Action != "close_app" {
		t.Fatalf("Super+Q in browser = %+v, want Action close_app", m)
	}
	m, ok = p.Lookup(superQ, term)
	if !ok || m.Action != "quit_app" {
		t.Fatalf("Super+Q in terminal = %+v, want Action quit_app", m)
	}

	// Super+1 in Chrome -> Ctrl+1; in terminal -> workspace:1
	super1 := input.Event{Kind: input.KeyDown, Code: 0x1e, Mods: input.ModLGUI}
	m, ok = p.Lookup(super1, browser)
	if !ok || m.Send != "CTRL + 1" {
		t.Fatalf("Super+1 in browser = %+v, want Send CTRL + 1", m)
	}
	m, ok = p.Lookup(super1, term)
	if !ok || m.Action != "workspace:1" {
		t.Fatalf("Super+1 in terminal = %+v, want Action workspace:1", m)
	}

	// Super+Alt+1 always switches to workspace 1, even in Chrome!
	superAlt1 := input.Event{Kind: input.KeyDown, Code: 0x1e, Mods: input.ModLGUI | input.ModLAlt}
	m, ok = p.Lookup(superAlt1, browser)
	if !ok || m.Action != "workspace:1" {
		t.Fatalf("Super+Alt+1 in browser = %+v, want Action workspace:1", m)
	}

	// Super+F in editor/browser -> Ctrl+F; in terminal -> fullscreen
	superF := input.Event{Kind: input.KeyDown, Code: 0x09, Mods: input.ModLGUI}
	m, ok = p.Lookup(superF, editor)
	if !ok || m.Send != "CTRL + F" {
		t.Fatalf("Super+F in editor = %+v, want Send CTRL + F", m)
	}
	m, ok = p.Lookup(superF, term)
	if !ok || m.Action != "fullscreen" {
		t.Fatalf("Super+F in terminal = %+v, want Action fullscreen", m)
	}
}

func TestRenderOmarchyLua(t *testing.T) {
	p, _ := Builtin("macos")
	lua := RenderOmarchyLua(p)

	wantSnippets := []string{
		ManagedBanner,
		`hl.dsp.send_key_state`,
		`hl.get_active_window()`,
		`hl.unbind("SUPER + L")`,
		`hl.unbind("SUPER + SHIFT + T")`,
		`hl.unbind("SUPER + code:10")`,
		`o.rebind("SUPER + W"`,
		`send_keys("CTRL", "W")`,
		`o.rebind("SUPER + T"`,
		`send_keys("CTRL", "T")`,
		`o.rebind("SUPER + Q"`,
		`close_app()`,
		`o.rebind("SUPER + code:10"`,
		`send_keys("CTRL", "1")`,
		`hl.dsp.focus({ workspace = 1 })`,
		`o.rebind("SUPER + ALT + code:10"`,
	}
	for _, s := range wantSnippets {
		if !strings.Contains(lua, s) {
			t.Errorf("RenderOmarchyLua(macos) missing %q", s)
		}
	}

	om, _ := Builtin("omarchy")
	omLua := RenderOmarchyLua(om)
	if !strings.Contains(omLua, "Stock Omarchy defaults active") {
		t.Errorf("RenderOmarchyLua(omarchy) should restore stock defaults, got:\n%s", omLua)
	}
}

func TestDBPersistenceAndCLI(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))

	// Seed and list via Run
	var buf bytes.Buffer
	if err := Run(ctx, st, &buf, []string{"ls"}); err != nil {
		t.Fatalf("Run ls: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"macos", "omarchy"} {
		if !strings.Contains(out, want) {
			t.Errorf("ls output missing %q:\n%s", want, out)
		}
	}

	// Activate macos for godeep target (no host FS side effects in unit test)
	buf.Reset()
	if err := Run(ctx, st, &buf, []string{"macos", "--target", "godeep"}); err != nil {
		t.Fatalf("Run macos --target godeep: %v", err)
	}
	p, a, err := ActiveProfile(ctx, st)
	if err != nil {
		t.Fatalf("ActiveProfile: %v", err)
	}
	if p.Name != "macos" || a.Profile != "macos" || a.Target != TargetGoDeep {
		t.Fatalf("got active=(%s, %+v), want macos/godeep", p.Name, a)
	}

	// Verify SQLite views exist and return rows
	res, err := st.Query(ctx, "SELECT name, bindings FROM keybind_profiles ORDER BY name", false)
	if err != nil {
		t.Fatalf("SELECT keybind_profiles: %v", err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("keybind_profiles rows = %d, want 2", len(res.Rows))
	}
	res, err = st.Query(ctx, "SELECT profile, apply_target FROM keybind_active", false)
	if err != nil {
		t.Fatalf("SELECT keybind_active: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != "macos" {
		t.Fatalf("keybind_active rows = %v, want [[macos godeep]]", res.Rows)
	}

	// Clone and customize a profile
	buf.Reset()
	if err := Run(ctx, st, &buf, []string{"clone", "macos", "myfav"}); err != nil {
		t.Fatalf("Run clone: %v", err)
	}
	buf.Reset()
	if err := Run(ctx, st, &buf, []string{"set", "myfav", "Super+E", "--send", "Ctrl+E", "--when", "browser", "--desc", "Search bar"}); err != nil {
		t.Fatalf("Run set: %v", err)
	}
	custom, ok, err := Get(ctx, st, "myfav")
	if err != nil || !ok {
		t.Fatalf("Get myfav: ok=%v err=%v", ok, err)
	}
	superE := input.Event{Kind: input.KeyDown, Code: 0x08, Mods: input.ModLGUI}
	m, ok := custom.Lookup(superE, WindowContext{IsBrowser: true})
	if !ok || m.Send != "CTRL + E" {
		t.Fatalf("custom Super+E = %+v (ok=%v), want CTRL + E", m, ok)
	}

	// Remove rule & delete profile
	buf.Reset()
	if err := Run(ctx, st, &buf, []string{"rm", "myfav", "Super+E"}); err != nil {
		t.Fatalf("Run rm: %v", err)
	}
	buf.Reset()
	if err := Run(ctx, st, &buf, []string{"rm-profile", "myfav"}); err != nil {
		t.Fatalf("Run rm-profile: %v", err)
	}
	if _, ok, _ := Get(ctx, st, "myfav"); ok {
		t.Fatal("myfav should be deleted")
	}
}

// A browser gets every shortcut that Chromium has on a Mac, and what the
// desktop does with those stays for the other windows.
func TestMacOSProfileGivesTheBrowserItsKeys(t *testing.T) {
	p, _ := Builtin("macos")
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, combo := range []string{"L", "D", "ALT + B", "SHIFT + B", "Y", "F", "G", "SHIFT + G", "R", "SHIFT + R", "PERIOD", "S", "P",
		"ALT + U", "ALT + I", "ALT + J", "ALT + C", "SHIFT + C", "BRACKETLEFT", "BRACKETRIGHT", "EQUAL", "SHIFT + EQUAL", "MINUS", "0",
		"SHIFT + H", "SHIFT + J", "ALT + L", "SHIFT + BACKSPACE", "COMMA", "N", "T", "SHIFT + T", "W", "SHIFT + W",
		"SHIFT + BRACKETRIGHT", "SHIFT + BRACKETLEFT", "ALT + LEFT", "ALT + RIGHT", "1", "9"} {
		ch, err := ParseCombo("SUPER + " + combo)
		if err != nil {
			t.Fatal(err)
		}
		e := input.Event{Kind: input.KeyDown, Code: ch.Code, Mods: input.ModLGUI}
		if ch.Shift {
			e.Mods |= input.ModLShift
		}
		if ch.Alt {
			e.Mods |= input.ModLAlt
		}
		if m, ok := p.Lookup(e, WindowContext{IsBrowser: true}); !ok || !m.HasSend {
			t.Errorf("%s doesn't reach the browser: %+v", combo, m)
		}
	}
	e := input.Event{Kind: input.KeyDown, Code: 0x0d, Mods: input.ModLGUI | input.ModLShift}
	if m, _ := p.Lookup(e, WindowContext{IsTerminal: true}); m.HasSend || m.Action != "none" {
		t.Errorf("Super+Shift+J in a terminal: %+v", m)
	}
}

// A profile that was saved before gets the later keys as it is read, once: what
// it says itself stays, and a key that is taken out then stays out.
func TestSavedProfileGetsLaterKeys(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	old := Profile{Name: "macos", Bindings: []Rule{{Combo: "SUPER + Y", Action: "float"}}}
	if err := Put(ctx, st, old); err != nil {
		t.Fatal(err)
	}
	get := func(combo string) (r Rule, ok bool) {
		p, _, err := ActiveProfile(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Bindings {
			if r.Combo == combo {
				return r, true
			}
		}
		return r, false
	}
	if err := SetActive(ctx, st, Active{Profile: "macos", Target: TargetGoDeep}); err != nil {
		t.Fatal(err)
	}
	if r, _ := get("SUPER + Y"); r.Action != "float" {
		t.Errorf("the owner's own key is %+v", r)
	}
	if r, _ := get("SUPER + SHIFT + J"); r.When != "browser" {
		t.Errorf("the later key is %+v", r)
	}
	p, _, _ := Get(ctx, st, "macos")
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok, err := p.RemoveRule("SUPER + SHIFT + J"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := Put(ctx, st, p); err != nil {
		t.Fatal(err)
	}
	if _, ok := get("SUPER + SHIFT + J"); ok {
		t.Error("a key that was taken out is back")
	}
}
