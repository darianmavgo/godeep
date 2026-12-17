package denoise

import (
	"bytes"
	"math"
	"math/rand/v2"
	"sync"
	"testing"
)

const testW, testH = 320, 240

// scene is picture n of a clean film: a still background with texture, a
// textured box that moves two pixels a picture, and a faint grey disc that
// moves one.
func scene(n int) []byte {
	p := make([]byte, testW*testH*3/2)
	inBox := func(x, y int) bool { x -= 40 + 2*n; return x >= 0 && x < 60 && y >= 60 && y < 120 }
	inDisc := func(x, y int) bool { x -= 60 + n; y -= 180; return x*x+y*y < 30*30 }
	for y := range testH {
		for x := range testW {
			v := 60 + x/4 + 20*(x/16+y/16&1)
			switch {
			case inBox(x, y):
				v = 150 + 40*((x-2*n)/6+y/6&1)
			case inDisc(x, y):
				v += 14
			}
			p[y*testW+x] = byte(v)
		}
	}
	for y := range testH / 2 {
		for x := range testW / 2 {
			u, v := 120, 135
			if inBox(2*x, 2*y) {
				u, v = 90, 170
			}
			p[testW*testH+y*testW+2*x], p[testW*testH+y*testW+2*x+1] = byte(u), byte(v)
		}
	}
	return p
}

func noisy(clean []byte, dev float64, r *rand.Rand) []byte {
	out := make([]byte, len(clean))
	for i, v := range clean {
		out[i] = byte(min(max(math.Round(float64(v)+r.NormFloat64()*dev), 0), 255))
	}
	return out
}

// off is the deviation from the clean picture, in brightness: where nothing
// ever moves, and in the box and the disc and where they just were.
func off(got, clean []byte, n int) (still, moved float64) {
	var s, m float64
	var ns, nm int
	for y := range testH {
		for x := range testW {
			d := float64(got[y*testW+x]) - float64(clean[y*testW+x])
			dx, dy := x-60-n, y-180
			switch {
			case y >= 60 && y < 120 && x >= 40+2*n-20 && x < 40+2*n+60, dx >= -40 && dx < 30 && dy >= -30 && dy < 30:
				m, nm = m+d*d, nm+1
			case y < 50:
				s, ns = s+d*d, ns+1
			}
		}
	}
	return math.Sqrt(s / float64(ns)), math.Sqrt(m / float64(nm))
}

func filter(f *Filter, p []byte) ([]byte, []byte) {
	return f.Picture(p[:testW*testH], testW, p[testW*testH:], testW)
}

func TestNoiseGoesAndMovementStays(t *testing.T) {
	for _, dev := range []float64{2, 4, 7} {
		r := rand.New(rand.NewPCG(1, uint64(dev)))
		f := New(testW, testH)
		var still, moved float64
		for n := range 40 {
			clean := scene(n)
			y, _ := filter(f, noisy(clean, dev, r))
			still, moved = off(y, clean, n)
		}
		t.Logf("noise %.0f: %.2f left where nothing moves, %.2f where something does; the filter measures %.2f", dev, still, moved, f.Noise())
		if still > 0.25*dev {
			t.Errorf("noise %.0f: %.2f is left where nothing moves", dev, still)
		}
		if moved > 0.85*dev { // ghosts would be worse than the noise
			t.Errorf("noise %.0f: %.2f off where something moves", dev, moved)
		}
	}
}

// A clean film comes out as it went in, or a level off.
func TestCleanFilmIsKept(t *testing.T) {
	f := New(testW, testH)
	for n := range 10 {
		clean := scene(n)
		y, c := filter(f, clean)
		_, moved := off(y, clean, n)
		if moved > 1 || !bytes.Equal(c[:testW], clean[testW*testH:][:testW]) {
			t.Fatalf("picture %d: %.2f off where something moves", n, moved)
		}
	}
}

// A cut is a new picture, not a mixture.
func TestCut(t *testing.T) {
	f := New(testW, testH)
	r := rand.New(rand.NewPCG(1, 2))
	a, b := bytes.Repeat([]byte{40}, testW*testH*3/2), bytes.Repeat([]byte{200}, testW*testH*3/2)
	for range 20 {
		filter(f, noisy(a, 4, r))
	}
	in := noisy(b, 4, r)
	y, c := filter(f, in)
	if !bytes.Equal(y, in[:testW*testH]) || !bytes.Equal(c, in[testW*testH:]) {
		t.Error("the picture after a cut isn't the new one")
	}
}

// Strips may be filtered at once, with padded rows.
func TestParallel(t *testing.T) {
	one, many := New(testW, testH), New(testW, testH)
	many.Run = func(n int, g func(int)) {
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() { defer wg.Done(); g(i) }()
		}
		wg.Wait()
	}
	r := rand.New(rand.NewPCG(3, 4))
	const stride = testW + 64
	for n := range 8 {
		p := noisy(scene(n), 5, r)
		pad := make([]byte, stride*testH*3/2)
		for y := range testH * 3 / 2 {
			copy(pad[y*stride:], p[y*testW:][:testW])
		}
		y1, c1 := filter(one, p)
		y2, c2 := many.Picture(pad, stride, pad[stride*testH:], stride)
		if !bytes.Equal(y1, y2) || !bytes.Equal(c1, c2) {
			t.Fatalf("picture %d differs", n)
		}
	}
}

func BenchmarkPicture1080p(b *testing.B) {
	const w, h = 1920, 1080
	f, r := New(w, h), rand.New(rand.NewPCG(1, 1))
	var in [2][]byte
	for i := range in {
		in[i] = noisy(bytes.Repeat([]byte{110}, w*h*3/2), 6, r)
	}
	for n := 0; b.Loop(); n++ {
		p := in[n&1]
		f.Picture(p[:w*h], w, p[w*h:], w)
	}
}

func BenchmarkPicture1080pParallel(b *testing.B) {
	const w, h = 1920, 1080
	f, r := New(w, h), rand.New(rand.NewPCG(1, 1))
	f.Run = func(n int, g func(int)) {
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() { defer wg.Done(); g(i) }()
		}
		wg.Wait()
	}
	in := noisy(bytes.Repeat([]byte{110}, w*h*3/2), 6, r)
	for b.Loop() {
		f.Picture(in[:w*h], w, in[w*h:], w)
	}
}
