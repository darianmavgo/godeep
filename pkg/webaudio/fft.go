package webaudio

import (
	"math"
	"math/cmplx"
	"sync"
)

// fft is a transform of real samples. The spectrum has size/2 bins; the
// imaginary part of the first is the real part of the one at the end.
type fft struct {
	size   int
	re, im []float32
	turns  []complex128
	z      []complex128
}

var turnsOf sync.Map

func turns(n int) []complex128 {
	if t, ok := turnsOf.Load(n); ok {
		return t.([]complex128)
	}
	t := make([]complex128, n)
	for i := range t {
		s, c := math.Sincos(-2 * math.Pi * float64(i) / float64(n))
		t[i] = complex(c, s)
	}
	turnsOf.Store(n, t)
	return t
}

func newFFT(size int) *fft {
	return &fft{size: size, re: make([]float32, size/2), im: make([]float32, size/2), turns: turns(size), z: make([]complex128, size/2)}
}

// run transforms z in place; t has the turns of twice its length.
func fftRun(z, t []complex128) {
	n := len(z)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			z[i], z[j] = z[j], z[i]
		}
	}
	for m := 2; m <= n; m <<= 1 {
		h, step := m/2, len(t)/m
		for i := 0; i < n; i += m {
			a, b := z[i:i+h], z[i+h:i+m]
			for k := range a {
				x := b[k] * t[k*step]
				a[k], b[k] = a[k]+x, a[k]-x
			}
		}
	}
}

// forward transforms samples; those past the end of b are zero.
func (f *fft) forward(b []float32) {
	h := f.size / 2
	for i := range f.z {
		var x, y float32
		if 2*i < len(b) {
			x = b[2*i]
		}
		if 2*i+1 < len(b) {
			y = b[2*i+1]
		}
		f.z[i] = complex(float64(x), float64(y))
	}
	fftRun(f.z, f.turns)
	f.re[0] = float32(real(f.z[0]) + imag(f.z[0]))
	f.im[0] = float32(real(f.z[0]) - imag(f.z[0]))
	for k := 1; k <= h/2; k++ {
		a, b := f.z[k], cmplx.Conj(f.z[h-k])
		even, odd := (a+b)/2, (a-b)*complex(0, -0.5)*f.turns[k]
		x, y := even+odd, cmplx.Conj(even-odd)
		f.re[k], f.im[k] = float32(real(x)), float32(imag(x))
		f.re[h-k], f.im[h-k] = float32(real(y)), float32(imag(y))
	}
}

// inverse undoes forward.
func (f *fft) inverse(b []float32) {
	h := f.size / 2
	d, n := float64(f.re[0]), float64(f.im[0])
	f.z[0] = complex((d+n)/2, -(d-n)/2) // conjugate, to use the same transform
	for k := 1; k <= h/2; k++ {
		x := complex(float64(f.re[k]), float64(f.im[k]))
		y := complex(float64(f.re[h-k]), -float64(f.im[h-k]))
		even, odd := (x+y)/2, (x-y)/2*cmplx.Conj(f.turns[k])
		f.z[k] = cmplx.Conj(even + odd*1i)
		f.z[h-k] = cmplx.Conj(cmplx.Conj(even) + cmplx.Conj(odd)*1i)
	}
	fftRun(f.z, f.turns)
	by := 1 / float64(h)
	for i, v := range f.z {
		b[2*i] = float32(real(v) * by)
		b[2*i+1] = float32(-imag(v) * by)
	}
}

func (f *fft) multiply(g *fft) {
	r, i := f.re[0], f.im[0]
	for k, a := range f.re {
		b, c, d := f.im[k], g.re[k], g.im[k]
		f.re[k] = float32(a*c) - float32(b*d)
		f.im[k] = float32(a*d) + float32(b*c)
	}
	f.re[0], f.im[0] = r*g.re[0], i*g.im[0]
}

// convolver applies a spectrum of half its size, half a size late.
type convolver struct {
	f             *fft
	in, out, last []float32
	at            int
}

func newConvolver(size int) *convolver {
	return &convolver{f: newFFT(size), in: make([]float32, size/2), out: make([]float32, size), last: make([]float32, size/2)}
}

func (c *convolver) run(k *fft, to, from []float32) {
	h := len(c.in)
	for len(from) > 0 {
		n := min(len(from), h-c.at)
		copy(c.in[c.at:], from[:n]) // before to, which may be the same
		copy(to[:n], c.out[c.at:])
		from, to = from[n:], to[n:]
		if c.at += n; c.at == h {
			c.f.forward(c.in)
			c.f.multiply(k)
			c.f.inverse(c.out)
			addTo(c.out[:h], c.last)
			copy(c.last, c.out[h:])
			c.at = 0
		}
	}
}

// direct convolves with a short kernel, without delay.
type direct struct {
	k, hist []float32 // k is backwards
}

func newDirect(k []float32, block int) *direct {
	d := &direct{make([]float32, len(k)), make([]float32, len(k)-1+block)}
	for i, v := range k {
		d.k[len(k)-1-i] = v
	}
	return d
}

func (d *direct) run(to, from []float32) {
	n := len(d.k)
	copy(d.hist[n-1:], from)
	i := 0
	for ; i+4 <= len(from); i += 4 {
		var a, b, c, e float32
		h := d.hist[i : i+n+3]
		for j, k := range d.k {
			w := h[j : j+4 : j+4]
			a += float32(k * w[0])
			b += float32(k * w[1])
			c += float32(k * w[2])
			e += float32(k * w[3])
		}
		to[i], to[i+1], to[i+2], to[i+3] = a, b, c, e
	}
	for ; i < len(from); i++ {
		var a float32
		h := d.hist[i : i+n]
		for j, k := range d.k {
			a += float32(k * h[j])
		}
		to[i] = a
	}
	copy(d.hist, d.hist[len(from):len(from)+n-1])
}

// Convolver is a ConvolverNode.
type Convolver struct {
	reverb *reverb
	rate   float64
}

func (g *Graph) Convolver() (*Node, *Convolver) {
	k := &Convolver{rate: g.rate}
	n := g.node(k, 1, 1)
	n.mode = ClampedMax
	n.disable()
	return n, k
}

func (k *Convolver) tail() (float64, float64) {
	if k.reverb == nil {
		return 0, 0
	}
	return float64(k.reverb.length) / k.rate, 0
}

func (k *Convolver) size(n *Node, in int) int {
	if k.reverb != nil {
		in = max(in, k.reverb.channels)
	}
	return min(max(in, 1), 2)
}

// Set gives the node its impulse response, or none.
func (k *Convolver) Set(n *Node, b *Buffer, normalize bool) {
	k.reverb = nil
	if b != nil {
		k.reverb = newReverb(b, normalize)
	}
	n.g.mark(n.in[0])
	n.g.resize(n.out[0], k.size(n, n.in[0].channels))
}

func (k *Convolver) process(n *Node) {
	if k.reverb == nil {
		n.out[0].bus.wipe()
		return
	}
	k.reverb.run(n.out[0].bus, n.in[0].signal())
}

type reverb struct {
	length, channels int
	lines            []*line
	tmp              [2][quantum]float32
}

func newReverb(b *Buffer, normalize bool) *reverb {
	r := &reverb{length: b.Len, channels: len(b.Data)}
	scale := float32(1)
	if normalize {
		power := float32(0)
		for _, c := range b.Data {
			var s [8]float32
			for i, v := range c {
				s[i&7] += v * v
			}
			for _, v := range s {
				power += v
			}
		}
		power = float32(math.Sqrt(float64(power / float32(r.channels*b.Len))))
		if !(power >= 0.000125) || math.IsInf(float64(power), 0) {
			power = 0.000125
		}
		scale = 1 / power
		at := float32(0.05)
		scale *= float32(math.Pow(10, float64(-58*at)))
		if b.Rate != 0 {
			scale *= 44100 / b.Rate
		}
		if r.channels == 4 {
			scale *= 0.5
		}
	}
	phase := 0
	for i := range max(r.channels, 2) {
		r.lines = append(r.lines, newLine(b.Data[min(i, r.channels-1)], phase, scale))
		phase += quantum
	}
	return r
}

func (r *reverb) run(out, in *bus) {
	l := in.ch[0]
	rr := l
	if len(in.ch) == 2 {
		rr = in.ch[1]
	}
	switch {
	case len(out.ch) == 2 && r.channels == 4:
		r.lines[0].run(out.ch[0], l)
		r.lines[1].run(out.ch[1], l)
		r.lines[2].run(r.tmp[0][:], rr)
		r.lines[3].run(r.tmp[1][:], rr)
		addTo(out.ch[0], r.tmp[0][:])
		addTo(out.ch[1], r.tmp[1][:])
	case len(out.ch) == 2 && (len(in.ch) == 2 || r.channels == 2):
		r.lines[0].run(out.ch[0], l)
		r.lines[1].run(out.ch[1], rr)
	case len(out.ch) == 1 && len(in.ch) == 1 && r.channels == 1:
		r.lines[0].run(out.ch[0], l)
	default:
		out.wipe()
	}
}

// line convolves one channel: the start of the response directly, the rest in
// longer and longer pieces, each of which has that much more time.
type line struct {
	stages []*stage
	sum    []float32
	at     int
}

type stage struct {
	direct *direct
	conv   *convolver
	kernel *fft
	early  []float32
	pos    int
	post   int
	read   int
	done   int
	tmp    [quantum]float32
}

func newLine(resp []float32, phase int, scale float32) *line {
	l := &line{sum: make([]float32, len(resp)+quantum)}
	size := 128
	for i, at := 0, 0; at < len(resp); i++ {
		n := min(size/2, len(resp)-at)
		s := &stage{}
		part := make([]float32, size/2)
		delay := at
		if at == 0 {
			scaled(part, resp[:n], scale)
			s.direct = newDirect(part, quantum)
		} else {
			copy(part, resp[at:at+n])
			s.kernel = newFFT(size)
			s.kernel.forward(part)
			scaled(s.kernel.re, s.kernel.re, scale)
			scaled(s.kernel.im, s.kernel.im, scale)
			s.conv = newConvolver(size)
			if delay >= size/2 {
				delay -= size / 2
			}
		}
		pre := 0
		if delay > 0 {
			pre = (phase + i*quantum) % min(size/2, delay)
		}
		pre = pre / quantum * quantum
		if pre > delay {
			pre = 0
		}
		s.early, s.post = make([]float32, pre), delay-pre
		l.stages = append(l.stages, s)
		at += n
		if at != n {
			size = min(size*2, 8192)
		}
	}
	return l
}

func (l *line) run(to, from []float32) {
	for _, s := range l.stages {
		s.run(l, from)
	}
	n := copy(to, l.sum[l.at:])
	clear(l.sum[l.at : l.at+n])
	if n < len(to) {
		copy(to[n:], l.sum)
		clear(l.sum[:len(to)-n])
	}
	l.at = (l.at + len(to)) % len(l.sum)
}

func (s *stage) run(l *line, from []float32) {
	src := from
	if len(s.early) > 0 {
		src = s.early[s.pos : s.pos+quantum]
	}
	if s.done >= len(s.early) {
		if s.direct != nil {
			s.direct.run(s.tmp[:], src)
		} else {
			s.conv.run(s.kernel, s.tmp[:], src)
		}
		at := (s.read + s.post) % len(l.sum)
		n := min(quantum, len(l.sum)-at)
		addTo(l.sum[at:at+n], s.tmp[:n])
		addTo(l.sum[:quantum-n], s.tmp[n:])
	}
	s.read = (s.read + quantum) % len(l.sum)
	if len(s.early) > 0 {
		copy(src, from)
		if s.pos += quantum; s.pos >= len(s.early) {
			s.pos = 0
		}
	}
	s.done = min(s.done+quantum, 1<<40)
}
