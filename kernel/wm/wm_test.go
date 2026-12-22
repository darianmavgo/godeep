package wm

import (
	"context"
	"image"
	"image/color"
	"testing"

	"godeep/kernel/input"
)

var red = color.RGBA{0xff, 0, 0, 0xff}
var green = color.RGBA{0, 0xff, 0, 0xff}

func TestScalePointer(t *testing.T) {
	cases := []struct {
		dx, dy int32
		scale  int
		x, y   int
	}{
		{1, 0, 2, 2, 0},
		{-3, 1, 2, -6, 2},
		{12, 0, 2, 48, 0},
		{30, -1, 1, 120, -4},
		{4, -4, 0, 4, -4},
	}
	for _, c := range cases {
		x, y := scalePointer(c.dx, c.dy, c.scale)
		if x != c.x || y != c.y {
			t.Errorf("scalePointer(%d,%d,%d) = %d,%d, want %d,%d", c.dx, c.dy, c.scale, x, y, c.x, c.y)
		}
	}
}

// recSurface records Present rectangles. The scene itself is the compositor's
// offscreen buffer, not a stand-in for a device.
type recSurface struct {
	*sceneSurface
	rects []image.Rectangle
}

func (s *recSurface) Present(_ context.Context, r image.Rectangle) error {
	s.rects = append(s.rects, r)
	return nil
}

func TestPointerMotionPresentsCursorNotTheSpan(t *testing.T) {
	m := New(nil)
	m.size = image.Pt(400, 300)
	rec := &recSurface{sceneSurface: newSceneSurface(m.size)}
	m.screen = rec
	m.ptr = image.Pt(10, 10)
	m.ptrOn = true
	m.ptrDirty = true
	m.flush()
	rec.rects = nil

	m.movePointer(image.Pt(30, 250))
	if !m.damage.Empty() {
		t.Fatalf("pointer motion damaged the scene: %v", m.damage)
	}
	m.flush()
	if len(rec.rects) == 0 {
		t.Fatal("no present")
	}
	for _, r := range rec.rects {
		if r.Dx() > 11 || r.Dy() > len(arrow) {
			t.Fatalf("present %v covers the travel, not the cursor", r)
		}
	}
	if a := rec.Pix()[10*rec.Stride()+4*10+3]; a != 0 {
		t.Fatalf("old cursor pixel alpha %d", a)
	}
	if a := rec.Pix()[250*rec.Stride()+4*30+3]; a != 0xff {
		t.Fatalf("new cursor pixel alpha %d", a)
	}
}

func TestInputKeepsMotionWhenTheQueueIsFull(t *testing.T) {
	m := New(nil)
	for range cap(m.req) {
		m.Input(input.Event{Kind: input.Button, Code: 0, Down: true})
	}
	m.Input(input.Event{Kind: input.Motion, DX: 3, DY: -1})
	m.Input(input.Event{Kind: input.Motion, DX: 4, DY: 2})
	dx, dy := m.takeMotion(0, 0)
	if dx != 7 || dy != 1 {
		t.Fatalf("pending motion %d,%d", dx, dy)
	}
}

func TestPointerTuning(t *testing.T) {
	for _, c := range []struct{ speed, dx, want int }{{0, 5, 5}, {100, 5, 5}, {50, 1, 1}, {50, -1, -1}, {50, 10, 5}, {200, 3, 6}, {50, 0, 0}} {
		if got, _ := (PointerTuning{Speed: c.speed}).move(c.dx, 0); got != c.want {
			t.Errorf("%d%% of %d is %d, want %d", c.speed, c.dx, got, c.want)
		}
	}
	m := &Manager{}
	m.SetPointer(PointerTuning{Scroll: 50, Natural: true})
	sum := int32(0)
	for range 5 {
		_, dy := m.scroll(0, 1)
		sum += dy
	}
	if sum != -2 {
		t.Errorf("5 clicks at half speed scroll %d, want -2", sum)
	}
}
