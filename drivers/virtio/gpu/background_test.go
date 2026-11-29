package gpu

import (
	"context"
	"image/color"
	"testing"
	"time"

	kgpu "godeep/kernel/gpu"
)

// The background (the console's mirror) shows whenever no other surface
// does: at once on an idle display, again when the desktop's surface goes.
func TestBackground(t *testing.T) {
	d, h, ctx := setup(t)
	var _ kgpu.Backgrounder = d
	green, red := color.RGBA{0, 0xff, 0, 0xff}, color.RGBA{0xff, 0, 0, 0xff}
	bctx, bgGone := context.WithCancel(ctx)
	bg, err := d.NewSurface(bctx, 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	kgpu.Fill(bg, bg.Bounds(), green)
	if err := d.ShowBackground(ctx, bg); err != nil {
		t.Fatal(err)
	}
	if got := h.at(5, 5); got != green {
		t.Fatalf("idle display: %v, want the background", got)
	}

	// A program's surface takes the screen; the background's presents
	// don't show.
	sctx, release := context.WithCancel(ctx)
	s, err := d.NewSurface(sctx, 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	kgpu.Fill(s, s.Bounds(), red)
	if err := d.Show(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := bg.Present(ctx, bg.Bounds()); err != nil {
		t.Fatal(err)
	}
	if got := h.at(5, 5); got != red {
		t.Fatalf("shown surface: %v", got)
	}

	// It quits: the background is back.
	release()
	waitPixel(t, h, green, "after the program's surface went")

	// Show(nil) also falls back to it.
	s2, err := d.NewSurface(ctx, 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	kgpu.Fill(s2, s2.Bounds(), red)
	if err := d.Show(ctx, s2); err != nil {
		t.Fatal(err)
	}
	if err := d.Show(ctx, nil); err != nil {
		t.Fatal(err)
	}
	waitPixel(t, h, green, "after Show(nil)")

	// The background itself goes: the screen blanks.
	bgGone()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.mu.Lock()
		shown := h.scanout
		h.mu.Unlock()
		if shown == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background released: still showing resource %d", shown)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitPixel(t *testing.T, h *host, want color.RGBA, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.mu.Lock()
		shown := h.scanout
		h.mu.Unlock()
		if shown != 0 && h.at(5, 5) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: scanout %d", what, shown)
		}
		time.Sleep(time.Millisecond)
	}
}
