package sh

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"godeep/kernel/input"
	"godeep/kernel/ipc"
)

func TestParseCombo(t *testing.T) {
	for _, c := range []struct {
		in   string
		code uint16
		mods byte
	}{
		{"super+enter", 0x28, input.ModLGUI},
		{"Super+Return", 0x28, input.ModLGUI},
		{"esc", 0x29, 0},
		{"super+shift+2", 0x1f, input.ModLGUI | input.ModLShift},
		{"ctrl+c", 0x06, input.ModLCtrl},
		{"super+plus", 0x2e, input.ModLGUI},
		{"super+left", 0x50, input.ModLGUI},
	} {
		code, mods, err := parseCombo(c.in)
		if err != nil || code != c.code || mods != c.mods {
			t.Errorf("parseCombo(%q) = %#x %#x %v, want %#x %#x", c.in, code, mods, err, c.code, c.mods)
		}
	}
	for _, bad := range []string{"hyper+a", "super+nosuchkey", ""} {
		if _, _, err := parseCombo(bad); err == nil {
			t.Errorf("parseCombo(%q): no error", bad)
		}
	}
	if got := unescapeLook(`ls\n\e[A\\x\t`); got != "ls\n\x1b[A\\x\t" {
		t.Errorf("unescapeLook = %q", got)
	}
}

func TestLook(t *testing.T) {
	s := newShell(t)
	got := make(chan *desktop, 1)
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runDesktop(ctx, s.env, s.sh, memDisplay{1280, 800}, nil, 1, func(dk *desktop) { got <- dk })
	}()
	<-got
	port := func() *ipc.Port[LookReq, []byte] {
		var p *ipc.Port[LookReq, []byte]
		waitUntil(t, "desktop port", func() bool {
			var err error
			p, err = ipc.Lookup[LookReq, []byte](s.env.Ports, LookPort)
			return err == nil && p.Servers() > 0
		})
		return p
	}()
	state := func() LookState {
		t.Helper()
		b, err := port.Call(ctx, LookReq{Op: "state"})
		if err != nil {
			t.Fatal(err)
		}
		var st LookState
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return st
	}
	waitUntil(t, "a terminal with a prompt", func() bool {
		st := state()
		return len(st.Terminals) == 1 && strings.Contains(strings.Join(st.Terminals[0].Lines, "\n"), "godeep$")
	})

	// the builtin types into the focused terminal
	s.must(`look type 'echo look-ok\n'`)
	waitUntil(t, "typed command ran", func() bool {
		st := state()
		return strings.Count(strings.Join(st.Terminals[0].Lines, "\n"), "look-ok") >= 2
	})
	st := state()
	lt := st.Terminals[0]
	w := st.Windows[lt.Window]
	if !w.Focused || lt.Cols < 20 || lt.Rows < 5 || lt.CellW == 0 || lt.CellH == 0 || !lt.Origin.In(w.Content) {
		t.Fatalf("terminal %+v in window %+v", lt, w)
	}

	// a key combo goes through the compositor's key handler: a 2nd terminal
	s.must("look key super+enter")
	waitUntil(t, "second terminal", func() bool { return len(state().Terminals) == 2 })
	// tiled side by side, each terminal's grid shrinks to its window
	waitUntil(t, "terminal grids fit their tiled windows", func() bool {
		st := state()
		for _, lt := range st.Terminals {
			c := st.Windows[lt.Window].Content
			grid := image.Rect(lt.Origin.X, lt.Origin.Y, lt.Origin.X+lt.Cols*lt.CellW, lt.Origin.Y+lt.Rows*lt.CellH)
			if !grid.In(c) || lt.Cols*lt.CellW < c.Dx()-2*20-2*lt.CellW {
				return false
			}
		}
		return len(st.Terminals) == 2
	})

	// the frame decodes, at the screen's size
	b, err := port.Call(ctx, LookReq{Op: "png"})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 800 {
		t.Fatalf("png %v", img.Bounds())
	}

	if _, err := s.run("look click 5000 1"); err == nil {
		t.Fatal("off-screen click: no error")
	}
	if _, err := s.run("look key super+bogus"); err == nil {
		t.Fatal("bad combo: no error")
	}
	s.must("look click 640 400")

	s.must("look key super+q") // the quit screen
	waitUntil(t, "the quit screen", func() bool {
		out, err := s.run("look state")
		return err == nil && strings.Contains(out, `"Overlay": "Quit"`)
	})
	s.must("look key super+q") // again: leave
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := s.run("look state"); err == nil {
		t.Fatal("look with no desktop: no error")
	}
}

func TestParseComboModifierAlone(t *testing.T) {
	code, mods, err := parseCombo("super")
	if err != nil || code != input.ModifierUsage+3 || mods != input.ModLGUI {
		t.Fatalf("super: %#x %#x %v", code, mods, err)
	}
	if code, _, err := parseCombo("super+k"); err != nil || code != 0x0e {
		t.Fatalf("super+k: %#x %v", code, err)
	}
}
