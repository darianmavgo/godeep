package skia

import (
	"image/color"
	"testing"
)

// A see-through shape keeps its color, and what is under it shows through.
func TestSVGOpacity(t *testing.T) {
	for _, c := range []struct {
		shapes string
		want   color.NRGBA
	}{
		{`<rect width="10" height="10" fill="#f00" opacity="0.4"/>`, color.NRGBA{255, 0, 0, 102}},
		{`<circle cx="5" cy="5" r="5" fill="#f00" fill-opacity="0.4"/>`, color.NRGBA{255, 0, 0, 102}},
		{`<rect width="10" height="10" fill="#00f"/><rect width="10" height="10" fill="#f00" opacity="0.4"/>`, color.NRGBA{102, 0, 153, 255}},
	} {
		s, err := NewSVG([]byte(`<svg viewBox="0 0 10 10">`+c.shapes+`</svg>`), color.NRGBA{A: 255}, 20, 20)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.NRGBAAt(10, 10); got != c.want {
			t.Errorf("%s: %v, want %v", c.shapes, got, c.want)
		}
	}
}
