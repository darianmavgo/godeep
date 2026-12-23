package skia

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

// The marks are where Chromium's are: a line of 28 pixels has seven dots of
// two pixels, two apart.
func TestDashes(t *testing.T) {
	for _, c := range []struct {
		style string
		thick float64
		long  float64
		want  string
	}{
		{"dotted", 1.6, 28, "##..##..##..##..##..##..##.."},
		{"dotted", 1, 9, "#.#.#.#.#"},
		{"dashed", 1, 13, "###..###..###"},
	} {
		img := image.NewNRGBA(image.Rect(0, 0, int(c.long), 4))
		DrawLine(img, 0, c.long, 1, c.thick, c.style, color.NRGBA{A: 255})
		var got strings.Builder
		for x := range int(c.long) {
			if img.NRGBAAt(x, 1).A > 128 {
				got.WriteByte('#')
			} else {
				got.WriteByte('.')
			}
		}
		if got.String() != c.want {
			t.Errorf("%s of %v: %s, want %s", c.style, c.thick, got.String(), c.want)
		}
	}
}
