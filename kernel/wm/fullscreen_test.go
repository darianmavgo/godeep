package wm

import (
	"image"
	"testing"
)

// A window that asks for the whole screen gets it once, however often it asks,
// and then has its old frame again.
func TestSetFullscreen(t *testing.T) {
	m := macScene(t, 2)
	w := put(m, "Gomium", image.Rect(400, 400, 1400, 1100), true)
	was := w.frame()
	m.setFullscreen(w, false)
	if w.fullscreen != 0 || w.frame() != was {
		t.Fatalf("not asked for: mode %d at %v", w.fullscreen, w.frame())
	}
	for range 2 {
		m.setFullscreen(w, true)
		if c := w.content(); w.fullscreen != 2 || c.Dx() != m.size.X || c.Max.Y != m.size.Y {
			t.Fatalf("full: mode %d at %v of %v", w.fullscreen, c, m.size)
		}
	}
	for range 2 {
		m.setFullscreen(w, false)
		if w.fullscreen != 0 || w.frame() != was {
			t.Fatalf("back: mode %d at %v, want %v", w.fullscreen, w.frame(), was)
		}
	}
}
