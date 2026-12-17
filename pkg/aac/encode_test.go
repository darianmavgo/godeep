package aac

import (
	"math"
	"math/rand"
	"testing"
)

// encoded is x through the encoder and back, in step with x, and the
// stream's bits a second.
func encoded(t testing.TB, x []float32, rate, bitrate int) ([]float32, int) {
	e, err := NewEncoder(rate, bitrate)
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDecoder(e.Config())
	if err != nil || d.Rate != rate || d.Channels != 1 {
		t.Fatal(d, err)
	}
	x = append(x, make([]float32, 2*frame-len(x)%frame)...)
	var out []float32
	bytes := 0
	for i := 0; i < len(x); i += frame {
		b, err := e.Encode(x[i : i+frame])
		if err != nil {
			t.Fatal(err)
		}
		if 8*len(b) > maxFrameBits+8 {
			t.Fatalf("a frame of %d bytes", len(b))
		}
		bytes += len(b)
		f, err := d.Decode(b)
		if err != nil || len(f) != 1 {
			t.Fatal(len(f), err)
		}
		out = append(out, f[0]...)
	}
	return out[frame:], 8 * bytes * rate / len(x)
}

// snr is how far the difference between two signals is under the first.
func snr(x, y []float32) float64 {
	var s, n float64
	for i, v := range x[:min(len(x), len(y))] {
		s += float64(v) * float64(v)
		n += float64(v-y[i]) * float64(v-y[i])
	}
	return 10 * math.Log10(s/(n+1e-30))
}

// What goes in comes out: tones, a sweep, speech-like bursts, noise, clicks
// and silence, within the bit rate. Most of white noise's error is what
// lies above 15 kHz, under the threshold of hearing: it is left out.
func TestEncode(t *testing.T) {
	const rate = 48000
	r := rand.New(rand.NewSource(1))
	phase := 0.0
	for _, c := range []struct {
		name  string
		least float64 // dB
		f     func(i int) float64
	}{
		{"tone", 40, func(i int) float64 { return 0.5 * math.Sin(2*math.Pi*440*float64(i)/rate) }},
		{"loud tone", 40, func(i int) float64 { return math.Sin(2 * math.Pi * 1000 * float64(i) / rate) }},
		{"sweep", 25, func(i int) float64 {
			phase += 2 * math.Pi * (50 + 12000*float64(i)/rate) / rate
			return 0.4 * math.Sin(phase)
		}},
		{"bursts", 20, func(i int) float64 {
			v := 0.0
			for k := 1.0; k < 30; k++ {
				v += math.Sin(2*math.Pi*140*k*float64(i)/rate) / k
			}
			return 0.2 * v * max(0, math.Sin(2*math.Pi*4*float64(i)/rate))
		}},
		{"noise", 4, func(int) float64 { return r.Float64()*0.6 - 0.3 }},
		{"clicks", 3, func(i int) float64 {
			if i%9000 == 4000 {
				return 0.9
			}
			return 0
		}},
	} {
		x := make([]float32, rate)
		for i := range x {
			x[i] = float32(c.f(i))
		}
		y, bps := encoded(t, x, rate, 128000)
		if n := snr(x, y); n < c.least || bps > 132000 {
			t.Errorf("%s: %.1f dB at %d bit/s", c.name, n, bps)
		} else {
			t.Logf("%s: %.1f dB at %d bit/s", c.name, n, bps)
		}
	}
	y, bps := encoded(t, make([]float32, rate), rate, 128000)
	for _, v := range y {
		if v != 0 {
			t.Fatal("silence isn't silent")
		}
	}
	if bps > 4000 {
		t.Errorf("silence takes %d bit/s", bps)
	}
}

// forward and inverse, windowed and overlapped, give the samples back.
func TestForward(t *testing.T) {
	tr := newTransform(frame)
	x := make([]float64, 3*frame)
	for i := range x {
		x[i] = rand.Float64() - 0.5
	}
	w := windowLong[0]
	window := func(b []float64) {
		for i := range frame {
			b[i] *= w[i]
			b[frame+i] *= w[frame-1-i]
		}
	}
	out := make([]float64, 3*frame)
	for at := 0; at < 2*frame; at += frame {
		b, c, y := append([]float64(nil), x[at:at+2*frame]...), make([]float64, frame), make([]float64, 2*frame)
		window(b)
		tr.forward(b, c)
		tr.inverse(c, y)
		window(y)
		for i, v := range y {
			out[at+i] += v
		}
	}
	for i := frame; i < 2*frame; i++ {
		if math.Abs(out[i]-x[i]) > 1e-10 {
			t.Fatalf("sample %d is %g instead of %g", i, out[i], x[i])
		}
	}
}

// Whatever comes in, what comes out decodes.
func FuzzEncode(f *testing.F) {
	f.Add(int64(1), 1.0, uint16(128))
	f.Add(int64(2), 1e-6, uint16(16))
	f.Add(int64(3), 1e9, uint16(288))
	f.Fuzz(func(t *testing.T, seed int64, loud float64, kbits uint16) {
		r := rand.New(rand.NewSource(seed))
		x := make([]float32, 3*frame)
		for i := range x {
			x[i] = float32((r.Float64() - 0.5) * loud * math.Pow(r.Float64(), 9))
		}
		encoded(t, x, rates[r.Intn(len(rates)-1)].hz, min(max(int(kbits), 70), 40)*1000)
	})
}

func BenchmarkEncode(b *testing.B) {
	e, _ := NewEncoder(48000, 128000)
	x := make([]float32, frame)
	for i := range x {
		x[i] = rand.Float32() - 0.5
	}
	for b.Loop() {
		if _, err := e.Encode(x); err != nil {
			b.Fatal(err)
		}
	}
}
