package dcp

import (
	"image/color"
	"testing"
)

func TestEncodePixel(t *testing.T) {
	v, err := encodePixel("x2r10g10b10", color.RGBA{0xff, 0, 0x80, 0xff})
	if err != nil || v != 0x3ff<<20|0x202 {
		t.Fatalf("%#x %v", v, err)
	}
	if v, _ := encodePixel("x8r8g8b8", color.RGBA{1, 2, 3, 0xff}); v != 0xff010203 {
		t.Fatalf("%#x", v)
	}
	if _, err := encodePixel("r5g6b5", color.RGBA{}); err == nil {
		t.Fatal("accepted an unknown format")
	}
}

func TestParseNotch(t *testing.T) {
	for _, ok := range []string{"", "bar", "off", "ruler", "ff8800", "#00ff00"} {
		if _, err := parseNotch(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"red", "fff", "#12345g"} {
		if _, err := parseNotch(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	f, _ := parseNotch("ff8800")
	if c := f(0, 0, 10, 10); c != (color.RGBA{0xff, 0x88, 0, 0xff}) {
		t.Fatal(c)
	}
	// The ruler: every 128-pixel band its own colour, white ticks.
	if c := ruler(16, 0, 3456, 74); c != (color.RGBA{255, 255, 255, 255}) {
		t.Fatal("no tick at x=16, top")
	}
	seen := map[color.RGBA]bool{}
	for b := range 27 {
		seen[ruler(b*128+5, 60, 3456, 74)] = true
	}
	if len(seen) != 27 {
		t.Fatalf("%d distinct band colours, want 27", len(seen))
	}
}
