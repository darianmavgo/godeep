package content

import (
	"math"
	"testing"
)

func TestViewportMeta(t *testing.T) {
	for _, a := range []struct {
		content    string
		w, h, zoom float64
	}{
		{"width=device-width, initial-scale=1", 390, 844, 1},
		{"width=device-width", 390, 844, viewAuto},
		{"initial-scale=1", 390, 844, 1},
		{"initial-scale=2", 195, 422, 2},
		{"", 980, 2120, viewAuto},
		{"width=500", 500, 1082, viewAuto},
		{"width=200;initial-scale=1", 200, 432, viewAuto},
		{"WIDTH = Device-Width , maximum-scale=1 minimum-scale=1", 390, 844, viewAuto},
		{"height=device-height", 980, 844, viewAuto},
		{"width=-5", 980, 2120, viewAuto},
		{"width=99999999999999999999", 10000, 21641, viewAuto},
		{"=====,,,,\x00width", 980, 2120, viewAuto},
		{"initial-scale=0", 1560, 3376, 0.25},
	} {
		w, h, zoom, low, high := parseViewportMeta(a.content).resolve(390, 844)
		if w != a.w || h != a.h || zoom != a.zoom || low > high || math.IsNaN(low+high) {
			t.Errorf("%q: %v by %v at %v (%v to %v), not %v by %v at %v", a.content, w, h, zoom, low, high, a.w, a.h, a.zoom)
		}
	}
	if w, h, _, _, _ := (viewportMeta{}).resolve(390, 844); w != 980 || h != 2120 {
		t.Errorf("without one: %v by %v", w, h)
	}
}

func FuzzViewportMeta(f *testing.F) {
	f.Add("width=device-width, initial-scale=1, user-scalable=no")
	f.Fuzz(func(t *testing.T, s string) {
		w, h, zoom, low, high := parseViewportMeta(s).resolve(390, 844)
		if !(w >= 0 && h >= 0 && w < 1e7 && h < 1e8) || math.IsNaN(zoom+low+high) {
			t.Errorf("%q: %v by %v at %v (%v to %v)", s, w, h, zoom, low, high)
		}
	})
}
