package app

import (
	"image"
	"testing"
)

func TestKeepShape(t *testing.T) {
	r, frame, least, size := image.Rect(100, 100, 508, 400), image.Pt(8, 4), image.Pt(284, 160), image.Pt(1600, 900)
	for _, c := range []struct {
		edge uintptr
		want image.Rectangle
	}{
		{1, image.Rect(100, 100, 508, 329)}, // left
		{2, image.Rect(100, 100, 508, 329)}, // right
		{3, image.Rect(100, 100, 634, 400)}, // top
		{4, image.Rect(100, 171, 508, 400)}, // top left
		{5, image.Rect(100, 171, 508, 400)}, // top right
		{6, image.Rect(100, 100, 634, 400)}, // bottom
		{7, image.Rect(100, 100, 508, 329)}, // bottom left
		{8, image.Rect(100, 100, 508, 329)}, // bottom right
	} {
		if got := keepShape(c.edge, r, frame, least, size); got != c.want {
			t.Errorf("edge %d: %v, want %v", c.edge, got, c.want)
		}
	}
	if got := keepShape(8, image.Rect(0, 0, 50, 50), frame, least, size); got.Size().Sub(frame) != image.Pt(284, 160) {
		t.Errorf("too small: %v", got)
	}
}
