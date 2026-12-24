package gpu

import (
	"image"
	"math/rand/v2"
	"testing"
)

func TestAreas(t *testing.T) {
	for range 20000 {
		var a Areas
		var in []image.Rectangle
		for range 1 + rand.IntN(9) {
			at := image.Pt(rand.IntN(3000), rand.IntN(2000))
			r := image.Rectangle{Min: at, Max: at.Add(image.Pt(rand.IntN(500), rand.IntN(500)))}
			in = append(in, r)
			a.Add(r)
		}
		all := a.All()
		for i, r := range all {
			for _, o := range all[:i] {
				if r.Overlaps(o) {
					t.Fatalf("%v overlap, of %v", all, in)
				}
			}
		}
		var box image.Rectangle
		for _, r := range in {
			if r.Empty() {
				continue
			}
			box = box.Union(r)
			found := false
			for _, o := range all {
				found = found || r.In(o)
			}
			if !found {
				t.Fatalf("%v isn't in %v", r, all)
			}
		}
		if a.Box() != box {
			t.Fatalf("the box is %v, want %v", a.Box(), box)
		}
	}
	far := AreasOf(image.Rect(0, 0, 2, 40), image.Rect(3000, 2000, 3100, 2100))
	if len(far.All()) != 2 {
		t.Errorf("a caret and a spinner far from it are %v", far.All())
	}
	if near := AreasOf(image.Rect(0, 0, 2, 40), image.Rect(20, 0, 60, 40)); len(near.All()) != 1 {
		t.Errorf("a caret and a spinner beside it are %v", near.All())
	}
}
