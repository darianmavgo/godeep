package wm

import (
	"image"
	"testing"
)

func TestHotCornerAt(t *testing.T) {
	scr := image.Rect(0, 0, 1280, 720)
	cases := []struct {
		p    image.Point
		want int
	}{
		{image.Pt(0, 0), 0},
		{image.Pt(4, 4), 0},
		{image.Pt(1279, 0), 1},
		{image.Pt(1275, 5), 1},
		{image.Pt(0, 719), 2},
		{image.Pt(5, 714), 2},
		{image.Pt(1279, 719), 3},
		{image.Pt(1274, 714), 3},
		{image.Pt(640, 0), -1},
		{image.Pt(0, 360), -1},
		{image.Pt(640, 360), -1},
	}
	for _, tc := range cases {
		if got := hotCornerAt(scr, tc.p, 1); got != tc.want {
			t.Errorf("hotCornerAt(%v) = %d, want %d", tc.p, got, tc.want)
		}
	}

	hc := HotCorners{TopLeft: "mission", TopRight: "control_center", BottomLeft: "show_desktop", BottomRight: "sleep"}
	if hc.Action(0) != "mission" || hc.Action(1) != "control_center" || hc.Action(2) != "show_desktop" || hc.Action(3) != "sleep" || hc.Action(4) != "" {
		t.Errorf("HotCorners.Action mismatch: %+v", hc)
	}
}
