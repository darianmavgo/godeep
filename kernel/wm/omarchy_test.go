package wm

import (
	"context"
	"testing"
)

func startOmarchy(t *testing.T) (*Manager, *fakeDisplay, context.Context) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d := &fakeDisplay{}
	th, err := Omarchy(1)
	if err != nil {
		t.Fatal(err)
	}
	m := NewWith(d, Options{Theme: th})
	done := make(chan error)
	go func() { done <- m.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "bar drawn", func() bool {
		return d.at(2, 2) == th.BarBG
	})
	return m, d, ctx
}

func TestOmarchyWorkspacesAndTiling(t *testing.T) {
	m, _, ctx := startOmarchy(t)

	if ws := m.Workspace(ctx); ws != 1 {
		t.Fatalf("initial workspace = %d, want 1", ws)
	}

	a, err := m.NewWindow(ctx, "term1", 200, 150)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.NewWindow(ctx, "term2", 200, 150)
	if err != nil {
		t.Fatal(err)
	}

	// Focus starts on b (right side), FocusDir left should move to a.
	if got := m.Focused(ctx); got != b {
		t.Fatalf("focused = %v, want b", got)
	}
	if err := m.FocusDir(ctx, -1, 0); err != nil {
		t.Fatal(err)
	}
	if got := m.Focused(ctx); got != a {
		t.Fatalf("after FocusDir left, focused = %v, want a", got)
	}

	// SwapDir right swaps a and b in the tiling layout.
	if err := m.SwapDir(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}

	// Toggle split, gaps, ratio, floating, sticky, fullscreen, overlay.
	if err := m.ToggleSplit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.AdjustSplit(ctx, 0.1); err != nil {
		t.Fatal(err)
	}
	if err := m.ToggleGaps(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.ToggleFloating(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := m.ToggleSticky(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := m.ToggleFullscreen(ctx, b, 1); err != nil {
		t.Fatal(err)
	}
	if err := m.ToggleFullscreen(ctx, b, 1); err != nil {
		t.Fatal(err)
	}

	// Switch to workspace 2: sticky window a stays visible, b is on ws 1.
	if err := m.SwitchWorkspace(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if ws := m.Workspace(ctx); ws != 2 {
		t.Fatalf("workspace = %d, want 2", ws)
	}
	if got := m.Focused(ctx); got != a {
		t.Fatalf("sticky window a should be focused on ws 2, got %v", got)
	}

	// Move b to workspace 3 and follow.
	if err := m.MoveToWorkspace(ctx, b, 3, true); err != nil {
		t.Fatal(err)
	}
	if ws := m.Workspace(ctx); ws != 3 {
		t.Fatalf("workspace = %d, want 3", ws)
	}
	if got := m.Focused(ctx); got != b {
		t.Fatalf("b should be focused on ws 3, got %v", got)
	}

	// Overlay (Super+K / Super+Space).
	if m.HasOverlay(ctx) {
		t.Fatal("overlay should not be active initially")
	}
	if err := m.SetOverlay(ctx, "Test", []string{"line 1", "line 2"}); err != nil {
		t.Fatal(err)
	}
	if !m.HasOverlay(ctx) {
		t.Fatal("overlay should be active")
	}
	if err := m.ClearOverlay(ctx); err != nil {
		t.Fatal(err)
	}
	if m.HasOverlay(ctx) {
		t.Fatal("overlay should be cleared")
	}
}
