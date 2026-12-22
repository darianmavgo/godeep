package dcp

import (
	"bytes"
	"image"
	"testing"
)

// TestExtensionDamage: each of the two buffers gets, in turn, all that
// changed since it was last up to date.
func TestExtensionDamage(t *testing.T) {
	ctx := t.Context()
	e := newExtension(image.Pt(50, 20))
	const stride = 256
	bufs := [2][]byte{make([]byte, stride*20), make([]byte, stride*20)}
	same := func(i int) bool {
		for y := range 20 {
			if !bytes.Equal(bufs[i][y*stride:y*stride+200], e.pix[y*200:y*200+200]) {
				return false
			}
		}
		return true
	}
	g, err := e.NewSurface(ctx, 60, 18) // wider and lower than the monitor
	if err != nil {
		t.Fatal(err)
	}
	s := g.(*extSurface)
	for i := range s.pix {
		s.pix[i] = byte(i*7 + 1)
	}
	if err := s.Present(ctx, s.Bounds()); err != nil || e.pix[0] != 0 {
		t.Fatal("a surface that isn't shown was drawn")
	}
	if err := e.Show(ctx, g); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if !e.take(i, bufs[i], stride) || !same(i) {
			t.Fatalf("buffer %d lacks the picture", i)
		}
		if e.take(i, bufs[i], stride) {
			t.Fatalf("buffer %d is sent twice", i)
		}
	}
	for n, r := range []image.Rectangle{image.Rect(3, 2, 9, 5), image.Rect(40, 10, 60, 18), image.Rect(0, 0, 1, 1)} {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				s.pix[4*(y*60+x)] = byte(200 + n)
			}
		}
		if err := s.Present(ctx, r); err != nil {
			t.Fatal(err)
		}
		if i := n % 2; !e.take(i, bufs[i], stride) || !same(i) {
			t.Errorf("after %v buffer %d lacks something", r, i)
		}
	}
	if err := e.Show(ctx, nil); err != nil {
		t.Fatal(err)
	}
	e.take(0, bufs[0], stride)
	if !same(0) || !bytes.Equal(e.pix, make([]byte, len(e.pix))) {
		t.Error("no surface isn't black")
	}
}
