package sh

import (
	"image"
	"testing"
)

func TestDragged(t *testing.T) {
	for _, c := range []struct {
		to    image.Point
		scale int
		want  bool
	}{{image.Pt(0, 0), 1, false}, {image.Pt(3, -4), 1, false}, {image.Pt(-6, 0), 1, true}, {image.Pt(6, 6), 2, false}, {image.Pt(0, 12), 2, true}} {
		if got := dragged(image.Pt(50, 50), image.Pt(50, 50).Add(c.to), c.scale); got != c.want {
			t.Errorf("%v at %d: %v", c.to, c.scale, got)
		}
	}
}
