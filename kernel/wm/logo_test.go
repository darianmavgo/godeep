package wm

import "testing"

func TestBarLogo(t *testing.T) {
	if logoSrc() == nil {
		t.Fatal("embedded logo.png doesn't decode")
	}
	var m Manager
	a := m.barLogo(44)
	if a == nil || a.Bounds().Dx() != 44 || a.Bounds().Dy() != 44 {
		t.Fatalf("barLogo(44) = %v", a)
	}
	if m.barLogo(44) != a {
		t.Error("same size not cached")
	}
	if b := m.barLogo(22); b == a || b.Bounds().Dx() != 22 {
		t.Error("new size not rescaled")
	}
	// Corners are transparent, the centre opaque.
	if c := a.NRGBAAt(0, 0); c.A > 40 {
		t.Errorf("corner alpha %d", c.A)
	}
	if c := a.NRGBAAt(22, 22); c.A != 255 {
		t.Errorf("centre alpha %d", c.A)
	}
}
