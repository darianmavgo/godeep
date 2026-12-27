package wm

import (
	"image"
	"testing"
)

func TestLayoutSwitcherBox(t *testing.T) {
	screen := image.Rect(0, 0, 1280, 720)

	// Empty returns empty rect and nil tiles.
	box, tiles := layoutSwitcherBox(screen, 0, 1)
	if !box.Empty() || len(tiles) != 0 {
		t.Fatalf("n=0: box=%v tiles=%v", box, tiles)
	}

	// 1 and 5 items: centered, inside screen, non-overlapping tiles.
	for _, n := range []int{1, 5} {
		box, tiles := layoutSwitcherBox(screen, n, 1)
		if len(tiles) != n {
			t.Fatalf("n=%d: got %d tiles", n, len(tiles))
		}
		if !box.In(screen) {
			t.Fatalf("n=%d: box %v outside screen %v", n, box, screen)
		}
		cxBox := (box.Min.X + box.Max.X) / 2
		cxScr := (screen.Min.X + screen.Max.X) / 2
		if d := cxBox - cxScr; d < -1 || d > 1 {
			t.Fatalf("n=%d: not horizontally centered: box cx=%d screen cx=%d", n, cxBox, cxScr)
		}
		for i, ti := range tiles {
			if !ti.In(box) {
				t.Fatalf("n=%d: tile %d (%v) outside box %v", n, i, ti, box)
			}
			for j := i + 1; j < len(tiles); j++ {
				if ti.Overlaps(tiles[j]) {
					t.Fatalf("n=%d: tile %d overlaps %d", n, i, j)
				}
			}
		}
	}

	// 20 items on a narrow screen clamp cleanly inside the screen.
	narrow := image.Rect(0, 0, 800, 600)
	box, tiles = layoutSwitcherBox(narrow, 20, 1)
	if len(tiles) != 20 {
		t.Fatalf("n=20: got %d tiles", len(tiles))
	}
	if box.Min.X < narrow.Min.X || box.Max.X > narrow.Max.X {
		t.Fatalf("n=20: box %v overflows narrow screen %v", box, narrow)
	}
	for i := 0; i < len(tiles)-1; i++ {
		if tiles[i].Max.X > tiles[i+1].Min.X {
			t.Fatalf("n=20: tile %d (%v) overlaps %d (%v)", i, tiles[i], i+1, tiles[i+1])
		}
	}
}

func TestAppMonogram(t *testing.T) {
	cases := map[string]string{
		"":              "?",
		"Terminal":      "Te",
		"Files":         "Fi",
		"Force Quit":    "FQ",
		"Apple Neural":  "AN",
		"x":             "X",
	}
	for in, want := range cases {
		if got := appMonogram(in); got != want {
			t.Errorf("appMonogram(%q) = %q, want %q", in, got, want)
		}
	}
}
