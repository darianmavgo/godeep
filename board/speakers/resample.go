package speakers

import "math"

// Of media/base/sinc_resampler.cc: the size of the kernel, and how many places
// between two samples it is worked out for.
const (
	kernelSize    = 32
	kernelOffsets = 32
)

// resampler gives the sound of next, which has Rate samples a second, at
// another rate, as Chromium's SincResampler: a sinc under a Blackman window,
// with a straight line between two offsets.
type resampler struct {
	next   func() (l, r float64, ok bool)
	step   float64 // input samples for each output sample
	place  float64 // of the output sample, after the kernel's middle
	kernel [][kernelSize]float64
	l, r   [2 * kernelSize]float64 // the last kernelSize samples, twice
	at     int                     // the oldest
	begun  bool
}

func newResampler(rate int, next func() (l, r float64, ok bool)) *resampler {
	s := &resampler{next: next, step: float64(Rate) / float64(rate)}
	if rate == Rate {
		return s
	}
	cut := 0.9 * min(1, 1/s.step)
	s.kernel = make([][kernelSize]float64, kernelOffsets+1)
	for o := range s.kernel {
		sum := 0.0
		for i := range kernelSize {
			x := float64(i-kernelSize/2+1) - float64(o)/kernelOffsets // from the output sample
			w := (x + kernelSize/2) / kernelSize
			v := 0.42 - 0.5*math.Cos(2*math.Pi*w) + 0.08*math.Cos(4*math.Pi*w)
			if x == 0 {
				v *= cut
			} else {
				v *= math.Sin(math.Pi*cut*x) / (math.Pi * x)
			}
			s.kernel[o][i] = v
			sum += v
		}
		for i := range s.kernel[o] {
			s.kernel[o][i] /= sum
		}
	}
	return s
}

func (s *resampler) push() bool {
	l, r, ok := s.next()
	l, r = limit(l), limit(r) // one bad number would stay in the kernel
	s.l[s.at], s.l[s.at+kernelSize] = l, l
	s.r[s.at], s.r[s.at+kernelSize] = r, r
	s.at = (s.at + 1) % kernelSize
	return ok
}

// sample is the next one for the device.
func (s *resampler) sample() (l, r float64, ok bool) {
	if s.kernel == nil {
		return s.next()
	}
	if !s.begun { // the first sample goes to the middle
		s.begun = true
		for range kernelSize/2 + 1 {
			if !s.push() {
				return 0, 0, false
			}
		}
	}
	for s.place >= 1 {
		if !s.push() {
			return 0, 0, false
		}
		s.place--
	}
	f := s.place * kernelOffsets
	o := int(f)
	f -= float64(o)
	a, b := &s.kernel[o], &s.kernel[o+1]
	left, right := s.l[s.at:s.at+kernelSize], s.r[s.at:s.at+kernelSize]
	for i := range kernelSize {
		k := a[i] + (b[i]-a[i])*f
		l += left[i] * k
		r += right[i] * k
	}
	s.place += s.step
	return l, r, true
}
