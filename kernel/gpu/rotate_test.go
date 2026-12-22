package gpu

import (
	"encoding/binary"
	"image"
	"testing"
)

func TestTurn(t *testing.T) {
	size := image.Pt(70, 45)
	src := make([]byte, 4*size.X*size.Y)
	for i := range size.X * size.Y {
		binary.LittleEndian.PutUint32(src[4*i:], uint32(i))
	}
	for q := range 4 {
		out := turnSize(size, q)
		dst := make([]byte, 4*out.X*out.Y)
		// Two parts, as damage comes.
		for _, r := range []image.Rectangle{image.Rect(0, 0, 33, 45), image.Rect(33, 0, 70, 45)} {
			turn(dst, 4*out.X, src, 4*size.X, r, size, q)
		}
		// The top left corner goes clockwise round the picture.
		corner := []image.Point{{0, 0}, {out.X - 1, 0}, {out.X - 1, out.Y - 1}, {0, out.Y - 1}}[q]
		if got := binary.LittleEndian.Uint32(dst[4*(corner.Y*out.X+corner.X):]); got != 0 {
			t.Errorf("%d quarter turns: pixel %d in the corner %v", q, got, corner)
		}
		seen := map[uint32]bool{}
		for i := range out.X * out.Y {
			seen[binary.LittleEndian.Uint32(dst[4*i:])] = true
		}
		if len(seen) != size.X*size.Y {
			t.Errorf("%d quarter turns: %d pixels arrived of %d", q, len(seen), size.X*size.Y)
		}
		r := image.Rect(3, 5, 20, 9)
		x, y := turnPoint(10, 7, size, q)
		if got := turnRect(r, size, q); !image.Pt(x, y).In(got) || got.Dx()*got.Dy() != r.Dx()*r.Dy() || !got.In(image.Rectangle{Max: out}) {
			t.Errorf("%d quarter turns: %v became %v", q, r, got)
		}
	}
}

func TestPickMode(t *testing.T) {
	modes := []Mode{{3840, 2160, 60}, {3840, 2160, 30}, {2560, 1440, 144}, {2560, 1440, 59.95}, {1920, 1080, 60}}
	for _, c := range []struct {
		want Mode
		i    int
	}{{Mode{}, 0}, {Mode{2560, 1440, 60}, 3}, {Mode{2560, 1440, 120}, 2}, {Mode{3840, 2160, 30}, 1}, {Mode{800, 600, 60}, 0}} {
		if got := PickMode(modes, c.want); got != c.i {
			t.Errorf("%v: mode %d, want %d", c.want, got, c.i)
		}
	}
	if PickMode(nil, Mode{}) != 0 {
		t.Error("no modes")
	}
}
