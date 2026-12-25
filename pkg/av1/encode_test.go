package av1

import (
	"math"
	"testing"
	"time"

	"github.com/gen2brain/gav1d/av1"

	"godeep/pkg/h26x"
	"godeep/pkg/vp9/soft"
)

// moving draws a scene that moves: waves, an edge, and grain.
func moving(m *soft.Source[uint8], at int) {
	seed := uint32(1)
	for i := range 3 {
		w, h, sub := m.Width, m.Height, 0
		if i > 0 {
			sub = m.SubX
			w, h = (w+sub)>>sub, (h+sub)>>sub
		}
		m.Stride[i] = w + 5
		m.Planes[i] = make([]uint8, m.Stride[i]*h)
		for y := range h {
			for x := range w {
				fx, fy := float64(x<<sub)-1.75*float64(at), float64(y<<sub)-0.5*float64(at)
				v := 128 + 50*math.Sin(fx/9+float64(i))*math.Cos(fy/13) + 20*math.Sin(fx*fy/900)
				if dx, dy := x<<sub-40-3*at, y<<sub-50; dx*dx+dy*dy < 900 {
					v = 220 - 60*float64(i)
				}
				seed = seed*1664525 + 1013904223
				v += float64(seed>>30) - 1.5
				m.Planes[i][y*m.Stride[i]+x] = uint8(min(max(v, 0), 255))
			}
		}
	}
}

// The decoder of another makes of every picture exactly what the encoder has.
func TestEncode(t *testing.T) {
	for _, c := range []struct {
		w, h, sub, bitrate, quantizer int
		least                         float64
	}{
		{64, 64, 1, 0, 60, 30},
		{320, 180, 1, 1000000, 0, 30},
		{1, 1, 1, 100000, 0, 20},
		{17, 9, 1, 100000, 0, 20},
		{65, 130, 1, 300000, 0, 28},
		{640, 90, 1, 1000000, 0, 28},
		{320, 180, 1, 0, 1, 45},
		{320, 180, 1, 0, 255, 15},
		{200, 111, 0, 1000000, 0, 30},
		{4200, 40, 1, 2000000, 0, 25},
		{40, 2400, 0, 2000000, 0, 25},
		{3000, 60, 1, 2000000, 0, 25},
	} {
		for _, layered := range []bool{false, true} {
			enc := &Encoder{Bitrate: c.bitrate, Quantizer: c.quantizer}
			m := soft.Source[uint8]{Width: c.w, Height: c.h, Depth: 8, SubX: c.sub, SubY: c.sub, Color: h26x.Color{Matrix: 1, Full: layered}}
			var d av1.Decoder
			d.Threads, d.FrameThreads = 1, 1
			quality, size := 100., 0
			for i := range 12 {
				moving(&m, i)
				enc.Aside = layered && i%3 != 0
				b, key, err := enc.Encode(&m, i == 7, time.Second/30)
				if err != nil || key != (i == 0 || i == 7) {
					t.Fatalf("picture %d: key %v, %v", i, key, err)
				}
				size += len(b)
				if enc.Aside && !key && i%2 == 0 {
					continue // lost on the way
				}
				pics, err := d.DecodeOBUs(b)
				if err != nil || len(pics) != 1 {
					t.Fatalf("%+v, picture %d of %d bytes: %d pictures, %v", c, i, len(b), len(pics), err)
				}
				p, own := pics[0], enc.pic
				if p.Width != c.w || p.Height != c.h || p.FullRange != layered || p.MatrixCoeffs != 1 {
					t.Fatalf("picture %d: got %dx%d, %v, %d", i, p.Width, p.Height, p.FullRange, p.MatrixCoeffs)
				}
				sum := 0.
				for plane := range 3 {
					stride := p.Stride[min(plane, 1)]
					for y := range own.h[plane] {
						for x := range own.w[plane] {
							a, b := p.Data[plane][y*stride+x], own.p[plane][y*own.stride[plane]+x]
							if a != b {
								t.Fatalf("%+v, picture %d, plane %d: (%d, %d) is %d, the encoder has %d", c, i, plane, x, y, a, b)
							}
							if plane == 0 {
								d := float64(a) - float64(m.Planes[0][y*m.Stride[0]+x])
								sum += d * d
							}
						}
					}
				}
				quality = min(quality, 10*math.Log10(255*255*float64(c.w*c.h)/max(sum, 1e-9)))
				p.Release()
			}
			t.Logf("%+v: %.1f dB, %d bytes", c, quality, size)
			if quality < c.least {
				t.Errorf("%+v: %.1f dB", c, quality)
			}
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	enc := &Encoder{Bitrate: 4000000}
	var m [8]soft.Source[uint8]
	for i := range m {
		m[i] = soft.Source[uint8]{Width: 1280, Height: 720, Depth: 8, SubX: 1, SubY: 1}
		moving(&m[i], i)
	}
	i, size := 0, 0
	for b.Loop() {
		out, _, err := enc.Encode(&m[min(i%16, 15-i%16)/2], false, time.Second/30)
		if err != nil {
			b.Fatal(err)
		}
		size += len(out)
		i++
	}
	b.ReportMetric(float64(size)/float64(b.N), "bytes/op")
}
