package simplefb

import (
	"testing"
)

func TestEarlyRejects(t *testing.T) {
	pix := make([]byte, 100*4*10)
	for _, c := range []struct {
		w, h, stride int
		f            string
	}{
		{100, 10, 400, "y8"},       // unknown format
		{100, 11, 400, "x8r8g8b8"}, // too tall for the buffer
		{100, 10, 399, "x8r8g8b8"}, // stride shorter than a row
		{0, 10, 400, "x8r8g8b8"},
	} {
		if _, ok := NewEarly(pix, c.w, c.h, c.stride, []byte(c.f)); ok {
			t.Errorf("accepted %+v", c)
		}
	}
	var zero Early // not Valid: drawing is a no-op, never a panic
	zero.Mark(1)
	zero.Fault(1, 0, 0, 0)
}

func TestEarlyRectAndText(t *testing.T) {
	w, h := 80, 40
	pix := make([]byte, w*h*4)
	e, ok := NewEarly(pix, w, h, w*4, []byte("x8r8g8b8"))
	if !ok {
		t.Fatal("NewEarly")
	}
	red := e.Color(0xff, 0, 0)
	e.Rect(2, 3, 10, 8, red)
	if got := uint32(pix[(3*w+2)*4]) | uint32(pix[(3*w+2)*4+1])<<8 | uint32(pix[(3*w+2)*4+2])<<16; got != red {
		t.Fatalf("rect pixel %#x", got)
	}
	if pix[3*w*4] != 0 || pix[(8*w+2)*4] != 0 {
		t.Fatal("rect spilled")
	}
	e.Text(0, 12, 2, "A", e.Color(0, 0xff, 0))
	lit := false
	for i := range pix[12*w*4:] {
		if pix[12*w*4+i] != 0 {
			lit = true
			break
		}
	}
	if !lit {
		t.Fatal("A drew nothing")
	}
}
