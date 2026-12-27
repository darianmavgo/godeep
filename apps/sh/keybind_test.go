package sh

import (
	"context"
	"strings"
	"testing"

	"godeep/apps/keybind"
	"godeep/kernel/input"
)

func TestKeybindCmd(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)

	if err := keybindCmd(ctx, env, nil, []string{"ls"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"macos", "omarchy"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("keybind ls missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	if err := keybindCmd(ctx, env, nil, []string{"macos", "--target", "godeep"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `set to "macos"`) {
		t.Fatalf("apply output:\n%s", out.String())
	}

	out.Reset()
	if err := keybindCmd(ctx, env, nil, []string{"status"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "active profile: macos") {
		t.Fatalf("status output:\n%s", out.String())
	}

	out.Reset()
	if err := keybindCmd(ctx, env, nil, []string{"show", "macos"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "SUPER + W") || !strings.Contains(out.String(), "send CTRL + W") {
		t.Fatalf("show output:\n%s", out.String())
	}
}

func TestSuperKeyBrowserAndCloseApp(t *testing.T) {
	if a, err := parseAction("close_app"); err != nil || a.kind != "quit_app" {
		t.Fatalf("parseAction(close_app) = %+v, %v; want quit_app", a, err)
	}

	browser := keybind.WindowContext{IsBrowser: true, Class: "Gomium", Title: "Gomium"}
	term := keybind.WindowContext{IsTerminal: true, Class: "term1", Title: "term1"}
	superL := input.Event{Kind: input.KeyDown, Code: 0x0f, Mods: input.ModLGUI}
	superW := input.Event{Kind: input.KeyDown, Code: 0x1a, Mods: input.ModLGUI}
	superQ := input.Event{Kind: input.KeyDown, Code: 0x14, Mods: input.ModLGUI}

	for _, name := range []string{"macos", "omarchy"} {
		p, ok := keybind.Builtin(name)
		if !ok {
			t.Fatalf("missing profile %q", name)
		}
		dk := &desktop{}
		dk.kb.Store(&p)

		// Browser: Super+L (focus omnibar) and Super+W (close tab) pass straight to Gomium, Super+Q quits entire browser.
		if act, handled := dk.superKey(superL, browser); handled || act != "pass" {
			t.Errorf("%s browser Super+L = (%q, %v), want (\"pass\", false)", name, act, handled)
		}
		if act, handled := dk.superKey(superW, browser); handled || act != "pass" {
			t.Errorf("%s browser Super+W = (%q, %v), want (\"pass\", false)", name, act, handled)
		}
		if act, handled := dk.superKey(superQ, browser); !handled || act != "quit_app" {
			t.Errorf("%s browser Super+Q = (%q, %v), want (\"quit_app\", true)", name, act, handled)
		}
		// Terminal: Super+W still closes the terminal window.
		if act, handled := dk.superKey(superW, term); !handled || act != "close" {
			t.Errorf("%s terminal Super+W = (%q, %v), want (\"close\", true)", name, act, handled)
		}
	}
}
