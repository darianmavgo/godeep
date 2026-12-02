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
