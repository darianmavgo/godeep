package webaudio

import "math"

// Compressor is a DynamicsCompressorNode.
type Compressor struct {
	Threshold, Knee, Ratio, Attack, Release *Param

	// Reduction is by how much the sound is made quieter now, in dB.
	Reduction float32

	rate                           float32
	average, gain, metered         float32
	delay                          [2][1024]float32
	read, write, behind            int
	most, meterK                   float32
	set                            bool
	ratio, slope, linear, db, knee float32
	kneeAt, dbKneeAt, dbKneeY, k   float32
}

func (g *Graph) Compressor(threshold, knee, ratio, attack, release float32) (*Node, *Compressor) {
	p := func(v, low, high float32) *Param {
		q := g.param(clamp32(v, low, high), low, high)
		q.coarse = true
		return q
	}
	k := &Compressor{Threshold: p(threshold, -100, 0), Knee: p(knee, 0, 40), Ratio: p(ratio, 1, 20),
		Attack: p(attack, 0, 1), Release: p(release, 0, 1),
		rate: float32(g.rate), gain: 1, metered: 1, write: 256, behind: 256, most: -1}
	k.meterK = float32(1 - math.Exp(-1/(g.rate*float64(float32(0.325)))))
	n := g.node(k, 1, 2)
	n.mode = ClampedMax
	n.params = []*Param{k.Threshold, k.Knee, k.Ratio, k.Attack, k.Release}
	return n, k
}

func (k *Compressor) tail() (float64, float64) {
	return 5 * float64(float32(0.325)), float64(k.behind) / float64(k.rate)
}

func toLinear(db float32) float32 { return float32(math.Pow(10, float64(0.05*db))) }
func toDB(v float32) float32      { return 20 * float32(math.Log10(float64(v))) }

func (k *Compressor) curve(x, s float32) float32 {
	if x < k.linear {
		return x
	}
	return k.linear + (1-float32(math.Exp(float64(-s*(x-k.linear)))))/s
}

func (k *Compressor) saturate(x, s float32) float32 {
	if x < k.kneeAt {
		return k.curve(x, s)
	}
	return toLinear(k.dbKneeY + float32(k.slope*(toDB(x)-k.dbKneeAt)))
}

func (k *Compressor) shape(db, knee, ratio float32) float32 {
	if k.set && db == k.db && knee == k.knee && ratio == k.ratio {
		return k.k
	}
	k.set, k.db, k.knee, k.ratio = true, db, knee, ratio
	k.linear, k.slope = toLinear(db), 1/ratio
	x := toLinear(db + knee)
	x2, db2 := float32(1), float32(0)
	if !(x < k.linear) {
		x2 = float32(float64(x) * 1.001)
		db2 = toDB(x2)
	}
	low, high, s, slope := float32(0.1), float32(10000), float32(5), float32(1)
	for range 15 {
		if !(x < k.linear) {
			slope = (toDB(k.curve(x2, s)) - toDB(k.curve(x, s))) / (db2 - (db + knee))
		}
		if slope < k.slope {
			high = s
		} else {
			low = s
		}
		s = float32(math.Sqrt(float64(low * high)))
	}
	k.dbKneeAt = db + knee
	k.kneeAt = toLinear(k.dbKneeAt)
	k.dbKneeY = toDB(k.curve(k.kneeAt, s))
	k.k = s
	return s
}

func finite(v, or float32) float32 {
	if v-v != 0 {
		return or
	}
	return v
}

func (k *Compressor) process(n *Node) {
	db, knee, ratio := k.Threshold.final(), k.Knee.final(), k.Ratio.final()
	attack, release := k.Attack.final(), k.Release.final()
	in, out := n.in[0].signal(), n.out[0].bus
	s := k.shape(db, knee, ratio)
	makeup := float32(math.Pow(float64(1/k.saturate(1, s)), float64(float32(0.6))))
	attackFrames := max(0.001, attack) * k.rate
	releaseFrames := k.rate * release
	satFrames := float32(0.0025) * k.rate
	const z1, z2, z3, z4 = float32(0.09), float32(0.16), float32(0.42), float32(0.98)
	a := releaseFrames * (0.9999999999999998*z1 + 1.8432219684323923e-16*z2 - 1.9373394351676423e-16*z3 + 8.824516011816245e-18*z4)
	b := releaseFrames * (-1.5788320352845888*z1 + 2.3305837032074286*z2 - 0.9141194204840429*z3 + 0.1623677525612032*z4)
	c := releaseFrames * (0.5334142869106424*z1 - 1.272736789213631*z2 + 0.9258856042207512*z3 - 0.18656310191776226*z4)
	d := releaseFrames * (0.08783463138207234*z1 - 0.1694162967925622*z2 + 0.08588057951595272*z3 - 0.00429891410546283*z4)
	e := releaseFrames * (-0.042416883008123074*z1 + 0.1115693827987602*z2 - 0.09764676325265872*z3 + 0.028494263462021576*z4)
	if f := min(int(float32(0.006)*k.rate), 1023); f != k.behind {
		k.behind = f
		clear(k.delay[0][:])
		clear(k.delay[1][:])
		k.read, k.write = 0, f
	}
	l, r := in.ch[0], in.ch[0]
	if len(in.ch) > 1 {
		r = in.ch[1]
	}
	const quarter = float32(math.Pi / 2)
	for i := 0; i < quantum; {
		k.average = finite(k.average, 1)
		want := float32(math.Asin(float64(k.average))) / quarter
		releasing := want > k.gain
		diff := float32(1)
		if want == 0 {
			if releasing {
				diff = -1
			}
		} else {
			diff = toDB(k.gain / want)
		}
		var rate float32
		if releasing {
			k.most = -1
			x := 0.25 * (clamp32(finite(diff, -1), -12, 0) + 12)
			x2 := x * x
			x3, x4 := x2*x, x2*x2
			rate = toLinear(5 / (a + float32(b*x) + float32(c*x2) + float32(d*x3) + float32(e*x4)))
		} else {
			diff = finite(diff, 1)
			if k.most == -1 || k.most < diff {
				k.most = diff
			}
			rate = 1 - float32(math.Pow(float64(0.25/max(0.5, k.most)), float64(1/attackFrames)))
		}
		avg, gain := k.average, k.gain
		for range 32 {
			x, y := l[i], r[i]
			k.delay[0][k.write], k.delay[1][k.write] = x, y
			loud := max(0, max(abs(x), abs(y)))
			att := float32(1)
			if loud > 0.0001 {
				att = k.saturate(loud, s) / loud
			} else {
				att = 1
			}
			satRate := toLinear(max(2, -toDB(att))/satFrames) - 1
			by := float32(1)
			if att > avg {
				by = satRate
			}
			avg += float32((att - avg) * by)
			avg = finite(min(1, avg), 1)
			if rate < 1 {
				gain += float32((want - gain) * rate)
			} else {
				gain = min(1, gain*rate)
			}
			warped := float32(math.Sin(float64(quarter * gain)))
			total := makeup * warped
			if m := toDB(warped); m < k.metered {
				k.metered = m
			} else {
				k.metered += float32((m - k.metered) * k.meterK)
			}
			out.ch[0][i], out.ch[1][i] = k.delay[0][k.read]*total, k.delay[1][k.read]*total
			k.read, k.write = (k.read+1)&1023, (k.write+1)&1023
			i++
		}
		k.average, k.gain = float32(tiny(float64(avg))), float32(tiny(float64(gain)))
	}
	k.Reduction = k.metered
}

// Analyser is an AnalyserNode.
type Analyser struct {
	Size      int
	Low, High float64
	Smooth    float64

	rate  float64
	ring  []float32
	at    int
	f     *fft
	mag   []float32
	when  float64
	down  *bus
	first bool
}

func (g *Graph) Analyser(size int, low, high, smooth float64) (*Node, *Analyser) {
	k := &Analyser{Low: low, High: high, Smooth: smooth, rate: g.rate, ring: make([]float32, 65536), when: -1, down: newBus(1)}
	k.SetSize(size)
	return g.node(k, 1, 1), k
}

// SetSize sets fftSize.
func (k *Analyser) SetSize(n int) {
	if n != k.Size {
		k.Size, k.f, k.mag = n, newFFT(n), make([]float32, n/2)
	}
}

func (k *Analyser) size(_ *Node, in int) int { return in }

func (k *Analyser) tail() (float64, float64) { return 32768 / k.rate, 0 }

func (k *Analyser) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	k.down.clear()
	k.down.add(in, true)
	put(k.ring, k.at, k.down.ch[0])
	k.at = (k.at + quantum) % len(k.ring)
	if len(in.ch) != len(out.ch) || in.silent {
		out.wipe()
		return
	}
	for c, s := range in.ch {
		copy(out.ch[c], s)
	}
}

// Wave gives the last samples.
func (k *Analyser) Wave(b []float32) {
	for i := range b[:min(len(b), k.Size)] {
		b[i] = k.ring[(k.at-k.Size+i)&65535]
	}
}

// WaveBytes is Wave with 128 for silence.
func (k *Analyser) WaveBytes(b []byte) {
	for i := range b[:min(len(b), k.Size)] {
		b[i] = byte(min(max(float64(128*(k.ring[(k.at-k.Size+i)&65535]+1)), 0), 255))
	}
}

func (k *Analyser) analyse(now float64) {
	if now <= k.when {
		return
	}
	k.when = now
	b := make([]float32, k.Size)
	k.Wave(b)
	for i := range b {
		b[i] *= float32(blackman(float64(i) / float64(k.Size)))
	}
	k.f.forward(b)
	k.f.im[0] = 0
	s := min(max(k.Smooth, 0), 1)
	for i, m := range k.mag {
		v := math.Hypot(float64(k.f.re[i]), float64(k.f.im[i])) / float64(k.Size)
		k.mag[i] = finite(float32(s*float64(m)+(1-s)*v), 0)
	}
}

// Spectrum gives the loudness of each frequency in dB.
func (k *Analyser) Spectrum(now float64, b []float32) {
	k.analyse(now)
	for i := range b[:min(len(b), len(k.mag))] {
		b[i] = toDB(k.mag[i])
	}
}

// SpectrumBytes is Spectrum from Low to High.
func (k *Analyser) SpectrumBytes(now float64, b []byte) {
	k.analyse(now)
	by := 1.0
	if k.High != k.Low {
		by = 1 / (k.High - k.Low)
	}
	for i := range b[:min(len(b), len(k.mag))] {
		b[i] = byte(min(max(255*(float64(toDB(k.mag[i]))-k.Low)*by, 0), 255))
	}
}
