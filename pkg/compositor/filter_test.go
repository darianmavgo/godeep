package compositor

import (
	"encoding/binary"
	"image"
	"testing"
)

func TestFilterGains(t *testing.T) {
	if r, g, b := (Filter{}).Gains(); r != 256 || g != 256 || b != 256 {
		t.Errorf("no warmth: %d %d %d", r, g, b)
	}
	lg, lb := uint32(257), uint32(257)
	for w := 0; w <= 100; w += 10 {
		r, g, b := (Filter{Warmth: w}).Gains()
		if r != 256 || g >= lg || b >= lb || b > g {
			t.Errorf("warmth %d: %d %d %d", w, r, g, b)
		}
		lg, lb = g, b
	}
	if tint(0xffffffff, 256, 256, 256) != 0xffffffff {
		t.Error("gain 1 changes white")
	}
	if got := tint(0x00804020, 256, 128, 0); got != 0xff802000 {
		t.Errorf("tint %#x", got)
	}
}

// The point zoomed around stays under the pointer, and the view stays on
// the screen.
func TestFilterView(t *testing.T) {
	size := image.Pt(345, 223)
	for _, zoom := range []int{110, 200, 350, 1000} {
		for y := 0; y < size.Y; y += 37 {
			for x := 0; x < size.X; x += 41 {
				f := Filter{Zoom: zoom, Center: image.Pt(x, y)}
				v := f.View(size)
				if !v.In(image.Rectangle{Max: size}) || v.Empty() {
					t.Fatalf("%+v: view %v", f, v)
				}
				if sx := v.Min.X + x*v.Dx()/size.X; sx < x-2 || sx > x+2 {
					t.Fatalf("%+v: column %d shows %d", f, x, sx)
				}
			}
		}
	}
}

// Every display pixel that shows a changed scene pixel is inside Out.
func TestFilterOutCoversDamage(t *testing.T) {
	size := image.Pt(120, 90)
	stride := 4 * size.X
	for _, zoom := range []int{100, 130, 200, 370} {
		for _, r := range []image.Rectangle{image.Rect(0, 0, 1, 1), image.Rect(50, 40, 61, 47), image.Rect(119, 89, 120, 90)} {
			f := Filter{Zoom: zoom, Center: image.Pt(55, 45), Warmth: 0}
			src := make([]byte, stride*size.Y)
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					binary.LittleEndian.PutUint32(src[y*stride+4*x:], 0xffffffff)
				}
			}
			dst := make([]byte, stride*size.Y)
			f.apply(dst, stride, src, stride, image.Rectangle{Max: size}, size)
			out := f.Out(r, size)
			for y := range size.Y {
				for x := range size.X {
					if dst[y*stride+4*x] != 0 && !image.Pt(x, y).In(out) {
						t.Fatalf("zoom %d, damage %v: pixel %d,%d is outside %v", zoom, r, x, y, out)
					}
				}
			}
		}
	}
}

func BenchmarkNightFrame(b *testing.B) {
	size := image.Pt(3456, 2234)
	src, dst := make([]byte, 4*size.X*size.Y), make([]byte, 4*size.X*size.Y)
	f := Filter{Warmth: 60}
	for b.Loop() {
		f.apply(dst, 4*size.X, src, 4*size.X, image.Rectangle{Max: size}, size)
	}
}

func TestFilterDim(t *testing.T) {
	src := []byte{200, 100, 50, 0, 200, 100, 50, 0}
	for dim, want := range map[int]byte{0: 200, 50: 100, 100: 0} {
		dst := make([]byte, 8)
		f := Filter{Dim: dim}
		if f.plain() != (dim == 0) {
			t.Errorf("dim %d: plain %v", dim, f.plain())
		}
		f.apply(dst, 8, src, 8, image.Rect(0, 0, 2, 1), image.Pt(2, 1))
		if d := int(dst[0]) - int(want); d < -2 || d > 2 {
			t.Errorf("dim %d: blue %d, want %d", dim, dst[0], want)
		}
	}
}
