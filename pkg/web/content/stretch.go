package content

import "math"

// stretch plays sound faster or slower and keeps its pitch. It is WSOLA
// (waveform similarity overlap-add) as Chromium does it: blocks of 20 ms, each
// overlapping half of the one before, taken from where the sound is at that
// speed, moved by up to 15 ms to the place that goes on most like the last one.
type stretch struct {
	window, hop, places int // of a block, half of it, and how many places are tried
	rise, fade          []float32
	in                  [2][]float32
	tail                [2][]float32 // the second half of the last block, not played yet
	target              int          // in in: what would follow the last block
	pos                 float64      // in in: where the sound is
	begun               bool
}

func newStretch(rate float64) *stretch {
	s := &stretch{hop: int(rate / 100), places: int(rate * 0.03)}
	s.window = 2 * s.hop
	hann := func(n int) []float32 {
		w := make([]float32, n)
		for i := range w {
			w[i] = float32(0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(n))))
		}
		return w
	}
	s.rise, s.fade = hann(s.window), hann(2*s.window)
	return s
}

func (s *stretch) add(left, right []float32) {
	s.in[0], s.in[1] = append(s.in[0], left...), append(s.in[1], right...)
}

// ahead is how much sound is there that wasn't played yet, in samples.
func (s *stretch) ahead() float64 { return float64(len(s.in[0])) - s.pos }

// next is the next 10 ms at that speed, or false if there isn't enough yet.
func (s *stretch) next(speed float64) (left, right []float32, ok bool) {
	from := int(s.pos+0.5) - s.places/2 - (s.window/2 - 1) // of the places
	size := s.places + s.window - 1
	if s.target+s.window > len(s.in[0]) || from+size > len(s.in[0]) {
		return nil, nil, false
	}
	if !s.begun {
		s.begun = true
		for ch := range s.tail {
			s.tail[ch] = append([]float32(nil), s.in[ch][:s.hop]...) // so that the first one is as it is
		}
	}
	at := s.target
	moves := at < from || at+s.window > from+size
	if moves {
		at = s.like(from)
	}
	var out [2][]float32
	for ch := range out {
		block := make([]float32, s.window)
		for i := range block {
			block[i] = s.in[ch][at+i]
			if moves {
				block[i] = block[i]*s.fade[i] + s.in[ch][s.target+i]*s.fade[s.window+i]
			}
		}
		for i, v := range s.tail[ch] {
			s.tail[ch][i] = v*s.rise[s.hop+i] + block[i]*s.rise[i]
		}
		out[ch], s.tail[ch] = s.tail[ch], block[s.hop:]
	}
	s.target = at + s.hop
	s.pos += float64(s.hop) * speed

	// Forget what isn't needed any more.
	old := min(s.target, int(s.pos+0.5)-s.places/2-(s.window/2-1), len(s.in[0]))
	if old > 0 {
		for ch := range s.in {
			s.in[ch] = append(s.in[ch][:0], s.in[ch][old:]...)
		}
		s.target -= old
		s.pos -= float64(old)
	}
	return out[0], out[1], true
}

// rest is what follows without a break when the speed is 1 again.
func (s *stretch) rest() (left, right []float32) {
	if at := s.target; at >= 0 && at < len(s.in[0]) {
		return s.in[0][at:], s.in[1][at:]
	}
	return nil, nil
}

// like is the place among those beginning at from whose block is most like the
// one at target. The places next to the last block's don't count, which would
// buzz.
func (s *stretch) like(from int) int {
	const apart, coarse = 80, 5
	last := s.target - s.hop
	var want [2][]float32
	var wantPower [2]float32
	for ch := range want {
		want[ch] = s.in[ch][s.target : s.target+s.window]
		wantPower[ch] = dot(want[ch], want[ch])
	}
	alike := func(n int) float32 {
		at := from + n
		var sum float32
		for ch := range want {
			b := s.in[ch][at : at+s.window]
			sum += dot(want[ch], b) / float32(math.Sqrt(float64(wantPower[ch]*dot(b, b)+1e-12)))
		}
		return sum
	}
	excluded := func(n int) bool { return from+n >= last-apart && from+n <= last+apart }
	best, bestAt := float32(math.Inf(-1)), max(0, -from)
	try := func(n int) {
		if n < 0 || n >= s.places || from+n < 0 || excluded(n) {
			return
		}
		if a := alike(n); a > best {
			best, bestAt = a, n
		}
	}
	for n := 0; n < s.places; n += coarse {
		try(n)
	}
	for n, end := bestAt-coarse+1, bestAt+coarse; n < end; n++ {
		try(n)
	}
	return from + bestAt
}

func dot(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}
