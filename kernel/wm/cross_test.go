package wm

import (
	"image"
	"testing"
)

func TestCross(t *testing.T) {
	panel, mon := image.Rect(0, 0, 100, 60), image.Rect(100, 0, 300, 110)
	for _, c := range []struct {
		side Side
		p, d image.Point
		want image.Point
	}{
		{"", image.Pt(95, 10), image.Pt(10, 0), image.Pt(105, 10)},
		{Right, image.Pt(95, 10), image.Pt(10, 0), image.Pt(105, 10)},
		{Right, image.Pt(105, 100), image.Pt(-10, 0), image.Pt(95, 59)},
		{Right, image.Pt(2, 10), image.Pt(-10, 0), image.Pt(0, 10)},
		{Right, image.Pt(295, 10), image.Pt(10, 0), image.Pt(299, 10)},
		{Left, image.Pt(2, 10), image.Pt(-10, 0), image.Pt(292, 10)},
		{Left, image.Pt(95, 10), image.Pt(10, 0), image.Pt(99, 10)},
		{Left, image.Pt(295, 10), image.Pt(10, 0), image.Pt(5, 10)},
		{Left, image.Pt(105, 10), image.Pt(-10, 0), image.Pt(100, 10)},
		{Above, image.Pt(50, 3), image.Pt(0, -10), image.Pt(150, 103)},
		{Above, image.Pt(150, 105), image.Pt(0, 10), image.Pt(50, 5)},
		{Above, image.Pt(50, 55), image.Pt(0, 10), image.Pt(50, 59)},
		{Above, image.Pt(280, 105), image.Pt(0, 10), image.Pt(99, 5)},
		{Below, image.Pt(50, 55), image.Pt(0, 10), image.Pt(150, 5)},
		{Below, image.Pt(150, 5), image.Pt(0, -10), image.Pt(50, 55)},
		{Below, image.Pt(150, 105), image.Pt(0, 10), image.Pt(150, 109)},
	} {
		if got := cross(c.p, c.d, panel, mon, c.side); got != c.want {
			t.Errorf("%s: %v by %v goes to %v, want %v", c.side, c.p, c.d, got, c.want)
		}
	}
	if got := cross(image.Pt(95, 10), image.Pt(10, 0), panel, image.Rectangle{}, Right); got != image.Pt(99, 10) {
		t.Errorf("without a monitor: %v", got)
	}
}
