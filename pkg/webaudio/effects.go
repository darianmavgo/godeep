package webaudio

import (
	"math"
	"math/cmplx"
)

// Gain is a GainNode.
type Gain struct{ Gain *Param }

func (g *Graph) Gain(gain float32) (*Node, *Gain) {
	k := &Gain{g.param(gain, -farthest, farthest)}
	n := g.node(k, 1, 1)
	n.params = []*Param{k.Gain}
	return n, k
}

func (k *Gain) size(_ *Node, in int) int { return in }

func (k *Gain) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	if len(in.ch) != len(out.ch) {
		out.wipe()
		return
	}
	if k.Gain.varies() {
		v := k.Gain.values()
		if in.silent {
			out.wipe()
			return
		}
		for c, s := range in.ch {
			d := out.ch[c]
			for i, x := range s {
				d[i] = x * v[i]
			}
		}
		return
	}
	v := k.Gain.steady()
	if v == 0 || in.silent {
		out.wipe()
		return
	}
	for c, s := range in.ch {
		if v == 1 {
			copy(out.ch[c], s)
		} else {
			scaled(out.ch[c], s, v)
		}
	}
}

// Stereo is a StereoPannerNode.
type Stereo struct{ Pan *Param }

func (g *Graph) Stereo(pan float32) (*Node, *Stereo) {
	k := &Stereo{g.param(clamp32(pan, -1, 1), -1, 1)}
	n := g.node(k, 1, 2)
	n.mode, n.params = ClampedMax, []*Param{k.Pan}
	return n, k
}

func (k *Stereo) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	if len(n.in[0].outs) == 0 && len(n.in[0].live) == 0 {
		out.wipe()
		return
	}
	a, l, r := in.ch[0], out.ch[0], out.ch[1]
	if k.Pan.varies() {
		v := k.Pan.values()
		if len(in.ch) == 1 {
			for i, x := range a {
				s, c := math.Sincos((float64(v[i])*0.5 + 0.5) * (math.Pi / 2))
				l[i], r[i] = float32(float64(x)*c), float32(float64(x)*s)
			}
			return
		}
		for i, y := range in.ch[1] {
			p, x := float64(v[i]), a[i]
			if p <= 0 {
				s, c := math.Sincos((p + 1) * (math.Pi / 2))
				l[i], r[i] = float32(float64(x)+float64(y)*c), float32(float64(y)*s)
			} else {
				s, c := math.Sincos(p * (math.Pi / 2))
				l[i], r[i] = float32(float64(x)*c), float32(float64(y)+float64(x)*s)
			}
		}
		return
	}
	p := float64(k.Pan.steady())
	at := p*0.5 + 0.5
	if len(in.ch) > 1 {
		if at = p; p <= 0 {
			at++
		}
	}
	s, c := math.Sincos(at * (math.Pi / 2))
	gl, gr := float32(c), float32(s)
	switch {
	case len(in.ch) == 1:
		scaled(l, a, gl)
		scaled(r, a, gr)
	case p <= 0:
		copy(l, a)
		addScaled(l, in.ch[1], gl)
		scaled(r, in.ch[1], gr)
	default:
		copy(r, in.ch[1])
		addScaled(r, a, gr)
		scaled(l, a, gl)
	}
}

type merger struct{}
type splitter struct{}

// Merger is a ChannelMergerNode.
func (g *Graph) Merger(inputs int) *Node {
	n := g.node(merger{}, inputs, inputs)
	n.count, n.mode = 1, Explicit
	n.disable()
	return n
}

func (merger) process(n *Node) {
	for i, c := range n.out[0].bus.ch {
		if len(n.in[i].live) > 0 {
			copy(c, n.in[i].signal().ch[0])
		} else {
			clear(c)
		}
	}
}

// Splitter is a ChannelSplitterNode.
func (g *Graph) Splitter(outputs int) *Node {
	ones := make([]int, outputs)
	for i := range ones {
		ones[i] = 1
	}
	n := g.node(splitter{}, 1, ones...)
	n.count, n.mode, n.discrete = outputs, Explicit, true
	return n
}

func (splitter) process(n *Node) {
	in := n.in[0].signal()
	for i, o := range n.out {
		if i < len(in.ch) {
			copy(o.bus.ch[0], in.ch[i])
		} else {
			o.bus.wipe()
		}
	}
}

// Delay is a DelayNode.
type Delay struct {
	Time  *Param
	most  float64
	rate  float64
	lines [][]float32
	at    int
}

func (g *Graph) Delay(most float64, time float32) (*Node, *Delay) {
	k := &Delay{Time: g.param(clamp32(time, 0, float32(most)), 0, float32(most)), most: most, rate: g.rate}
	k.lines = k.make(1)
	n := g.node(k, 1, 1)
	n.params = []*Param{k.Time}
	return n, k
}

func (k *Delay) make(channels int) [][]float32 {
	l := make([][]float32, channels)
	for i := range l {
		l[i] = make([]float32, quantum+int(toFrame(k.most, k.rate)))
	}
	return l
}

func (k *Delay) tail() (float64, float64) { return k.most, 0 }

func (k *Delay) size(n *Node, in int) int {
	if in != len(k.lines) {
		l := k.make(in)
		mix(l, k.lines, !n.discrete)
		k.lines = l
	}
	return in
}

func put(ring []float32, at int, b []float32) {
	n := copy(ring[at:], b)
	copy(ring, b[n:])
}

func (k *Delay) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	if len(in.ch) != len(k.lines) || len(out.ch) != len(k.lines) {
		out.wipe()
		return
	}
	size, rate := len(k.lines[0]), float32(k.rate)
	for c, ring := range k.lines {
		d := out.ch[c]
		if !k.Time.coarse {
			times := k.Time.values()
			put(ring, k.at, in.ch[c])
			w := k.at
			for i := range d {
				x := float32(w) + (float32(size) - max(times[i], 0)*rate)
				if x >= float32(size) {
					x -= float32(size)
				}
				r := int(x)
				if r >= size {
					r -= size
				}
				r2 := r + 1
				if r2 >= size {
					r2 -= size
				}
				d[i] = ring[r] + float32((x-float32(r))*(ring[r2]-ring[r]))
				if w++; w >= size {
					w = 0
				}
			}
			continue
		}
		t := float64(k.Time.final()) * float64(rate) / float64(rate)
		x := float64(k.at+size) - min(max(t, 0), k.most)*float64(rate)
		if x >= float64(size) {
			x -= float64(size)
		}
		r := int(x)
		f := float32(x - float64(r))
		put(ring, k.at, in.ch[c])
		for i := range d {
			if r >= size {
				r -= size
			}
			a := ring[r]
			r++
			if f != 0 {
				b := ring[0]
				if r < size {
					b = ring[r]
				}
				a += float32(f * (b - a))
			}
			d[i] = a
		}
	}
	k.at = (k.at + quantum) % size
}

// The kinds of a BiquadFilterNode.
const (
	Lowpass = iota
	Highpass
	Bandpass
	Lowshelf
	Highshelf
	Peaking
	Notch
	Allpass
)

type coefs struct{ b0, b1, b2, a1, a2 float64 }

// Biquad is a BiquadFilterNode.
type Biquad struct {
	Frequency, Detune, Q, Gain *Param

	kind  int
	rate  float64
	state [][4]float64
	fresh bool
	last  [4]float32
	c     []coefs
	lasts float64
}

func (g *Graph) Biquad(kind int, frequency, detune, q, gain float32) (*Node, *Biquad) {
	top, cents := float32(g.rate)/2, 1200*float32(math.Log2(float64(float32(farthest))))
	loud := 40 * float32(math.Log10(float64(float32(farthest))))
	k := &Biquad{kind: kind, rate: g.rate, fresh: true, state: make([][4]float64, 1),
		Frequency: g.param(clamp32(frequency, 0, top), 0, top), Detune: g.param(clamp32(detune, -cents, cents), -cents, cents),
		Q: g.param(q, -farthest, farthest), Gain: g.param(clamp32(gain, -farthest, loud), -farthest, loud)}
	n := g.node(k, 1, 1)
	n.params = []*Param{k.Frequency, k.Q, k.Gain, k.Detune}
	return n, k
}

// SetKind changes the kind of filter.
func (k *Biquad) SetKind(kind int) {
	if kind != k.kind {
		k.kind, k.fresh = kind, true
		clear(k.state)
	}
}

func (k *Biquad) size(_ *Node, in int) int {
	if in != len(k.state) {
		k.state, k.fresh = make([][4]float64, in), true
	}
	return in
}

func (k *Biquad) tail() (float64, float64) { return k.lasts, 0 }

func pow10(v float64) float64 { return float64(float32(math.Exp(float64(float32(v * math.Ln10))))) }

func biquadOf(kind int, f, q, gain float64) coefs {
	even := func(v float64) coefs { return coefs{b0: v} }
	norm := func(b0, b1, b2, a0, a1, a2 float64) coefs {
		i := 1 / a0
		return coefs{b0 * i, b1 * i, b2 * i, a1 * i, a2 * i}
	}
	if kind == Bandpass {
		f = max(0, f)
	} else {
		f = min(max(f, 0), 1)
	}
	if f != f {
		f = 0
	}
	if kind > Highpass {
		q = max(0, q)
	}
	s, c := math.Sincos(math.Pi * f)
	in := f > 0 && f < 1
	switch kind {
	case Lowpass, Highpass:
		if !in {
			if (kind == Lowpass) == (f == 1) {
				return even(1)
			}
			return even(0)
		}
		alpha := s / (2 * pow10(q/20))
		if kind == Lowpass {
			b := (1 - c) / 2
			return norm(b, 2*b, b, 1+alpha, -2*c, 1-alpha)
		}
		b := (1 + c) / 2
		return norm(b, -2*b, b, 1+alpha, -2*c, 1-alpha)
	case Lowshelf, Highshelf:
		a := pow10(gain / 40)
		if !in {
			if (kind == Lowshelf) == (f == 1) {
				return even(a * a)
			}
			return even(1)
		}
		alpha := 0.5 * s * math.Sqrt(2)
		k2 := 2 * math.Sqrt(a) * alpha
		p, m := a+1, a-1
		if kind == Lowshelf {
			return norm(a*(p-m*c+k2), 2*a*(m-p*c), a*(p-m*c-k2), p+m*c+k2, -2*(m+p*c), p+m*c-k2)
		}
		return norm(a*(p+m*c+k2), -2*a*(m+p*c), a*(p+m*c-k2), p-m*c+k2, 2*(m-p*c), p-m*c-k2)
	}
	if !in {
		if kind == Bandpass {
			return even(0)
		}
		return even(1)
	}
	alpha := s / (2 * q)
	switch kind {
	case Peaking:
		a := pow10(gain / 40)
		if q <= 0 {
			return even(a * a)
		}
		return norm(1+alpha*a, -2*c, 1-alpha*a, 1+alpha/a, -2*c, 1-alpha/a)
	case Notch:
		if q <= 0 {
			return even(0)
		}
		return norm(1, -2*c, 1, 1+alpha, -2*c, 1-alpha)
	case Allpass:
		if q <= 0 {
			return even(-1)
		}
		return norm(1-alpha, -2*c, 1+alpha, 1+alpha, -2*c, 1-alpha)
	}
	if q <= 0 {
		return even(1)
	}
	return norm(alpha, 0, -alpha, 1+alpha, -2*c, 1-alpha)
}

func (k *Biquad) coefs(v [4]float32) coefs {
	f := float64(v[0]) / (0.5 * k.rate)
	if v[3] != 0 {
		f *= float64(exp2(v[3] / 1200))
	}
	return biquadOf(k.kind, f, float64(v[1]), float64(v[2]))
}

func (k *Biquad) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	if len(in.ch) != len(k.state) || len(out.ch) != len(k.state) {
		out.wipe()
		return
	}
	ps := n.params
	accurate, fine := false, false
	for _, p := range ps {
		accurate = p.accurate() || accurate
		fine = fine || !p.coarse
	}
	var v [4]float32
	if accurate && fine {
		var all [4][]float32
		same := true
		for i, p := range ps {
			all[i] = p.values()
			for _, x := range all[i] {
				same = same && x == all[i][0]
			}
		}
		count := quantum
		if same {
			count = 1
		}
		k.c = k.c[:0]
		for i := range count {
			for j := range v {
				v[j] = all[j][i]
			}
			k.c = append(k.c, k.coefs(v))
		}
		k.lasts = k.c[count-1].tail(30*k.rate) / k.rate
	} else {
		for i, p := range ps {
			v[i] = p.final()
		}
		if accurate || k.fresh || v != k.last {
			k.c = append(k.c[:0], k.coefs(v))
			k.lasts = k.c[0].tail(30*k.rate) / k.rate
		}
		k.last = v
		k.fresh = k.fresh && accurate
	}
	k.lasts = min(max(k.lasts, 0), 30)
	for ch, s := range in.ch {
		d, st := out.ch[ch], k.state[ch]
		x1, x2, y1, y2 := st[0], st[1], st[2], st[3]
		c := k.c[0]
		for i, x := range s {
			if len(k.c) > 1 {
				c = k.c[i]
			}
			y := float32(c.b0*float64(x) + c.b1*x1 + c.b2*x2 - c.a1*y1 - c.a2*y2)
			d[i] = y
			x2, x1 = x1, float64(x)
			y2, y1 = y1, float64(y)
		}
		k.state[ch] = [4]float64{tiny(x1), tiny(x2), tiny(y1), tiny(y2)}
	}
}

// tiny makes a denormal zero.
func tiny(v float64) float64 {
	if math.Abs(float64(float32(v))) < 1.17549435e-38 {
		return 0
	}
	return v
}

// tail is how many samples a filter takes to fall silent.
func (c coefs) tail(most float64) float64 {
	const quiet = 1 / 32768.0
	if s := c.b0 + c.b1 + c.b2 + c.a1 + c.a2; math.IsNaN(s) || math.IsInf(s, 0) {
		return 0
	}
	d := c.a1*c.a1 - 4*c.a2
	at := func(r complex128) complex128 {
		return complex(c.b0, 0)*r*r + complex(c.b1, 0)*r + complex(c.b2, 0)
	}
	switch {
	case d > 0:
		p, m := (-c.a1+math.Sqrt(d))/2, (-c.a1-math.Sqrt(d))/2
		r1 := p
		if math.Abs(p) < math.Abs(m) {
			r1 = m
		}
		r2 := c.a2 / r1
		c1, c2 := real(at(complex(r1, 0)))/(r2-r1), real(at(complex(r2, 0)))/(r2-r1)
		return max(1+math.Log(quiet/(math.Abs(c1)+math.Abs(c2)))/math.Log(math.Abs(r1)), 0)
	case d < 0:
		r1 := complex(-c.a1/2, math.Sqrt(-d)/2)
		r2, r := cmplx.Conj(r1), cmplx.Abs(r1)
		if r == 1 {
			return most
		}
		c1, c2 := cmplx.Abs(at(r1)/(r2-r1)), cmplx.Abs(at(r2)/(r2-r1))
		if c1 == 0 && c2 == 0 {
			return 0
		}
		return 1 + math.Log(quiet/(c1+c2))/math.Log(r)
	}
	r := -c.a1 / 2
	if r == 0 {
		return 2
	}
	if math.Abs(r) >= 1 {
		return math.Inf(1)
	}
	c1, c2 := (c.b0*r*r+c.b1*r+c.b2)/(r*r), c.b1*r+2*c.b2
	if c1 == 0 && c2 == 0 {
		return 0
	}
	left := func(n float64) float64 {
		return (n-2)*math.Log(math.Abs(r)) + math.Log(math.Abs(c1*(n+1)*r*r+c2)) - math.Log(quiet)
	}
	l := math.Log(math.Abs(r))
	low, high := min(max(-(1+l)/l, 1), most-1), most
	fl, fh := left(low), left(high)
	if fl <= 0 {
		return 0
	}
	if fh >= 0 {
		return high
	}
	side, root := 0, 0.0
	for range 10 {
		root = (fl*high - fh*low) / (fl - fh)
		if math.Abs(high-low) < 0.5*math.Abs(high+low) {
			break
		}
		fr := left(root)
		if fr*fh > 0 {
			high, fh, side = root, fr, -1
		} else if fl*fr > 0 {
			low, fl = root, fr
			if side == 1 {
				fh /= 2
			}
			side = 1
		} else {
			break
		}
	}
	return root
}

// Response gives size and phase of the filter at frequencies.
func (k *Biquad) Response(at, mag, phase []float32) {
	c := k.coefs([4]float32{k.Frequency.value, k.Q.value, k.Gain.value, k.Detune.value})
	respond([]float64{c.b0, c.b1, c.b2}, []float64{1, c.a1, c.a2}, float64(float32(k.rate))/2, at, mag, phase)
}

func respond(num, den []float64, nyquist float64, at, mag, phase []float32) {
	eval := func(c []float64, z complex128) (r complex128) {
		for i := len(c) - 1; i >= 0; i-- {
			r = r*z + complex(c[i], 0)
		}
		return r
	}
	for i, f := range at {
		w := float32(float64(f) / nyquist)
		if !(w >= 0 && w <= 1) {
			mag[i], phase[i] = float32(math.NaN()), float32(math.NaN())
			continue
		}
		s, c := math.Sincos(-math.Pi * float64(w))
		z := complex(c, s)
		r := eval(num, z) / eval(den, z)
		mag[i], phase[i] = float32(cmplx.Abs(r)), float32(math.Atan2(imag(r), real(r)))
	}
}

// IIR is an IIRFilterNode.
type IIR struct {
	b, a  []float64
	rate  float64
	lasts float64
	state []iirState
}

type iirState struct {
	x, y [32]float64
	at   int
}

func (g *Graph) IIR(forward, back []float64) (*Node, *IIR) {
	k := &IIR{rate: g.rate, state: make([]iirState, 1)}
	k.b, k.a = append(k.b, forward...), append(k.a, back...)
	if f := back[0]; f != 1 {
		for i := range k.b {
			k.b[i] /= f
		}
		for i := range k.a {
			k.a[i] /= f
		}
	}
	k.lasts = k.last()
	return g.node(k, 1, 1), k
}

func (k *IIR) size(_ *Node, in int) int {
	if in != len(k.state) {
		k.state = make([]iirState, in)
	}
	return in
}

func (k *IIR) tail() (float64, float64) { return k.lasts, 0 }

// Stable reports whether all poles are inside the unit circle.
func (k *IIR) Stable() bool {
	c, n := append([]float64(nil), k.a...), len(k.a)-1
	for ; n > 0; n-- {
		r := c[n] / c[0]
		if math.Abs(r) >= 1 {
			return false
		}
		next := make([]float64, n)
		f := 1 / ((1 - r) * (1 + r))
		for i := range next {
			next[i] = f * (c[i] - r*c[n-i])
		}
		c = next
	}
	return true
}

func (k *IIR) last() float64 {
	if !k.Stable() {
		return 10
	}
	var st iirState
	var in, out [quantum]float32
	in[0] = 1
	last := 0
	for i := range int(math.Ceil(k.rate * 10 / quantum)) {
		k.run(&st, out[:], in[:])
		in[0] = 0
		if loudest(out[:]) > 1/32768.0 {
			last = i
		}
	}
	return float64(last+1) * quantum / k.rate
}

func (k *IIR) run(st *iirState, to, from []float32) {
	b, a, at := k.b, k.a, st.at
	for i, x := range from {
		y := b[0] * float64(x)
		for j := 1; j < max(len(a), len(b)); j++ {
			m := (at - j) & 31
			if j < len(b) {
				y += b[j] * st.x[m]
			}
			if j < len(a) {
				y -= a[j] * st.y[m]
			}
		}
		st.x[at], st.y[at] = float64(x), y
		at = (at + 1) & 31
		to[i] = float32(y)
	}
	st.at = at
}

func (k *IIR) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	if len(in.ch) != len(k.state) || len(out.ch) != len(k.state) {
		out.wipe()
		return
	}
	for c, s := range in.ch {
		k.run(&k.state[c], out.ch[c], s)
	}
}

// Response gives size and phase of the filter at frequencies.
func (k *IIR) Response(at, mag, phase []float32) {
	respond(k.b, k.a, float64(float32(k.rate))/2, at, mag, phase)
}

// Shaper is a WaveShaperNode.
type Shaper struct {
	curve []float32
	over  int // 1, 2 or 4
	rate  float64
	lasts float64
	ch    []*shaped
}

type shaped struct {
	up, up2     *upsampler
	down, down2 *downsampler
	a           [2 * quantum]float32
	b           [4 * quantum]float32
}

func (g *Graph) Shaper() (*Node, *Shaper) {
	k := &Shaper{over: 1, rate: g.rate, ch: []*shaped{{}}}
	return g.node(k, 1, 1), k
}

// SetCurve sets the curve, or none.
func (k *Shaper) SetCurve(c []float32) {
	k.curve, k.lasts = append([]float32(nil), c...), 0
	if len(c) > 0 {
		x := 0.5 * float64(len(c)-1)
		i := int(x)
		v := float64(c[i])
		if i+1 < len(c) {
			f := x - float64(i)
			v = (1-f)*v + f*float64(c[i+1])
		}
		if v != 0 {
			k.lasts = math.Inf(1)
		}
	}
}

// SetOver sets the oversampling: 1, 2 or 4 times.
func (k *Shaper) SetOver(n int) {
	k.over = n
	for _, c := range k.ch {
		c.reset(n)
	}
}

func (c *shaped) reset(over int) {
	if c.up == nil {
		if over > 1 {
			c.up, c.down = newUp(quantum), newDown(2*quantum)
			c.up2, c.down2 = newUp(2*quantum), newDown(4*quantum)
		}
		return
	}
	if over == 1 {
		c.up.reset()
		c.down.reset()
	}
	if over < 4 {
		c.up2.reset()
		c.down2.reset()
	}
}

func (k *Shaper) size(_ *Node, in int) int {
	if in != len(k.ch) {
		k.ch = nil
		for range in {
			c := new(shaped)
			c.reset(k.over)
			k.ch = append(k.ch, c)
		}
	}
	return in
}

func (k *Shaper) tail() (float64, float64) {
	// the samplers' kernels have 128 points each
	switch k.over {
	case 2:
		return k.lasts, 128 / k.rate
	case 4:
		return k.lasts, 192 / k.rate
	}
	return k.lasts, 0
}

func (k *Shaper) shape(to, from []float32) {
	c := k.curve
	top := len(c) - 1
	by, most := float32(0.5*float64(top)), float32(top)
	for i, x := range from {
		v := (x + 1) * by
		if !(v > 0) {
			v = 0
		}
		v = min(v, most)
		j := int(v)
		a, b := c[min(j, top)], c[min(j+1, top)]
		to[i] = float32((v-float32(j))*(b-a)) + a
	}
}

func (k *Shaper) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	if len(in.ch) != len(k.ch) || len(out.ch) != len(k.ch) {
		out.wipe()
		return
	}
	for i, s := range in.ch {
		c, d := k.ch[i], out.ch[i]
		switch {
		case len(k.curve) == 0:
			copy(d, s)
		case k.over == 1:
			k.shape(d, s)
		case k.over == 2:
			c.up.run(c.a[:], s)
			k.shape(c.a[:], c.a[:])
			c.down.run(d, c.a[:])
		default:
			c.up.run(c.a[:], s)
			c.up2.run(c.b[:], c.a[:])
			k.shape(c.b[:], c.b[:])
			c.down2.run(c.a[:], c.b[:])
			c.down.run(d, c.a[:])
		}
	}
}

func blackman(x float64) float64 {
	return 0.42 - 0.5*math.Cos(2*math.Pi*x) + 0.08*math.Cos(4*math.Pi*x)
}

// fir is a direct convolver, or a fast one for long blocks.
type fir struct {
	d    *direct
	k, f *fft
	last []float32
	out  []float32
}

func newFIR(k []float32, block int, fast bool) *fir {
	if !fast {
		return &fir{d: newDirect(k, block)}
	}
	f := &fir{k: newFFT(2 * block), f: newFFT(2 * block), last: make([]float32, block), out: make([]float32, 2*block)}
	f.k.forward(k)
	return f
}

func (f *fir) run(to, from []float32) {
	if f.d != nil {
		f.d.run(to, from)
		return
	}
	n := len(f.last)
	f.f.forward(from[:n])
	f.f.multiply(f.k)
	f.f.inverse(f.out)
	copy(to[:n], f.out)
	addTo(to[:n], f.last)
	copy(f.last, f.out[n:])
}

func (f *fir) reset() {
	if f.d != nil {
		clear(f.d.hist)
	}
	clear(f.last)
}

type upsampler struct {
	f    *fir
	hist []float32
	odd  []float32
}

func newUp(block int) *upsampler {
	const n = 128
	k := make([]float32, n)
	for i := range k {
		s, w := math.Pi*(float64(i)-n/2+0.5), 1.0
		if s != 0 {
			w = math.Sin(s) / s
		}
		k[i] = float32(w * blackman((float64(i)+0.5)/n))
	}
	return &upsampler{newFIR(k, block, block > n), make([]float32, n/2+block), make([]float32, block)}
}

func (u *upsampler) run(to, from []float32) {
	h := len(u.hist) - len(from)
	copy(u.hist[h:], from)
	u.f.run(u.odd, from)
	for i, v := range u.hist[:len(from)] {
		to[2*i], to[2*i+1] = v, u.odd[i]
	}
	copy(u.hist, u.hist[len(from):])
}

func (u *upsampler) reset() {
	u.f.reset()
	clear(u.hist)
}

type downsampler struct {
	f    *fir
	hist []float32
	odd  []float32
}

func newDown(block int) *downsampler {
	const n = 256
	k := make([]float32, n/2)
	for i := 1; i < n; i += 2 {
		s := 0.5 * math.Pi * float64(i-n/2)
		k[(i-1)/2] = float32(math.Sin(s) / s * 0.5 * blackman(float64(i)/n))
	}
	return &downsampler{newFIR(k, block/2, block > n), make([]float32, n/2+block), make([]float32, block/2)}
}

func (u *downsampler) run(to, from []float32) {
	h := len(u.hist) - len(from)
	copy(u.hist[h:], from)
	for i := range u.odd {
		u.odd[i] = u.hist[h-1+2*i]
	}
	u.f.run(to, u.odd)
	for i := range to[:len(u.odd)] {
		to[i] += 0.5 * u.hist[2*i]
	}
	copy(u.hist, u.hist[len(from):])
}

func (u *downsampler) reset() {
	u.f.reset()
	clear(u.hist)
}
