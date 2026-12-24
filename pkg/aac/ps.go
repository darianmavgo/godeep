package aac

import (
	"errors"
	"math"
	"math/cmplx"

	"godeep/pkg/h26x"
)

// Parametric stereo (ISO/IEC 14496-3 8.6.4), what HE-AAC v2 adds: the stream
// has one channel, and how the two differ in loudness, likeness and phase for
// each part of the spectrum.

const (
	psLevelFineBand = iota // against the band below
	psLevelFineTime        // against the envelope before
	psLevelBand
	psLevelTime
	psLikeBand
	psLikeTime
	psPhaseBand
	psPhaseTime
	psOverallBand
	psOverallTime
)

var psBooks = booksOf(psBookData)

var errPS = errors.New("aac: the description of the stereo is damaged")

// psValues are the numbers of one envelope, for 34 bands or 20.
type psValues [34]int8

// layout is how the spectrum is divided: in 20 parts, or 34.
type psLayout struct {
	parts, phases  int // how many have levels, and phases
	split          [][]hybridBand
	part           []int // of each band: which part it is in
	allpass, short int   // bands with all the filters, and with a delay of 14
	fraction       []complex128
	links          [][3]complex128
	slope          []float64
	mirrored       [2]int // bands of negative frequencies
}

// hybridBand is a filter that takes a part of a QMF band out, and which of
// the bands it is added to.
type hybridBand struct {
	filter [13]complex128
	to     int
}

func prototype(half [7]float64, bands, q int, half0 float64) (f [13]complex128) {
	for i := range f {
		g := half[min(i, 12-i)]
		turn := -2 * math.Pi * (float64(q) + half0) * float64(i-6) / float64(bands)
		if half0 == 0 { // real
			f[i] = complex(g*math.Cos(turn), 0)
		} else {
			f[i] = complex(g, 0) * cmplx.Exp(complex(0, turn))
		}
	}
	return f
}

var layout20, layout34 = newLayout(false), newLayout(true)

func newLayout(fine bool) *psLayout {
	var l *psLayout
	var center []float64
	half8 := [7]float64{0.00746082949812, 0.02270420949825, 0.04546865930473, 0.07266113929591, 0.09885108575264, 0.11793710567217, 0.125}
	add := func(half [7]float64, bands int, half0 float64, to []int) {
		var b []hybridBand
		for q := 0; q < bands; q++ {
			b = append(b, hybridBand{prototype(half, bands, q, half0), to[q]})
		}
		l.split = append(l.split, b)
	}
	total, off, cutoff := 71, 6.5, 10
	if !fine {
		l = &psLayout{parts: 20, phases: 11, allpass: 30, short: 42, mirrored: [2]int{0, 2}}
		add(half8, 8, 0.5, []int{2, 3, 4, 5, 5, 4, 0, 1})
		half2 := [7]float64{0, 0.01899487526049, 0, -0.07293139167538, 0, 0.30596630545168, 0.5}
		add(half2, 2, 0, []int{7, 6}) // the odd bands are upside down
		add(half2, 2, 0, []int{8, 9})
		center = []float64{-3. / 8, -1. / 8, 1. / 8, 3. / 8, 5. / 8, 7. / 8, 10. / 8, 14. / 8, 18. / 8, 22. / 8}
		l.part = []int{1, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 14}
		for i, n := range []int{3, 4, 5, 12} {
			for range n {
				l.part = append(l.part, 15+i)
			}
		}
	} else {
		l = &psLayout{parts: 34, phases: 17, allpass: 50, short: 62, mirrored: [2]int{9, 14}}
		up := func(from, n int) (to []int) {
			for i := range n {
				to = append(to, from+i)
			}
			return to
		}
		add([7]float64{0.04081179924692, 0.03812810994926, 0.05144908135699, 0.06399831151592, 0.07428313801106, 0.08100347892914, 0.08333333333333}, 12, 0.5, up(0, 12))
		add([7]float64{0.01565675600122, 0.03752716391991, 0.05417891378782, 0.08417044116767, 0.10307344158036, 0.12222452249753, 0.125}, 8, 0.5, up(12, 8))
		for i := range 3 {
			add([7]float64{-0.05908211155639, -0.04871498374946, 0, 0.07778723915851, 0.16486303567403, 0.23279856662996, 0.25}, 4, 0.5, up(20+4*i, 4))
		}
		for _, n := range []float64{2, 6, 10, 14, 18, 22, 26, 30, 34, -10, -6, -2, 51, 57, 15, 21, 27, 33, 39, 45, 54, 66, 78, 42, 102, 66, 78, 90, 102, 114, 126, 90} {
			center = append(center, n/24)
		}
		l.part = []int{0, 1, 2, 3, 4, 5, 6, 6, 7, 2, 1, 0, 10, 10, 4, 5, 6, 7, 8, 9, 10, 11, 12, 9, 14, 11, 12, 13, 14, 15, 16, 13, 16, 17, 18, 19, 20, 21,
			22, 22, 23, 23, 24, 24, 25, 25, 26, 26, 27, 27, 27, 28, 28, 28, 29, 29, 29, 30, 30, 30, 31, 31, 31, 31, 32, 32, 32, 32}
		total, off, cutoff = 91, 26.5, 32
	}
	for len(l.part) < total {
		l.part = append(l.part, l.parts-1)
	}
	for k := 0; k < l.allpass; k++ {
		f := float64(k) - off
		if k < len(center) {
			f = center[k]
		}
		l.fraction = append(l.fraction, cmplx.Exp(complex(0, -math.Pi*0.39*f)))
		var q [3]complex128
		for m, v := range []float64{0.43, 0.75, 0.347} {
			q[m] = cmplx.Exp(complex(0, -math.Pi*v*f))
		}
		l.links = append(l.links, q)
		l.slope = append(l.slope, min(1, max(0, 1-0.05*float64(k-cutoff))))
	}
	return l
}

// psEnvelope is one envelope's description.
type psEnvelope struct {
	end            int // the slot after its last
	level, like    psValues
	phase, overall psValues
}

// parametric is the state of parametric stereo.
type parametric struct {
	ready               bool
	level, like, extra  bool // which descriptions there are
	levelMode, likeMode int
	envelopes           []psEnvelope // of this frame
	last                psEnvelope
	phases              bool

	l      *psLayout
	before [5][6]complex128 // the ends of the QMF bands that are split
	mix    [34][4]complex128
	turned [2][34][2]complex128 // the phases of the last two envelopes

	// The filters that make a second, unlike signal:
	at                int
	delay             [91][32]complex128
	links             [50][3][8]complex128
	peak, power, diff [34]float64
}

// read takes ps_data.
func (p *parametric) read(r *h26x.Bits) error {
	if r.Flag() {
		if p.level = r.Flag(); p.level {
			p.levelMode = int(r.U(3))
		}
		if p.like = r.Flag(); p.like {
			p.likeMode = int(r.U(3))
		}
		p.extra = r.Flag()
		if p.levelMode > 5 || p.likeMode > 5 {
			p.ready = false
			return errPS
		}
		p.ready = true
	}
	uneven, n := r.Flag(), int(r.U(2))
	n = [2][4]int{{0, 1, 2, 4}, {1, 2, 3, 4}}[b2i(uneven)][n]
	envelopes := make([]psEnvelope, n)
	for i := range envelopes {
		if envelopes[i].end = (i + 1) * slots / n; uneven {
			envelopes[i].end = int(r.U(5)) + 1
		}
		if i > 0 && envelopes[i].end <= envelopes[i-1].end {
			return errPS
		}
	}
	last := &p.last
	// values reads numbers for each envelope, against others.
	values := func(count, band, time, turn int, most int, of func(*psEnvelope) *psValues) error {
		before := of(last)
		for i := range envelopes {
			to := of(&envelopes[i])
			if r.Flag() {
				for b := range count {
					to[b] = before[b] + int8(walk(r, psBooks[time])+psBookData[time].offset)
				}
			} else {
				at := 0
				for b := range count {
					at += walk(r, psBooks[band]) + psBookData[band].offset
					to[b] = int8(at)
				}
			}
			for b := range count {
				if turn > 0 {
					to[b] &= int8(turn - 1)
				} else if v := int(to[b]); v > most || v < -most || v < 0 && band == psLikeBand {
					return errPS
				}
			}
			before = to
		}
		return nil
	}
	if !p.ready {
		return errPS
	}
	counts := [3]int{10, 20, 34}
	if p.level {
		band, time, most := psLevelBand, psLevelTime, 7
		if p.levelMode > 2 {
			band, time, most = psLevelFineBand, psLevelFineTime, 15
		}
		if err := values(counts[p.levelMode%3], band, time, 0, most, func(e *psEnvelope) *psValues { return &e.level }); err != nil {
			return err
		}
	}
	if p.like {
		if err := values(counts[p.likeMode%3], psLikeBand, psLikeTime, 0, 7, func(e *psEnvelope) *psValues { return &e.like }); err != nil {
			return err
		}
	}
	p.phases = false
	if p.extra {
		size := int(r.U(4))
		if size == 15 {
			size += int(r.U(8))
		}
		to := r.Pos + 8*size
		if to-r.Pos > 7 && r.U(2) == 0 && r.Flag() {
			p.phases = true
			count := [3]int{5, 11, 17}[p.levelMode%3]
			for i := range envelopes { // the two take turns
				one := envelopes
				envelopes = one[i : i+1]
				err := values(count, psPhaseBand, psPhaseTime, 8, 0, func(e *psEnvelope) *psValues { return &e.phase })
				if err == nil {
					err = values(count, psOverallBand, psOverallTime, 8, 0, func(e *psEnvelope) *psValues { return &e.overall })
				}
				envelopes = one
				if err != nil {
					return err
				}
				last = &envelopes[i]
			}
		}
		r.Pos = to
	}
	if r.Over {
		return errShort
	}
	if n == 0 { // as before
		envelopes = []psEnvelope{p.last}
		envelopes[0].end = slots
	}
	if e := envelopes[len(envelopes)-1]; e.end < slots {
		e.end = slots
		envelopes = append(envelopes, e)
	}
	p.envelopes = envelopes
	p.last = envelopes[len(envelopes)-1]
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// spread34 is which of 20 parts each of 34 comes from, and gather20 the other
// way round: the mean of them.
var (
	spread34 = [34][]int{{0}, {0, 1}, {1}, {2}, {2, 3}, {3}, {4}, {4}, {5}, {5}, {6}, {7}, {8}, {8}, {9}, {9}, {10}, {11}, {12}, {13}, {14}, {14}, {15}, {15}, {16}, {16}, {17}, {17}, {18}, {18}, {18}, {18}, {19}, {19}}
	gather20 = [20][]int{{0, 0, 1}, {1, 2, 2}, {3, 3, 4}, {4, 5, 5}, {6, 7}, {8, 9}, {10}, {11}, {12, 13}, {14, 15}, {16}, {17}, {18}, {19}, {20, 21}, {22, 23}, {24, 25}, {26, 27}, {28, 29, 30, 31}, {32, 33}}
)

// spread has values for the parts of a layout, from those for 10, 20 or 34.
func spread(v psValues, mode int, fine bool) (out psValues) {
	if mode == 0 { // 10
		for b := 19; b >= 0; b-- {
			v[b] = v[b/2]
		}
	}
	if !fine {
		return v
	}
	if mode == 2 {
		return v
	}
	for b, from := range spread34 {
		sum := 0
		for _, i := range from {
			sum += int(v[i])
		}
		out[b] = int8(sum / len(from))
	}
	return out
}

var (
	levelSteps     = [8]float64{0, 2, 4, 7, 10, 14, 18, 25} // dB
	fineLevelSteps = [16]float64{0, 2, 4, 6, 8, 10, 13, 16, 19, 22, 25, 30, 35, 40, 45, 50}
	likeness       = [8]float64{1, 0.937, 0.84118, 0.60092, 0.36764, 0, -0.589, -1}
)

// mixing is how much of the signal and of its unlike twin go left and right
// (8.6.4.6.2): signal to left, signal to right, twin to left, twin to right.
func (p *parametric) mixing(level, like int8) [4]float64 {
	db := 0.0
	steps := levelSteps[:]
	if p.levelMode > 2 {
		steps = fineLevelSteps[:]
	}
	// A step left from finer ones can be too high.
	if level < 0 {
		db = -steps[min(int(-level), len(steps)-1)]
	} else {
		db = steps[min(int(level), len(steps)-1)]
	}
	c, rho := math.Pow(10, db/20), likeness[like]
	if p.likeMode < 3 {
		right := math.Sqrt2 / math.Sqrt(1+c*c)
		left := c * right
		a := math.Acos(rho) / 2
		b := a * (right - left) / math.Sqrt2
		return [4]float64{left * math.Cos(b+a), right * math.Cos(b-a), left * math.Sin(b+a), right * math.Sin(b-a)}
	}
	rho = max(rho, 0.05)
	a := math.Pi / 4
	if c != 1 {
		if a = math.Atan(2*c*rho/(c*c-1)) / 2; a < 0 {
			a += math.Pi / 2
		}
	}
	mu := c + 1/c
	mu = math.Sqrt(max(0, 1+(4*rho*rho-4)/(mu*mu)))
	g := math.Atan(math.Sqrt((1 - mu) / (1 + mu)))
	return [4]float64{math.Sqrt2 * math.Cos(a) * math.Cos(g), math.Sqrt2 * math.Sin(a) * math.Cos(g), -math.Sqrt2 * math.Sin(a) * math.Sin(g), math.Sqrt2 * math.Cos(a) * math.Sin(g)}
}

// apply makes two channels of left. Its last slots are of the next frame,
// and only good for the lowest bands. From band top on there is no sound. It
// reports whether it could.
func (p *parametric) apply(left, right *[slots + 6][allBands]complex128, top int) bool {
	if !p.ready {
		return false
	}
	envelopes := p.envelopes
	if envelopes == nil {
		e := p.last
		e.end = slots
		envelopes = []psEnvelope{e}
	}
	p.envelopes = nil
	fine := p.level && p.levelMode%3 == 2 || p.like && p.likeMode%3 == 2
	l := layout20
	if fine {
		l = layout34
	}
	if p.l != l {
		mix := p.mix
		if p.l == nil {
			for b := range mix { // one channel in both
				mix[b] = [4]complex128{1, 1, 0, 0}
			}
		}
		*p = parametric{ready: true, level: p.level, like: p.like, extra: p.extra, levelMode: p.levelMode, likeMode: p.likeMode, last: p.last, phases: p.phases, l: l, before: p.before}
		for b := range l.parts {
			from := gather20[min(b, 19)][:]
			if fine {
				from = spread34[b][:]
			}
			for _, i := range from {
				for n, v := range mix[i] {
					p.mix[b][n] += v / complex(float64(len(from)), 0)
				}
			}
		}
	}

	bands := len(l.part)
	for k := top + bands - allBands; k < bands; k++ { // nor any more of what there was
		if p.delay[k] = [32]complex128{}; k < l.allpass {
			p.links[k] = [3][8]complex128{}
		}
	}
	first := bands - (allBands - len(l.split)) // that is a whole QMF band
	var s [slots][91]complex128
	for q, filters := range l.split {
		var x [slots + 12]complex128
		copy(x[:6], p.before[q][:])
		for t := range left {
			x[6+t] = left[t][q]
		}
		copy(p.before[q][:], x[slots:])
		for _, f := range filters {
			for t := range s {
				v := complex(0, 0)
				for i, c := range f.filter {
					v += x[t+i] * c
				}
				s[t][f.to] += v
			}
		}
	}
	for t := range s {
		copy(s[t][first:bands], left[t][len(l.split):])
	}

	e, from := 0, 0
	var mix, step [34][4]complex128
	begin := func() {
		levels := spread(envelopes[e].level, p.levelMode%3, fine)
		likes := spread(envelopes[e].like, p.likeMode%3, fine)
		for b := range l.parts {
			var level, like int8
			if p.level {
				level = levels[b]
			}
			if p.like {
				like = likes[b]
			}
			h := p.mixing(level, like)
			to := [4]complex128{complex(h[0], 0), complex(h[1], 0), complex(h[2], 0), complex(h[3], 0)}
			if p.phases && b < l.phases {
				turn := func(v int8, n int) complex128 {
					now := cmplx.Exp(complex(0, math.Pi/4*float64(v)))
					sum := now + 0.5*p.turned[0][b][n] + 0.25*p.turned[1][b][n]
					p.turned[1][b][n], p.turned[0][b][n] = p.turned[0][b][n], now
					if a := cmplx.Abs(sum); a > 0 {
						return sum / complex(a, 0)
					}
					return 1
				}
				between := turn(spread(envelopes[e].phase, p.levelMode%3, fine)[b], 0)
				both := turn(spread(envelopes[e].overall, p.levelMode%3, fine)[b], 1)
				other := both * conj(between)
				to[0], to[1], to[2], to[3] = to[0]*both, to[1]*other, to[2]*both, to[3]*other
			}
			mix[b] = p.mix[b]
			for i := range to {
				step[b][i] = (to[i] - mix[b][i]) / complex(float64(envelopes[e].end-from), 0)
			}
			p.mix[b] = to
		}
	}
	begin()
	for t := range s {
		if t == envelopes[e].end {
			e, from = e+1, t
			begin()
		}
		// Sudden sounds are kept out of the twin (8.6.4.5.2).
		var power, quiet [34]float64
		for k := range bands {
			power[l.part[k]] += norm(s[t][k])
		}
		for b := range l.parts {
			p.peak[b] = max(0.76592833836465*p.peak[b], power[b])
			p.power[b] += 0.25 * (power[b] - p.power[b])
			p.diff[b] += 0.25 * (p.peak[b] - power[b] - p.diff[b])
			quiet[b] = 1
			if d := 1.5 * p.diff[b]; d > p.power[b] {
				quiet[b] = p.power[b] / d
			}
			for i := range mix[b] {
				mix[b][i] += step[b][i]
			}
		}
		p.at = (p.at + 1) & 31
		var a, z [91]complex128
		for k := range bands {
			x := s[t][k]
			p.delay[k][p.at] = x
			var d complex128
			switch {
			case k < l.allpass:
				d = p.delay[k][(p.at-2)&31] * l.fraction[k]
				for m, g := range [3]float64{0.65143905753106, 0.56471812200776, 0.48954165955695} {
					ring, c := &p.links[k][m], complex(g*l.slope[k], 0)
					y := ring[(p.at-3-m)&7]*l.links[k][m] - c*d
					ring[p.at&7] = d + c*y
					d = y
				}
			case k < l.short:
				d = p.delay[k][(p.at-14)&31]
			default:
				d = p.delay[k][(p.at-1)&31]
			}
			b := l.part[k]
			d *= complex(quiet[b], 0)
			h := &mix[b]
			// Chrome's decoder turns these bands the other way only at an
			// envelope's start; the standard has them so throughout.
			if k >= l.mirrored[0] && k < l.mirrored[1] {
				a[k] = x*conj(h[0]) + d*conj(h[2])
				z[k] = x*conj(h[1]) + d*conj(h[3])
			} else {
				a[k] = x*h[0] + d*h[2]
				z[k] = x*h[1] + d*h[3]
			}
		}
		at := 0
		for q, filters := range l.split {
			n := len(filters)
			if n == 8 && !fine {
				n = 6
			}
			left[t][q], right[t][q] = 0, 0
			for range n {
				left[t][q] += a[at]
				right[t][q] += z[at]
				at++
			}
		}
		copy(left[t][len(l.split):], a[first:bands])
		copy(right[t][len(l.split):], z[first:bands])
	}
	return true
}
