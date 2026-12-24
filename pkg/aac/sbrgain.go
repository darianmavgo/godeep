package aac

import "math"

// chirps works out how much of the tones is taken out of each noise band
// (4.6.18.6.2).
func (s *sbr) chirps(c *sbrChannel) {
	for i := range s.bands.noise[1:] {
		now, last := c.invert[i], c.lastInvert[i]
		to := [4]float64{0, 0.75, 0.9, 0.98}[now]
		if now+last == 1 {
			to = 0.6
		}
		was := c.chirp[i]
		if to < was {
			to = 0.75*to + 0.25*was
		} else {
			to = 0.90625*to + 0.09375*was
		}
		if to < 0.015625 {
			to = 0
		}
		c.chirp[i] = min(to, 0.99609375)
	}
}

func norm(v complex128) float64 { return real(v)*real(v) + imag(v)*imag(v) }

func conj(v complex128) complex128 { return complex(real(v), -imag(v)) }

// predict gives the two coefficients that foretell band p from the slots
// before (4.6.18.6.2).
func (c *sbrChannel) predict(p int) (a0, a1 complex128) {
	var p01, p02, p12 complex128
	var p11, p22 float64
	for n := 2; n < slots+8; n++ {
		x0, x1, x2 := c.low[n][p], c.low[n-1][p], c.low[n-2][p]
		p01 += x0 * conj(x1)
		p02 += x0 * conj(x2)
		p12 += x1 * conj(x2)
		p11 += norm(x1)
		p22 += norm(x2)
	}
	if d := p22*p11 - norm(p12)/(1+1e-6); d != 0 {
		a1 = (p01*p12 - p02*complex(p11, 0)) / complex(d, 0)
	}
	if p11 != 0 {
		a0 = -(p01 + a1*conj(p12)) / complex(p11, 0)
	}
	if !(norm(a0) < 16 && norm(a1) < 16) {
		return 0, 0
	}
	return a0, a1
}

var limiterGain = [4]float64{0.70795, 1, 1.41254, 1e10}

var smoothing = [5]float64{0.33333333333333, 0.30150283239582, 0.21816949906249, 0.11516383427084, 0.03183050093751}

// adjust copies bands up, and has them be as loud as the envelopes say
// (4.6.18.6 and 4.6.18.7).
func (s *sbr) adjust(c *sbrChannel) {
	b, g := s.bands, &c.grid
	first, count := b.first, b.count
	from, to := 2*g.env[0], 2*g.env[g.envelopes()]
	s.chirps(c)
	at, noiseBand := first, 0
	for _, p := range b.patches {
		for i := 0; i < p.count && at < first+count; i++ {
			for noiseBand+2 < len(b.noise) && at >= b.noise[noiseBand+1] {
				noiseBand++
			}
			w := complex(c.chirp[noiseBand], 0)
			low := p.from + i
			if low >= coreBands {
				break
			}
			var a0, a1 complex128
			if w != 0 {
				a0, a1 = c.predict(low)
				a0, a1 = a0*w, a1*w*w
			}
			for t := from; t < to; t++ {
				c.above[t][at] = c.low[t+2][low] + a0*c.low[t+1][low] + a1*c.low[t][low]
			}
			at++
		}
	}

	if s.fresh {
		c.noiseAt = 0
	}
	fine := b.res[1]
	var energy, floor, now, gain, noise, sine, extra [64]float64
	var tones [64]bool
	ended := c.lastShort // the transient began with this frame
	c.lastShort = g.transient == g.envelopes()
	kept := s.header.smooth && !s.fresh && c.gains[0] != nil && len(c.gains[0]) == count
	for e := 0; e < g.envelopes(); e++ {
		t0, t1 := 2*g.env[e], 2*g.env[e+1]
		abrupt := e == g.transient || e == 0 && ended
		// The levels, for each QMF band.
		borders := b.res[g.fine[e]]
		for i, v := range c.envEnergy[e] {
			for k := borders[i]; k < borders[i+1]; k++ {
				energy[k-first] = v
			}
		}
		q := 0
		for q+2 < len(g.noise) && g.env[e] >= g.noise[q+1] {
			q++
		}
		for i, v := range c.floor[q] {
			for k := b.noise[i]; k < b.noise[i+1]; k++ {
				floor[k-first] = v
			}
		}
		clear(tones[:])
		for i, on := range c.harmonic {
			if m := (fine[i]+fine[i+1])/2 - first; on && (e >= g.transient || c.sines[m]) {
				tones[m] = true
			}
		}
		var tonal [64]bool // bands of the envelope with a tone in them
		for i := range borders[1:] {
			has := false
			for k := borders[i]; k < borders[i+1]; k++ {
				has = has || tones[k-first]
			}
			for k := borders[i]; k < borders[i+1]; k++ {
				tonal[k-first] = has
			}
		}
		// How loud it is as copied.
		for m := 0; m < count; m++ {
			sum := 0.0
			for t := t0; t < t1; t++ {
				sum += norm(c.above[t][first+m])
			}
			now[m] = sum / float64(t1-t0)
		}
		if !s.header.interpolate {
			for i := range borders[1:] {
				sum := 0.0
				for k := borders[i]; k < borders[i+1]; k++ {
					sum += now[k-first]
				}
				for k := borders[i]; k < borders[i+1]; k++ {
					now[k-first] = sum / float64(borders[i+1]-borders[i])
				}
			}
		}
		for m := 0; m < count; m++ {
			part := energy[m] / (1 + floor[m])
			noise[m] = math.Sqrt(part * floor[m])
			sine[m] = 0
			if tones[m] {
				sine[m] = math.Sqrt(part)
			}
			switch {
			case tonal[m]:
				gain[m] = math.Sqrt(part * floor[m] / (1 + now[m]))
			case abrupt:
				gain[m] = math.Sqrt(energy[m] / (1 + now[m]))
			default:
				gain[m] = math.Sqrt(part / (1 + now[m]))
			}
		}
		// No gain is to stand out from those around it.
		for i := range s.limits[1:] {
			lo, hi := s.limits[i]-first, min(s.limits[i+1]-first, count)
			want, have := 1e-12, 1e-12
			for m := lo; m < hi; m++ {
				want += energy[m]
				have += now[m]
			}
			most := min(limiterGain[s.header.gain]*math.Sqrt(want/have), 1e5)
			got := 1e-12
			for m := lo; m < hi; m++ {
				if gain[m] > most {
					noise[m] *= most / gain[m]
					gain[m] = most
				}
				got += now[m]*gain[m]*gain[m] + sine[m]*sine[m]
				if sine[m] == 0 && !abrupt {
					got += noise[m] * noise[m]
				}
			}
			boost := min(math.Sqrt(want/got), 1.584893192)
			for m := lo; m < hi; m++ {
				gain[m] *= boost
				noise[m] *= boost
				sine[m] *= boost
			}
		}
		if !kept { // nothing before it
			for i := range c.gains {
				c.gains[i] = append(c.gains[i][:0], gain[:count]...)
				c.noises[i] = append(c.noises[i][:0], noise[:count]...)
			}
			kept = true
		}
		for t := t0; t < t1; t++ {
			// gains[0] is of the slot before.
			lastG, lastN := c.gains[3], c.noises[3]
			for m := 0; m < count; m++ {
				a, n := gain[m], noise[m]
				if s.header.smooth && !abrupt {
					a, n = a*smoothing[0], n*smoothing[0]
					for i := range c.gains {
						a += c.gains[i][m] * smoothing[i+1]
						n += c.noises[i][m] * smoothing[i+1]
					}
				}
				extra[m] = n
				x := &c.above[t][first+m]
				*x *= complex(a, 0)
			}
			copy(lastG, gain[:count])
			copy(lastN, noise[:count])
			copy(c.gains[1:], c.gains[:3])
			copy(c.noises[1:], c.noises[:3])
			c.gains[0], c.noises[0] = lastG, lastN
			for m := 0; m < count; m++ {
				c.noiseAt = (c.noiseAt + 1) & 511
				x := &c.above[t][first+m]
				if sine[m] != 0 {
					v := sine[m]
					if (first+m)&1 != 0 && c.sineAt&1 != 0 {
						v = -v
					}
					switch c.sineAt {
					case 0:
						*x += complex(v, 0)
					case 1:
						*x += complex(0, v)
					case 2:
						*x -= complex(v, 0)
					case 3:
						*x -= complex(0, v)
					}
				} else if !abrupt {
					*x += complex(extra[m], 0) * sbrNoise[c.noiseAt]
				}
			}
			c.sineAt = (c.sineAt + 1) & 3
		}
	}
	c.sines = tones
}
