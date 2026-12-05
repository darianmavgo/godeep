package wm

import (
	"image"
	"math"
	"testing"
)

func rectsOf(t *testing.T, lay TileLayout, n int) []image.Rectangle {
	t.Helper()
	out := make([]image.Rectangle, n)
	for i := 0; i < n; i++ {
		r, ok := lay.Rects[i]
		if !ok {
			t.Fatalf("missing leaf %d in %v", i, lay.Rects)
		}
		out[i] = r
	}
	return out
}

func TestDwindleOne(t *testing.T) {
	area := image.Rect(0, 0, 200, 100)
	lay := LayoutDwindle(area, 8, &DNode{Leaf: 0})
	if got := rectsOf(t, lay, 1); got[0] != area {
		t.Fatalf("%v", got[0])
	}
	if len(lay.Gaps) != 0 {
		t.Fatalf("gaps %v", lay.Gaps)
	}
}

func TestDwindleTwoAndRatio(t *testing.T) {
	area := image.Rect(0, 0, 200, 100)
	root := &DNode{Leaf: -1, Ratio: 0.5, A: &DNode{Leaf: 0}, B: &DNode{Leaf: 1}}
	lay := LayoutDwindle(area, 0, root)
	got := rectsOf(t, lay, 2)
	if got[0] != image.Rect(0, 0, 100, 100) || got[1] != image.Rect(100, 0, 200, 100) {
		t.Fatalf("half %v", got)
	}
	root.Ratio = 0.25
	lay = LayoutDwindle(area, 0, root)
	got = rectsOf(t, lay, 2)
	if got[0] != image.Rect(0, 0, 50, 100) || got[1] != image.Rect(50, 0, 200, 100) {
		t.Fatalf("ratio %v", got)
	}
	lay = LayoutDwindle(area, 10, &DNode{Leaf: -1, Ratio: 0.5, A: &DNode{Leaf: 0}, B: &DNode{Leaf: 1}})
	got = rectsOf(t, lay, 2)
	if got[0] != image.Rect(0, 0, 95, 100) || got[1] != image.Rect(105, 0, 200, 100) {
		t.Fatalf("gap %v", got)
	}
	if len(lay.Gaps) != 1 || lay.Gaps[0].Band != image.Rect(95, 0, 105, 100) {
		t.Fatalf("band %v", lay.Gaps)
	}
}

func TestDwindleThreeAndFour(t *testing.T) {
	area := image.Rect(0, 0, 200, 100)
	root := &DNode{Leaf: -1, Ratio: 0.5,
		A: &DNode{Leaf: 0},
		B: &DNode{Leaf: -1, TopBottom: true, Ratio: 0.5,
			A: &DNode{Leaf: 1},
			B: &DNode{Leaf: 2},
		},
	}
	got := rectsOf(t, LayoutDwindle(area, 0, root), 3)
	want := []image.Rectangle{
		image.Rect(0, 0, 100, 100),
		image.Rect(100, 0, 200, 50),
		image.Rect(100, 50, 200, 100),
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("leaf %d %v, want %v", i, got[i], want[i])
		}
	}
	root.B.B = &DNode{Leaf: -1, Ratio: 0.5, A: &DNode{Leaf: 2}, B: &DNode{Leaf: 3}}
	got = rectsOf(t, LayoutDwindle(area, 0, root), 4)
	if got[2] != image.Rect(100, 50, 150, 100) || got[3] != image.Rect(150, 50, 200, 100) {
		t.Fatalf("four %v %v", got[2], got[3])
	}
}

func TestDwindleRemoveMiddle(t *testing.T) {
	area := image.Rect(0, 0, 200, 100)
	root := &DNode{Leaf: -1, Ratio: 0.5,
		A: &DNode{Leaf: 0},
		B: &DNode{Leaf: -1, TopBottom: true, Ratio: 0.6,
			A: &DNode{Leaf: 1},
			B: &DNode{Leaf: 2},
		},
	}
	root = detachLeaf(root, 1)
	// Leaf ids stay 0 and 2. The promoted sibling keeps the root's ratio.
	lay := LayoutDwindle(area, 0, root)
	if lay.Rects[0] != image.Rect(0, 0, 100, 100) || lay.Rects[2] != image.Rect(100, 0, 200, 100) {
		t.Fatalf("%v", lay.Rects)
	}
	if _, ok := lay.Rects[1]; ok {
		t.Fatal("removed leaf still placed")
	}
	plain := LayoutDwindle(area, 0, &DNode{Leaf: -1, Ratio: 0.5, A: &DNode{Leaf: 0}, B: &DNode{Leaf: 2}})
	if plain.Rects[0] != lay.Rects[0] || plain.Rects[2] != lay.Rects[2] {
		t.Fatalf("promoted %v, plain %v", lay.Rects, plain.Rects)
	}
}

func TestGapDragRatio(t *testing.T) {
	span := image.Rect(0, 0, 200, 100)
	if r := ratioAlong(span, false, image.Pt(0, 40)); r != 0.2 {
		t.Fatalf("clamp low %v", r)
	}
	if r := ratioAlong(span, false, image.Pt(200, 40)); r != 0.8 {
		t.Fatalf("clamp high %v", r)
	}
	if r := ratioAlong(span, true, image.Pt(10, 50)); math.Abs(r-0.5) > 0.001 {
		t.Fatalf("vertical %v", r)
	}
	r := gapDragRatio(span, false, []gapPointer{
		{At: image.Pt(100, 50), Down: true},
		{At: image.Pt(150, 40)},
		{At: image.Pt(150, 40), Release: true},
		{At: image.Pt(10, 40)},
	})
	if math.Abs(r-0.75) > 0.001 {
		t.Fatalf("drag %v", r)
	}
}
