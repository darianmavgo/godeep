package sh

import (
	"image"

	"testing"
)

func TestScaleFor(t *testing.T) {
	for _, c := range []struct {
		w, want int
	}{{1024, 1}, {1600, 1}, {1728, 1}, {2284, 2}, {3024, 2}, {3456, 2}, {5120, 3}} {
		if got := scaleFor(image.Pt(c.w, 1000)); got != c.want {
			t.Errorf("scaleFor(%d) = %d, want %d", c.w, got, c.want)
		}
	}
}
