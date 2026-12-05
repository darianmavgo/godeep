package wm

import (
	"image"
	"testing"
)

func TestRoundSpan(t *testing.T) {
	f := image.Rect(0, 0, 100, 100)
	x0, x1 := roundSpan(f, 0, 0)
	if x0 != 0 || x1 != 100 {
		t.Fatalf("square %d %d", x0, x1)
	}
	x0, x1 = roundSpan(f, 10, 50)
	if x0 != 0 || x1 != 100 {
		t.Fatalf("middle %d %d", x0, x1)
	}
	x0, x1 = roundSpan(f, 10, 0)
	if x0 <= 0 || x1 >= 100 || x1 != 100-x0 {
		t.Fatalf("top row %d %d, want a symmetric inset", x0, x1)
	}
	// The corner pixel is outside; a pixel on the top edge's middle is inside.
	if 0 >= x0 {
		t.Fatal("corner pixel included")
	}
	if 50 < x0 || 50 >= x1 {
		t.Fatal("top middle excluded")
	}
}
