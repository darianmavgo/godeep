package webaudio

import "math"

// Wave is a PeriodicWave: one period of a tone in tables that leave out, from
// one to the next, the partials that would be too high.
type Wave struct {
	size   int
	lowest float32 // the frequency that the first table is for
	scale  float32
	tables [][]float32
}

// The basic waves.
const (
	Sine = iota
	Square
	Sawtooth
	Triangle
)

func waveSize(rate float64) int {
	switch {
	case rate <= 24000:
		return 2048
	case rate <= 88200:
		return 4096
	}
	return 16384
}

// Wave makes a wave from the parts of its partials.
func (g *Graph) Wave(re, im []float32, plain bool) *Wave {
	size := waveSize(g.rate)
	w := &Wave{size: size, lowest: float32(g.rate) / float32(size), scale: float32(size) / float32(g.rate)}
	ranges := int(math.Round(3 * math.Log2(float64(size))))
	norm := float32(0.5)
	parts := min(len(re), size/2)
	f := newFFT(size)
	for r := range ranges {
		cull := float32(math.Pow(2, float64(-float32(r)*400/1200)))
		n := min(parts, int(cull*float32(size/2))+1)
		clear(f.re)
		clear(f.im)
		for i := 1; i < n; i++ {
			f.re[i] = re[i] * float32(size)
			f.im[i] = im[i] * -float32(size)
		}
		t := make([]float32, size)
		f.inverse(t)
		if !plain && r == 0 {
			if m := loudest(t); m != 0 {
				norm = 1 / m
			}
		}
		scaled(t, t, norm)
		w.tables = append(w.tables, t)
	}
	return w
}

func loudest(b []float32) float32 {
	m := float32(0)
	for _, v := range b {
		m = max(m, abs(v))
	}
	return m
}

func abs(v float32) float32 { return math.Float32frombits(math.Float32bits(v) &^ (1 << 31)) }

// Basic is one of the waves that every oscillator has.
func (g *Graph) Basic(shape int) *Wave {
	if g.waves[shape] == nil {
		n := waveSize(g.rate) / 2
		re, im := make([]float32, n), make([]float32, n)
		for i := 1; i < n; i++ {
			p := 2 / (float32(i) * float32(math.Pi))
			odd := i&1 != 0
			switch {
			case shape == Sine && i == 1:
				im[i] = 1
			case shape == Square && odd:
				im[i] = 2 * p
			case shape == Sawtooth && odd:
				im[i] = p
			case shape == Sawtooth:
				im[i] = -p
			case shape == Triangle && odd:
				im[i] = 2 * float32(p*p)
				if (i-1)>>1&1 != 0 {
					im[i] = -im[i]
				}
			}
		}
		g.waves[shape] = g.Wave(re, im, false)
	}
	return g.waves[shape]
}

// at gives the two tables for a frequency and how much of the lower counts.
func (w *Wave) at(f float32) (low, high []float32, by float32) {
	f = abs(f)
	r := float32(0.5)
	if f > 0 {
		r = f / w.lowest
	}
	cents := float32(math.Log2(float64(r))) * 1200
	top := float32(len(w.tables) - 1)
	pitch := min(max(1+cents/400, 0), top)
	i := int(pitch)
	j := min(i+1, len(w.tables)-1)
	return w.tables[j], w.tables[i], pitch - float32(i)
}

// Oscillator is an OscillatorNode.
type Oscillator struct {
	Schedule
	Frequency, Detune *Param
	Wave              *Wave
	at                float64
	steps, cents      [quantum]float32
}

func (g *Graph) Oscillator(frequency, detune float32, w *Wave) (*Node, *Oscillator) {
	top := float32(g.rate) / 2
	most := 1200 * float32(math.Log2(float64(float32(farthest))))
	k := &Oscillator{Schedule: Schedule{end: -1}, Wave: w,
		Frequency: g.param(clamp32(frequency, -top, top), -top, top), Detune: g.param(clamp32(detune, -most, most), -most, most)}
	return g.node(k, 0, 1), k
}

func exp2(v float32) float32 { return float32(math.Exp2(float64(v))) }

func (k *Oscillator) process(n *Node) {
	b := n.out[0].bus
	from, count, off := k.span(n)
	if count == 0 {
		b.wipe()
		return
	}
	w := k.Wave
	scale, nyquist := w.scale, float32(n.g.rate)/2
	steps, varies := k.steps[:], false
	if k.Frequency.varies() {
		varies = true
		copy(steps, k.Frequency.values())
	} else {
		scale *= k.Frequency.final()
	}
	if k.Detune.varies() {
		for i, v := range k.Detune.values() {
			c := exp2(v * float32(1.0/1200))
			if varies {
				steps[i] *= c
			} else {
				steps[i] = c
			}
		}
		varies = true
	} else {
		scale *= exp2(k.Detune.final() / 1200)
	}
	limit := func(f float32) float32 {
		if f != f {
			return nyquist
		}
		return clamp32(f, -nyquist, nyquist)
	}
	f := float32(0)
	if varies {
		for i, v := range steps {
			steps[i] = limit(v) * scale
		}
	} else {
		f = limit(k.Frequency.final() * exp2(k.Detune.final()/1200))
	}
	at := k.at
	if off > 0 {
		from++
		count--
		at += (1 - off) * float64(f) * float64(w.scale)
	} else if off < 0 {
		at = -off * float64(f) * float64(w.scale)
	}
	out := b.ch[0][from : from+count]
	if varies {
		k.at = w.sweep(out, at, steps)
	} else {
		k.at = w.tone(out, at, f)
	}
}

func (w *Wave) wrap(at float64) float64 {
	return at - math.Floor(at*(1/float64(w.size)))*float64(w.size)
}

func (w *Wave) wrap32(x float32) float32 {
	r := x * (1 / float32(w.size))
	i := int32(r)
	if r < float32(i) {
		i--
	}
	return x - float32(float32(i)*float32(w.size))
}

func blend(low, high []float32, a, b int, f, by float32) float32 {
	h := high[a] + float32(f*(high[b]-high[a]))
	l := low[a] + float32(f*(low[b]-low[a]))
	return h + float32(by*(l-h))
}

func (w *Wave) tone(out []float32, at float64, f float32) float64 {
	low, high, by := w.at(f)
	step := f * w.scale
	mask := w.size - 1
	n := len(out)
	if step < 0.3 {
		for i := range out {
			out[i] = w.fine(at, abs(step), by, low, high)
			at = w.wrap(at + float64(step))
		}
		return at
	}
	v := [4]float32{w.wrap32(float32(at)), w.wrap32(float32(at + float64(step))),
		w.wrap32(float32(at + float64(2*step))), w.wrap32(float32(at + float64(3*step)))}
	k := 0
	for ; k+4 <= n; k += 4 {
		for m := range v {
			a := int(int32(v[m])) & mask
			out[k+m] = blend(low, high, a, (a+1)&mask, v[m]-float32(a), by)
			v[m] = w.wrap32(v[m] + 4*step)
		}
	}
	x := w.wrap(at + float64(float32(k)*step))
	for ; k < n; k++ {
		a := int(x)
		d := float32(x) - float32(a)
		a &= mask
		out[k] = blend(low, high, a, (a+1)&mask, d, by)
		x = w.wrap(x + float64(step))
	}
	return w.wrap(at + float64(float32(n)*step))
}

func (w *Wave) sweep(out []float32, at float64, steps []float32) float64 {
	back := 1 / w.scale
	mask := w.size - 1
	i := 0
	for ; i+4 <= len(out); i += 4 {
		big := true
		for _, s := range steps[i : i+4] {
			big = big && abs(s) >= 0.3
		}
		if !big {
			for m := i; m < i+4; m++ {
				low, high, by := w.at(back * steps[m])
				out[m] = w.fine(at, abs(steps[m]), by, low, high)
				at = w.wrap(at + float64(steps[m]))
			}
			continue
		}
		sum := 0.0
		for m := i; m < i+4; m++ {
			low, high, by := w.at(back * steps[m])
			x := w.wrap(at + sum)
			a := int(x)
			out[m] = blend(low, high, a&mask, (a+1)&mask, float32(x)-float32(a), by)
			sum += float64(steps[m])
		}
		at = w.wrap(at + sum)
	}
	for ; i < len(out); i++ {
		low, high, by := w.at(back * steps[i])
		out[i] = w.fine(at, abs(steps[i]), by, low, high)
		at = w.wrap(at + float64(steps[i]))
	}
	return at
}

// fine interpolates between more points the slower the wave is.
func (w *Wave) fine(at float64, step, by float32, low, high []float32) float32 {
	r, mask := int(at), w.size-1
	var a [5]float64
	from := -2
	pts := a[:]
	switch {
	case step >= 0.3:
		f := float64(float32(at)) - float64(r)
		from, pts = 0, a[:2]
		a[0], a[1] = 1-f, f
	case step >= 0.16:
		t := at - float64(r)
		from, pts = -1, a[:3]
		a[0], a[1], a[2] = 0.5*t*(t-1), 1-t*t, 0.5*t*(t+1)
	default:
		t := at - float64(r)
		t2 := t * t
		a = [5]float64{t * (t2 - 1) * (t - 2) / 24, -t * (t - 1) * (t2 - 4) / 6, (t2 - 1) * (t2 - 4) / 4,
			-t * (t + 1) * (t2 - 4) / 6, t * (t2 - 1) * (t + 2) / 24}
	}
	var l, h float64
	for i, c := range pts {
		j := (r + from + i) & mask
		l += c * float64(low[j])
		h += c * float64(high[j])
	}
	return float32(float64(1-by)*h + float64(by)*l)
}
