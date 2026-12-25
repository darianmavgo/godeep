package webaudio

import (
	_ "embed"
	"encoding/binary"
	"math"
	"math/cmplx"
	"sync"
)

// head.wav has 240 pairs of impulse responses, 256 samples each at 44100 Hz:
// what both ears hear of a click from 24 directions around and 10 up and down.
// It is Chromium's Composite.wav, made from the IRCAM Listen database.
//
//go:embed head.wav
var headWAV []byte

const (
	around  = 192 // directions, 8 for each measured one
	heights = 10  // from 45 degrees below to right above, by 15
)

type ear struct {
	f     *fft
	delay float32
}

// hrtfs are the responses for one sample rate.
type hrtfs struct {
	rate float64
	size int
	ears [heights][around][2]ear
}

var headOf struct {
	sync.Mutex
	m map[float64]*hrtfs
}

func hrtfsFor(rate float64) *hrtfs {
	headOf.Lock()
	defer headOf.Unlock()
	if h := headOf.m[rate]; h != nil {
		return h
	}
	h := &hrtfs{rate: rate}
	n := max(1<<int(math.Log2(256*rate/44100)), 16)
	h.size = 2 * n
	for e := range heights {
		h.level(e)
	}
	if headOf.m == nil {
		headOf.m = map[float64]*hrtfs{}
	}
	headOf.m[rate] = h
	return h
}

// highest is how far up was measured in each direction, by 15 degrees.
var highest = [24]int{90, 45, 60, 45, 75, 45, 60, 45, 75, 45, 60, 45, 75, 45, 60, 45, 75, 45, 60, 45, 75, 45, 60, 45}

func (h *hrtfs) level(e int) {
	up := -45 + 15*e
	for a, most := range highest {
		// the file has 0, 15 … 90 and then 315, 330, 345
		i := min(up, most) / 15
		if i < 0 {
			i += 10
		}
		h.ears[e][8*a] = h.measured(a*heights + i)
	}
	for a := 0; a < around; a += 8 {
		for j := 1; j < 8; j++ {
			for s := range 2 {
				h.ears[e][a+j][s] = between(h.ears[e][a][s], h.ears[e][(a+8)%around][s], float32(j)/8)
			}
		}
	}
}

func (h *hrtfs) measured(i int) (r [2]ear) {
	b := headWAV[44+i*256*4:]
	for s := range r {
		x := make([]float32, 256)
		for j := range x {
			v := int16(binary.LittleEndian.Uint16(b[4*j+2*s:]))
			x[j] = float32(v) / 32768
			if v > 0 {
				x[j] = float32(v) / 32767
			}
		}
		x = Resample(x, 44100, h.rate)
		n := h.size / 2
		if len(x) < n {
			x = append(x, make([]float32, n-len(x))...)
		}
		r[s] = h.ear(x)
	}
	return r
}

func (h *hrtfs) ear(x []float32) ear {
	n := h.size / 2
	f := newFFT(n)
	f.forward(x[:n])
	e := ear{delay: float32(f.straighten())}
	f.inverse(x[:n])
	m := min(len(x), n)
	fade := int(float32(h.rate) / 4410)
	for i := m - fade; i < m; i++ {
		x[i] *= 1 - float32(i-(m-fade))/float32(fade)
	}
	e.f = newFFT(h.size)
	e.f.forward(x[:m])
	return e
}

// straighten takes the average delay out of a response and returns it.
func (f *fft) straighten() float64 {
	sum, weight, last := 0.0, 0.0, 0.0
	per := 2 * math.Pi / float64(f.size)
	for i := range f.re {
		m, p := cmplx.Polar(complex(float64(f.re[i]), float64(f.im[i])))
		d := p - last
		last = p
		if d < -math.Pi {
			d += 2 * math.Pi
		}
		if d > math.Pi {
			d -= 2 * math.Pi
		}
		sum += m * d
		weight += m
	}
	late := -(sum / weight) / per
	if late > 20 {
		late -= 20
	}
	for i := 1; i < len(f.re); i++ {
		m, p := cmplx.Polar(complex(float64(f.re[i]), float64(f.im[i])))
		c := cmplx.Rect(m, p+float64(i)*late*per)
		f.re[i], f.im[i] = float32(real(c)), float32(imag(c))
	}
	f.re[0] = 0
	return late
}

func lerp(a, b, t float64) float64 { return a + t*(b-a) }

func between(a, b ear, x float32) ear {
	f := newFFT(a.f.size)
	t := float64(x)
	f.re[0] = float32((1-t)*float64(a.f.re[0]) + t*float64(b.f.re[0]))
	f.im[0] = float32((1-t)*float64(a.f.im[0]) + t*float64(b.f.im[0]))
	turn := func(d float64) float64 {
		if d > math.Pi {
			d -= 2 * math.Pi
		}
		if d < -math.Pi {
			d += 2 * math.Pi
		}
		return d
	}
	var phase, l1, l2 float64
	for i := 1; i < len(f.re); i++ {
		m1, p1 := cmplx.Polar(complex(float64(a.f.re[i]), float64(a.f.im[i])))
		m2, p2 := cmplx.Polar(complex(float64(b.f.re[i]), float64(b.f.im[i])))
		d1, d2 := 20*math.Log10(m1), 20*math.Log10(m2)
		s1, s2 := 1-t, t
		near := 2.0
		if i > 16 {
			near = 5
		}
		if d := d1 - d2; d < -near && d1 < 0 {
			s1 = math.Pow(s1, 0.75)
			s2 = 1 - s1
		} else if d > near && d2 < 0 {
			s2 = math.Pow(s2, 0.75)
			s1 = 1 - s2
		}
		m := math.Pow(10, 0.05*(s1*d1+s2*d2))
		t1, t2 := turn(p1-l1), turn(p2-l2)
		l1, l2 = p1, p2
		if t1-t2 > math.Pi {
			t2 += 2 * math.Pi
		} else if t2-t1 > math.Pi {
			t1 += 2 * math.Pi
		}
		phase = turn(phase + s1*t1 + s2*t2)
		c := cmplx.Rect(m, phase)
		f.re[i], f.im[i] = float32(real(c)), float32(imag(c))
	}
	// what has gone round the end isn't wanted
	b2 := make([]float32, f.size)
	f.inverse(b2)
	f.forward(b2[:f.size/2])
	return ear{f, float32(lerp(float64(a.delay), float64(b.delay), t))}
}

type spot struct{ around, up int }

// hrtf pans with the responses, fading from one to the next.
type hrtf struct {
	db    *hrtfs
	set   bool
	spots [2]spot
	conv  [2][2]*convolver // by spot and ear
	x, by float32
	on    int
	ring  [2][]float32
	at    int
}

func newHRTF(db *hrtfs) *hrtf {
	h := &hrtf{db: db}
	for i := range 2 {
		for j := range 2 {
			h.conv[i][j] = newConvolver(db.size)
		}
		h.ring[i] = make([]float32, quantum+int(toFrame(0.002, db.rate)))
	}
	return h
}

func (h *hrtf) pan(out, in *bus, azimuth, elevation float64) {
	a := -azimuth
	if a < 0 {
		a += 360
	}
	a = a / (360.0 / around)
	i := int(a)
	f := a - float64(i)
	want := spot{min(max(i, 0), around-1), int((min(max(elevation, -45), 90) + 45) / 15)}
	if !h.set {
		h.set, h.spots = true, [2]spot{want, want}
	}
	fade := float32(1.0 / 2048)
	if h.db.rate > 48000 {
		fade = 1.0 / 4096
	}
	if h.x == 0 && h.on == 0 && want != h.spots[0] {
		h.by, h.spots[1] = fade, want
	} else if h.x == 1 && h.on == 1 && want != h.spots[1] {
		h.by, h.spots[0] = -fade, want
	}
	fading := h.by != 0
	var k [2]*[around][2]ear
	for i, s := range h.spots {
		k[i] = &h.db.ears[s.up]
	}
	for e := range 2 {
		src := in.ch[0]
		if e == 1 && len(in.ch) > 1 {
			src = in.ch[1]
		}
		var d [2]float64
		for i, s := range h.spots {
			d[i] = lerp(float64(k[i][s.around][e].delay), float64(k[i][(s.around+1)%around][e].delay), f)
		}
		to := out.ch[e]
		h.late(e, to, src, lerp(d[0], d[1], float64(h.x)))
		var tmp [2][quantum]float32
		for i, s := range h.spots {
			if h.on == i || fading {
				h.conv[i][e].run(k[i][s.around][e].f, tmp[i][:], to)
			}
		}
		if !fading {
			copy(to, tmp[h.on][:])
			continue
		}
		x := h.x
		for i := range to {
			to[i] = float32((1-x)*tmp[0][i]) + float32(x*tmp[1][i])
			x += h.by
		}
	}
	h.at = (h.at + quantum) % len(h.ring[0])
	if fading {
		for range quantum {
			h.x += h.by
		}
		if h.by > 0 && abs(h.x-1) < h.by {
			h.on, h.x, h.by = 1, 1, 0
		} else if h.by < 0 && abs(h.x) < -h.by {
			h.on, h.x, h.by = 0, 0, 0
		}
	}
}

// late delays one ear.
func (h *hrtf) late(e int, to, from []float32, frames float64) {
	ring := h.ring[e]
	size, rate := len(ring), float64(float32(h.db.rate))
	t := min(max(frames/rate, 0), 0.002)
	x := float64(h.at+size) - t*rate
	if x >= float64(size) {
		x -= float64(size)
	}
	r := int(x)
	f := float32(x - float64(r))
	put(ring, h.at, from)
	for i := range to {
		a := ring[(r+i)%size]
		if f != 0 {
			a += float32(f * (ring[(r+i+1)%size] - a))
		}
		to[i] = a
	}
}

// Resample changes the sample rate as Chromium's SincResampler does.
func Resample(x []float32, from, to float64) []float32 {
	ratio := from / to
	if ratio == 1 || len(x) == 0 {
		return x
	}
	const size, offsets, block = 32, 32, 64
	scale := 0.9
	if ratio > 1 {
		scale *= 1 / ratio
	}
	kernels := make([]float32, size*(offsets+1))
	for o := range offsets + 1 {
		sub := float32(o) / offsets
		for i := range size {
			p := float32(math.Pi) * (float32(i-size/2) - sub)
			at := float64((float32(i) - sub) / size)
			v := scale
			if p != 0 {
				v = math.Sin(scale*float64(p)) / float64(p)
			}
			kernels[o*size+i] = float32(float64(float32(blackman(at))) * v)
		}
	}
	out := make([]float32, max(int(float64(len(x))/ratio), 1))
	var in [size]float32
	base, at, end := -size/2, 0.0, float64(block-size/2)
	for n := range out {
		for at >= end {
			at = max(0, at-end)
			base += int(end)
			end = block
		}
		i := int(at)
		v := (at - float64(i)) * offsets
		o := min(int(v), offsets-1)
		s := base + i
		src := in[:]
		if s >= 0 && s+size <= len(x) {
			src = x[s : s+size]
		} else {
			for j := range in {
				in[j] = 0
				if k := s + j; k >= 0 && k < len(x) {
					in[j] = x[k]
				}
			}
		}
		k1, k2 := kernels[o*size:(o+1)*size], kernels[(o+1)*size:(o+2)*size]
		var a, b float64
		for j, y := range src {
			a += float64(y) * float64(k1[j])
			b += float64(y) * float64(k2[j])
		}
		f := v - float64(o)
		out[n] = float32((1-f)*a + f*b)
		at += ratio
	}
	return out
}
