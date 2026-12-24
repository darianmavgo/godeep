package skia

import (
	"image"
	"testing"
)

// Which pixels lines cover, as Chrome draws them.
func TestSVGLines(t *testing.T) {
	svg := func(in string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40" fill="none" stroke="#000" stroke-width="4">` + in + `</svg>`
	}
	for _, c := range []struct {
		name, src string
		on, off   []image.Point
	}{
		{"two points", svg(`<path d="M10 20h20"/>`), []image.Point{{11, 20}, {28, 20}}, []image.Point{{8, 20}, {31, 20}}},
		{"round ends", svg(`<path d="M10 20h20" stroke-linecap="round"/>`), []image.Point{{9, 20}, {30, 20}}, []image.Point{{6, 20}}},
		{"square ends", svg(`<path d="M10 20h20" stroke-linecap="square"/>`), []image.Point{{8, 18}, {31, 21}}, []image.Point{{6, 20}}},
		{"closed", svg(`<path d="M10 10h20v20z"/>`), []image.Point{{20, 20}}, []image.Point{{15, 25}}},
		{"dashes", svg(`<path d="M0 20h40" stroke-dasharray="10 5"/>`), []image.Point{{5, 20}, {16, 20}}, []image.Point{{12, 20}, {27, 20}}},
		{"dashes set back", svg(`<path d="M0 20h40" stroke-dasharray="10 5" stroke-dashoffset="10"/>`), []image.Point{{6, 20}}, []image.Point{{2, 20}, {17, 20}}},
		{"nonzero", svg(`<path fill="red" stroke="none" d="M0 0h40v40H0zM10 10h20v20H10z"/>`), []image.Point{{20, 20}}, nil},
		{"evenodd", svg(`<path fill="red" fill-rule="evenodd" stroke="none" d="M0 0h40v40H0zM10 10h20v20H10z"/>`), []image.Point{{5, 5}}, []image.Point{{20, 20}}},
		{"rules", svg(`<style>.a{stroke:none;fill:#000}g .b{display:none}</style><path class="a" d="M10 10h20v20z"/><g><path class="b" d="M0 35h40"/></g>`), []image.Point{{25, 15}}, []image.Point{{20, 35}}},
	} {
		s, _, err := DecodeSVG([]byte(c.src))
		if err != nil {
			t.Fatal(c.name, err)
		}
		for i, pts := range [][]image.Point{c.on, c.off} {
			for _, p := range pts {
				if _, _, _, a := s.At(p.X, p.Y).RGBA(); (a > 0x8000) != (i == 0) {
					t.Errorf("%s: at %v alpha is %x", c.name, p, a)
				}
			}
		}
	}
}

func TestSVGGradient(t *testing.T) {
	s, _, err := DecodeSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="20"><defs><linearGradient id="a"><stop stop-color="#f00"/><stop offset="1" stop-color="#00f"/></linearGradient></defs><rect width="100" height="20" fill="url(#a)"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	for x, want := range map[int][3]uint32{0: {254, 0, 1}, 50: {127, 0, 128}, 99: {1, 0, 254}} {
		r, g, b, _ := s.At(x, 10).RGBA()
		for i, v := range []uint32{r >> 8, g >> 8, b >> 8} {
			if d := int(v) - int(want[i]); d < -2 || d > 2 {
				t.Errorf("at %d: %d %d %d, want %v", x, r>>8, g>>8, b>>8, want)
				break
			}
		}
	}
}
