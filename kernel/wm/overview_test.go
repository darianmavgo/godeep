package wm

import (
	"image"
	"slices"
	"testing"
)

func TestOverviewStripWorkspaces(t *testing.T) {
	shown, add := overviewStripWorkspaces(1, 0, []int{1, 3, 5})
	if !slices.Equal(shown, []int{1, 3, 5}) || add != 2 {
		t.Fatalf("got shown=%v add=%d, want [1 3 5], 2", shown, add)
	}
	shown, add = overviewStripWorkspaces(2, 4, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	if len(shown) != 10 || add != 0 {
		t.Fatalf("full: got len=%d add=%d, want 10, 0", len(shown), add)
	}
}

func TestGridLayoutNonOverlapping(t *testing.T) {
	area := image.Rect(20, 120, 1000, 700)
	for _, n := range []int{1, 4, 9} {
		sizes := make([]image.Point, n)
		for i := range n {
			sizes[i] = image.Pt(640, 480)
		}
		rects := gridLayout(sizes, area, 24)
		if len(rects) != n {
			t.Fatalf("n=%d: got %d rects", n, len(rects))
		}
		for i, r := range rects {
			if !r.In(area) {
				t.Fatalf("n=%d: rect %d %v outside area %v", n, i, r, area)
			}
			for j := i + 1; j < len(rects); j++ {
				if r.Overlaps(rects[j]) {
					t.Fatalf("n=%d: rect %d overlaps %d", n, i, j)
				}
			}
		}
	}
}
