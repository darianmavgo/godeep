package sh

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/kernel/gpu"
	"godeep/kernel/input"
)

// memDisplay is a gpu.Display in memory.
type memDisplay struct{ w, h int }

type memSurface struct {
	mu   sync.Mutex
	w, h int
	pix  []byte
}

func (d memDisplay) Size() image.Point { return image.Pt(d.w, d.h) }
func (d memDisplay) NewSurface(_ context.Context, w, h int) (gpu.Surface, error) {
	return &memSurface{w: w, h: h, pix: make([]byte, 4*w*h)}, nil
}
func (memDisplay) Show(context.Context, gpu.Surface) error { return nil }

func (s *memSurface) Bounds() image.Rectangle                        { return image.Rect(0, 0, s.w, s.h) }
func (s *memSurface) Pix() []byte                                    { return s.pix }
func (s *memSurface) Stride() int                                    { return 4 * s.w }
func (s *memSurface) Present(context.Context, image.Rectangle) error { return nil }

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDesktop(t *testing.T) {
	s := newShell(t)
	keys := make(chan byte, 64)
	got := make(chan *desktop, 1)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	go func() {
		done <- runDesktop(ctx, s.env, s.sh, memDisplay{1280, 800}, keys, 2, func(dk *desktop) { got <- dk })
	}()
	dk := <-got
	waitUntil(t, "two terminals with prompts", func() bool {
		l := dk.list()
		if len(l) != 2 {
			return false
		}
		for _, tm := range l {
			if !strings.Contains(tm.screen.Text(), "godeep$") {
				return false
			}
		}
		return true
	})

	// typed bytes go to the focused terminal (the last opened)
	focused := dk.focused(ctx)
	for _, b := range []byte("echo hello from the desktop\r") {
		keys <- b
	}
	waitUntil(t, "echo output", func() bool {
		return strings.Contains(focused.screen.Text(), "\nhello from the desktop")
	})
	for _, tm := range dk.list() {
		if tm != focused && strings.Contains(tm.screen.Text(), "hello") {
			t.Fatal("the unfocused terminal got the keys")
		}
	}

	// Closing the focused window ([x] when present, else Super+W) kills its shell.
	click := func(p image.Point) {
		dk.m.Input(input.Event{Kind: input.Absolute, X: int32(p.X * input.AbsMax / 1279), Y: int32(p.Y * input.AbsMax / 799)})
		dk.m.Input(input.Event{Kind: input.Button, Code: 0, Down: true})
		dk.m.Input(input.Event{Kind: input.Button, Code: 0, Down: false})
	}
	if dk.style.Load().theme.CloseButton {
		cb, err := focused.win.CloseButton(ctx)
		if err != nil || cb.Empty() {
			t.Fatalf("close button %v %v", cb, err)
		}
		click(cb.Min.Add(cb.Size().Div(2)))
	} else {
		dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x1a, Mods: input.ModLGUI})
	}
	waitUntil(t, "closed terminal gone", func() bool { return len(dk.list()) == 1 })
	select {
	case <-focused.p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("terminal process still running")
	}
	select {
	case <-focused.sh.Done():
	default:
		t.Fatal("its shell still running")
	}

	// Super+Return opens a new terminal; Super+W closes the focused one.
	if dk.style.Load().theme.Tiling {
		dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x28, Mods: input.ModLGUI})
	} else {
		click(image.Pt(1270, 790))
	}
	waitUntil(t, "a new terminal", func() bool { return len(dk.list()) == 2 })
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x1a, Mods: input.ModLGUI})
	waitUntil(t, "Super+W closed one", func() bool { return len(dk.list()) == 1 })

	// typing exit in a terminal closes it too
	// (a closed terminal leaves dk.terms before the compositor drops its
	// window and moves the focus)
	var last *terminal
	waitUntil(t, "a focused terminal", func() bool { last = dk.focused(ctx); return last != nil })
	for _, b := range []byte("exit\r") {
		keys <- b
	}
	waitUntil(t, "exit closed it", func() bool { return len(dk.list()) == 0 })

	// Super+Q leaves
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x28, Mods: input.ModLGUI}) // one more, to be killed on the way out
	waitUntil(t, "Super+Return opened one", func() bool { return len(dk.list()) == 1 })
	survivor := dk.list()[0]
	// Super+Q asks first (the quit screen); Esc stays, C leaves.
	cmdQ := input.Event{Kind: input.KeyDown, Code: 0x14, Mods: input.ModLGUI}
	dk.m.Input(cmdQ)
	waitUntil(t, "the quit screen", func() bool { return dk.m.HasOverlay(ctx) })
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x29}) // Esc
	waitUntil(t, "Esc closed it", func() bool { return !dk.m.HasOverlay(ctx) })
	select {
	case err := <-done:
		t.Fatalf("the desktop left on Esc: %v", err)
	default:
	}
	dk.m.Input(cmdQ)
	waitUntil(t, "the quit screen again", func() bool { return dk.m.HasOverlay(ctx) })
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x06}) // C
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Super+Q didn't leave")
	}
	select {
	case <-survivor.p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a terminal outlived the desktop")
	}
}

// A tap of Command alone opens the menu; typing closes it. Command used in
// a shortcut (Super+Space) doesn't count as a tap.
func TestDesktopSuperTap(t *testing.T) {
	s := newShell(t)
	got := make(chan *desktop, 1)
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	go runDesktop(ctx, s.env, s.sh, memDisplay{1280, 800}, make(chan byte), 1, func(dk *desktop) { got <- dk })
	dk := <-got
	lcmd := uint16(input.ModifierUsage + 3)
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: lcmd, Mods: input.ModLGUI})
	dk.m.Input(input.Event{Kind: input.KeyUp, Code: lcmd})
	waitUntil(t, "the menu after a Command tap", func() bool { return dk.m.HasOverlay(ctx) })
	time.Sleep(50 * time.Millisecond)                        // the loop marks it as closable by typing
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x04}) // a
	waitUntil(t, "typing closed it", func() bool { return !dk.m.HasOverlay(ctx) })

	// Super+K, then Super released: the cheat sheet, not the menu on top.
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: lcmd, Mods: input.ModLGUI})
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x0e, Mods: input.ModLGUI})
	dk.m.Input(input.Event{Kind: input.KeyUp, Code: 0x0e, Mods: input.ModLGUI})
	dk.m.Input(input.Event{Kind: input.KeyUp, Code: lcmd})
	waitUntil(t, "the cheat sheet", func() bool { return dk.m.HasOverlay(ctx) })
	time.Sleep(100 * time.Millisecond)
	if !dk.m.HasOverlay(ctx) {
		t.Fatal("releasing Command after Super+K toggled the overlay")
	}
	dk.m.Input(input.Event{Kind: input.KeyDown, Code: 0x05}) // b
	waitUntil(t, "typing closed the cheat sheet", func() bool { return !dk.m.HasOverlay(ctx) })
}

// An app opened on another workspace runs its command there and leaves the
// current workspace's focus alone.
func TestDesktopApps(t *testing.T) {
	s := newShell(t)
	got := make(chan *desktop, 1)
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	go runDesktop(ctx, s.env, s.sh, memDisplay{1280, 800}, make(chan byte), 1, func(dk *desktop) {
		dk.openApp(ctx, 2, "echo preloaded-app")
		got <- dk
	})
	dk := <-got
	deadline := time.Now().Add(5 * time.Second)
	for ran := false; !ran; {
		for _, tm := range dk.list() {
			if strings.Contains(tm.screen.Text(), "\npreloaded-app") {
				ran = true
			}
		}
		if !ran && time.Now().After(deadline) {
			for _, tm := range dk.list() {
				t.Logf("screen: %q", tm.screen.Text())
			}
			t.Fatal("the app didn't run")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ws := dk.m.Workspace(ctx); ws != 1 {
		t.Fatalf("workspace %d, want 1", ws)
	}
	waitUntil(t, "focus on workspace 1's terminal", func() bool {
		f := dk.focused(ctx)
		return f != nil && !strings.Contains(f.screen.Text(), "preloaded-app")
	})
	_ = dk.m.SwitchWorkspace(ctx, 2)
	waitUntil(t, "the app focused on workspace 2", func() bool {
		f := dk.focused(ctx)
		return f != nil && strings.Contains(f.screen.Text(), "preloaded-app")
	})
}
