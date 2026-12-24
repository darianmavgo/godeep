package wm

import (
	"image"
	"testing"
)

// The pointer has the shape of the window whose content it is over, and is the
// arrow everywhere else and while something is moved.
func TestPointerShape(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Point{})
	m.th.TitleH, m.th.Scale = 20, 2
	rec := &recSurface{sceneSurface: newSceneSurface(m.size)}
	m.screen, m.ptrOn = rec, true
	a := m.add("a", 1, 200, 200, true)
	a.at = image.Pt(100, 100)
	a.pointer = PointerHand
	b := m.add("b", 1, 100, 100, true)
	b.at = image.Pt(150, 150)
	b.pointer = PointerText

	over := func(what string, p image.Point, want Pointer) {
		t.Helper()
		m.ptr, m.ptrDirty = p, true
		m.flush()
		if m.shape != want {
			t.Errorf("%s: shape %d, want %d", what, m.shape, want)
		}
	}
	inA := a.content().Min.Add(image.Pt(20, 20))
	over("a", inA, PointerHand)
	over("b, which is over a", b.content().Min.Add(image.Pt(50, 50)), PointerText)
	over("a's title", a.titleBar().Min.Add(image.Pt(5, 2)), PointerArrow)
	over("the desktop", image.Pt(700, 500), PointerArrow)
	m.drag = a
	over("a being moved", inA, PointerArrow)
	m.drag, m.dnd.on = nil, true
	over("something being dragged", inA, PointerArrow)
	m.dnd.on = false
	over("a again", inA, PointerHand)
	a.hidden = true
	over("a hidden", inA, PointerArrow)
	a.hidden = false
	over("a shown", inA, PointerHand)

	// Another shape is only drawn where the pointer is.
	rec.rects = nil
	before := m.frames.Load()
	a.pointer = PointerNo
	m.flush()
	if m.frames.Load() != before || len(rec.rects) == 0 {
		t.Errorf("a new shape drew the scene %d times and gave %v", m.frames.Load()-before, rec.rects)
	}
	for _, r := range rec.rects {
		if r.Dx() > 64 || r.Dy() > 64 || !inA.In(r) {
			t.Errorf("a new shape gave %v to the screen", r)
		}
	}
	if m.shape != PointerNo {
		t.Error("the new shape doesn't show until the mouse moves")
	}
	rec.rects = nil
	m.flush()
	if len(rec.rects) != 0 {
		t.Errorf("nothing changed, but %v went to the screen", rec.rects)
	}
}

// Every shape fits a hardware pointer at each scale (64 pixels), and points
// with one of its own pixels or from its middle.
func TestPointerShapes(t *testing.T) {
	for i := range shapes {
		s := &shapes[i]
		for scale := 1; scale <= 3; scale++ {
			img := s.image(scale)
			b := img.Bounds()
			if b.Min != (image.Point{}) || b.Dx() > 64 || b.Dy() > 64 || !s.hot.Mul(scale).In(b) {
				t.Errorf("shape %d at scale %d: %v, points with %v", i, scale, b, s.hot.Mul(scale))
			}
			if want := s.rect(image.Pt(100, 100), scale); want.Size() != b.Size() || want.Min.Add(s.hot.Mul(scale)) != image.Pt(100, 100) {
				t.Errorf("shape %d at scale %d is drawn in %v", i, scale, want)
			}
		}
	}
}

func BenchmarkPointerMove(b *testing.B) {
	m := New(nil)
	m.size = image.Pt(3000, 1900)
	m.screen = newSceneSurface(m.size)
	m.th.Scale = 2
	for i := 0; b.Loop(); i++ {
		m.movePointer(image.Pt(100+i%2000, 100+i%1500))
		m.flush()
	}
}
