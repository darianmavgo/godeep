package soft

import (
	"math"
	"testing"
	"time"

	"godeep/pkg/h26x"
)

// moving draws a scene that moves: waves, an edge, and grain.
func moving[T uint8 | uint16](m *Source[T], at int) {
	scale := float64(int(1) << (m.Depth - 8))
	seed := uint32(1)
	for i := range 3 {
		w, h, sx, sy := m.Width, m.Height, 0, 0
		if i > 0 {
			sx, sy = m.SubX, m.SubY
			w, h = (w+sx)>>sx, (h+sy)>>sy
		}
		m.Stride[i] = w + 5
		m.Planes[i] = make([]T, m.Stride[i]*h)
		for y := range h {
			for x := range w {
				fx, fy := float64(x<<sx)-1.75*float64(at), float64(y<<sy)-0.5*float64(at)
				v := 128 + 50*math.Sin(fx/9+float64(i))*math.Cos(fy/13) + 20*math.Sin(fx*fy/900)
				if dx, dy := x<<sx-40-3*at, y<<sy-50; dx*dx+dy*dy < 900 {
					v = 220 - 60*float64(i)
				}
				seed = seed*1664525 + 1013904223
				v += float64(seed>>30) - 1.5
				m.Planes[i][y*m.Stride[i]+x] = T(min(max(v, 0), 255) * scale)
			}
		}
	}
}

func psnr[T uint8 | uint16](m *Source[T], p *planes[T]) float64 {
	sum, n := 0.0, 0
	for y := range m.Height {
		for x := range m.Width {
			d := float64(m.Planes[0][y*m.Stride[0]+x]) - float64(p.p[0][y*p.stride[0]+x])
			sum += d * d
			n++
		}
	}
	top := float64(int(1)<<m.Depth - 1)
	return 10 * math.Log10(top*top*float64(n)/max(sum, 1e-9))
}

func roundTrip[T uint8 | uint16](t *testing.T, enc *Encoder, m Source[T], pictures int, encode func(*Source[T], bool, time.Duration) ([]byte, bool, error), mine func() *planes[T], theirs func(*Picture) *planes[T], left func(int) bool) (quality float64, size int) {
	t.Helper()
	var got *Picture
	d := Decoder{Show: func(p *Picture) error { got = p; return nil }}
	for i := range pictures {
		moving(&m, i)
		enc.Aside = left != nil && left(i)
		b, key, err := encode(&m, i == 7, time.Second/30)
		if err != nil {
			t.Fatal(err)
		}
		if key != (i == 0 || i == 7) {
			t.Fatalf("picture %d: key %v", i, key)
		}
		size += len(b)
		if enc.Aside && !key && i%2 == 0 {
			continue // lost on the way
		}
		got = nil
		if err := d.Decode(b); err != nil {
			t.Fatalf("picture %d: %v", i, err)
		}
		if got == nil || got.Width != m.Width || got.Height != m.Height || got.Depth != m.Depth {
			t.Fatalf("picture %d: got %+v", i, got)
		}
		p, own := theirs(got), mine()
		for plane := range 3 {
			for y := range p.h[plane] {
				for x := range p.w[plane] {
					if a, b := p.p[plane][y*p.stride[plane]+x], own.p[plane][y*own.stride[plane]+x]; a != b {
						t.Fatalf("%dx%d, picture %d, plane %d: (%d, %d) is %d, the encoder has %d", m.Width, m.Height, i, plane, x, y, a, b)
					}
				}
			}
		}
		if q := psnr(&m, p); i == 0 || q < quality {
			quality = q
		}
	}
	return quality, size
}

func TestEncode(t *testing.T) {
	for _, c := range []struct {
		w, h, depth, subX, subY, bitrate, quantizer int
		least                                       float64
	}{
		{320, 180, 8, 1, 1, 1000000, 0, 30},
		{1, 1, 8, 1, 1, 100000, 0, 20},
		{17, 9, 8, 1, 1, 100000, 0, 20},
		{65, 130, 8, 1, 1, 300000, 0, 28},
		{640, 90, 8, 1, 1, 1000000, 0, 28},
		{320, 180, 8, 1, 1, 0, 1, 45},
		{320, 180, 8, 1, 1, 0, 255, 15},
		{200, 111, 8, 0, 0, 1000000, 0, 30},
		{200, 111, 8, 1, 0, 1000000, 0, 30},
		{200, 111, 8, 0, 1, 1000000, 0, 30},
		{200, 111, 10, 1, 1, 1000000, 0, 30},
		{200, 111, 12, 1, 1, 0, 30, 35},
		{200, 111, 12, 0, 0, 0, 1, 45},
	} {
		for _, layered := range []bool{false, true} {
			enc := &Encoder{Bitrate: c.bitrate, Quantizer: c.quantizer, Layered: layered}
			var left func(int) bool
			if layered {
				left = func(i int) bool { return i%3 != 0 }
			}
			var q float64
			var size int
			if c.depth == 8 {
				m := Source[uint8]{Width: c.w, Height: c.h, Depth: c.depth, SubX: c.subX, SubY: c.subY, Color: h26x.Color{Matrix: 1}}
				q, size = roundTrip(t, enc, m, 12, enc.Encode, func() *planes[uint8] { return enc.low.eng.pic }, func(p *Picture) *planes[uint8] { return p.low }, left)
			} else {
				m := Source[uint16]{Width: c.w, Height: c.h, Depth: c.depth, SubX: c.subX, SubY: c.subY}
				q, size = roundTrip(t, enc, m, 12, enc.EncodeDeep, func() *planes[uint16] { return enc.high.eng.pic }, func(p *Picture) *planes[uint16] { return p.high }, left)
			}
			t.Logf("%+v layered %v: %.1f dB at worst, %d bytes", c, layered, q, size)
			if q < c.least {
				t.Errorf("%dx%d of %d bits: %.1f dB", c.w, c.h, c.depth, q)
			}
		}
	}
}

func TestForward(t *testing.T) {
	for size := range 4 {
		for kind := range 4 {
			if size == 3 && kind > 0 {
				continue
			}
			n := 4 << size
			var v, room [1024]float32
			var coef [1024]int32
			want := make([]uint8, n*n)
			for i := range want {
				want[i] = uint8(i*i*7 + i*31)
				v[i] = float32(want[i]) - 128
			}
			forward(v[:n*n], room[:n*n], size, kind)
			for i := range n * n {
				coef[i] = int32(math.Round(float64(v[i])))
			}
			got := make([]uint8, n*n)
			for i := range got {
				got[i] = 128
			}
			addTransform(got, n, &coef, size, kind, n*n, 255)
			for i := range got {
				if d := int(got[i]) - int(want[i]); d < -2 || d > 2 {
					t.Fatalf("size %d, kind %d: sample %d is %d, want %d", size, kind, i, got[i], want[i])
				}
			}
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	enc := &Encoder{Bitrate: 4000000}
	var m [8]Source[uint8]
	for i := range m {
		m[i] = Source[uint8]{Width: 1280, Height: 720, Depth: 8, SubX: 1, SubY: 1}
		moving(&m[i], i)
	}
	i := 0
	for b.Loop() {
		if _, _, err := enc.Encode(&m[min(i%16, 15-i%16)/2], false, time.Second/30); err != nil {
			b.Fatal(err)
		}
		i++
	}
}
