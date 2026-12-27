package wm

import (
	"image"
	"testing"
)

func TestSnapModeFor(t *testing.T) {
	work := image.Rect(0, 28, 1000, 700)
	cases := []struct {
		name string
		p    image.Point
		want TileMode
		ok   bool
	}{
		{"left half", image.Pt(2, 350), TileLeft, true},
		{"right half", image.Pt(998, 350), TileRight, true},
		{"top fill", image.Pt(500, 30), TileTop, true},
		{"top left corner via left", image.Pt(2, 40), TileTopLeft, true},
		{"top left corner via top", image.Pt(20, 30), TileTopLeft, true},
		{"bottom left corner", image.Pt(2, 690), TileBottomLeft, true},
		{"top right corner via right", image.Pt(998, 40), TileTopRight, true},
		{"top right corner via top", image.Pt(980, 30), TileTopRight, true},
		{"bottom right corner", image.Pt(998, 690), TileBottomRight, true},
		{"center none", image.Pt(500, 350), 0, false},
		{"bottom none", image.Pt(500, 698), 0, false},
	}
	for _, tc := range cases {
		got, ok := snapModeFor(work, tc.p, 1)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%s (%v): got (%v, %v), want (%v, %v)", tc.name, tc.p, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSnapRectFor(t *testing.T) {
	work := image.Rect(0, 28, 1000, 628)
	gapsOut, gapsIn := 8, 4

	tl := snapRectFor(work, TileTopLeft, gapsOut, gapsIn)
	tr := snapRectFor(work, TileTopRight, gapsOut, gapsIn)
	bl := snapRectFor(work, TileBottomLeft, gapsOut, gapsIn)
	br := snapRectFor(work, TileBottomRight, gapsOut, gapsIn)

	all := []image.Rectangle{tl, tr, bl, br}
	for i, r := range all {
		if !r.In(work.Inset(gapsOut)) {
			t.Errorf("quarter %d %v outside inset work %v", i, r, work.Inset(gapsOut))
		}
		for j := i + 1; j < len(all); j++ {
			if r.Overlaps(all[j]) {
				t.Errorf("quarter %d %v overlaps %d %v", i, r, j, all[j])
			}
		}
	}

	left := snapRectFor(work, TileLeft, gapsOut, gapsIn)
	right := snapRectFor(work, TileRight, gapsOut, gapsIn)
	if left.Overlaps(right) {
		t.Errorf("left %v overlaps right %v", left, right)
	}
	topH := snapRectFor(work, TileTopHalf, gapsOut, gapsIn)
	botH := snapRectFor(work, TileBottomHalf, gapsOut, gapsIn)
	if topH.Overlaps(botH) {
		t.Errorf("topHalf %v overlaps bottomHalf %v", topH, botH)
	}
	fill := snapRectFor(work, TileTop, gapsOut, gapsIn)
	if fill != work.Inset(gapsOut) {
		t.Errorf("fill %v, want %v", fill, work.Inset(gapsOut))
	}
}
