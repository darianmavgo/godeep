package webaudio

import "math"

// Resampler changes the sample rate of a stream as Chromium's SincResampler
// does when it asks for 512 samples at a time (media/base/sinc_resampler.cc),
// having begun with silence.
type Resampler struct {
	ratio   float64
	kernels []float32
	buf     []float32 // the kernel's size of old samples, then a request
	at      float64
	begun   bool
}

const (
	resampleKernel  = 64
	resampleOffsets = 32
	resampleRequest = 512
)

// NewResampler makes one from a rate to another.
func NewResampler(from, to float64) *Resampler {
	r := &Resampler{ratio: from / to, buf: make([]float32, resampleKernel+resampleRequest)}
	scale := 0.92 * min(1, 1/r.ratio)
	r.kernels = make([]float32, resampleKernel*(resampleOffsets+1))
	for o := range resampleOffsets + 1 {
		sub := float32(o) / resampleOffsets
		for i := range resampleKernel {
			p := float32(math.Pi) * (float32(i-resampleKernel/2) - sub)
			v := scale
			if p != 0 {
				v = math.Sin(scale*float64(p)) / float64(p)
			}
			r.kernels[o*resampleKernel+i] = float32(float64(float32(blackman(float64((float32(i)-sub)/resampleKernel)))) * v)
		}
	}
	return r
}

// Reset forgets what came before.
func (r *Resampler) Reset() {
	clear(r.buf)
	r.at, r.begun = 0, false
}

// Needs is how many samples have to be there so that n can be made.
func (r *Resampler) Needs(n int) int {
	return int(math.Ceil(float64(float32(n)/float32(int(resampleRequest/r.ratio))))) * resampleRequest
}

// Fill makes the samples of to. read gives the next 512 there are.
func (r *Resampler) Fill(to []float32, read func([]float32)) {
	if len(to) == 0 {
		return
	}
	if !r.begun {
		read(r.buf[resampleKernel:])
		r.begun = true
	}
	for n := range to {
		for r.at >= resampleRequest {
			r.at -= resampleRequest
			copy(r.buf, r.buf[resampleRequest:])
			read(r.buf[resampleKernel:])
		}
		i := int(r.at)
		v := (r.at - float64(i)) * resampleOffsets
		o := min(int(v), resampleOffsets-1)
		src := r.buf[i:][:resampleKernel]
		k1, k2 := r.kernels[o*resampleKernel:][:resampleKernel], r.kernels[(o+1)*resampleKernel:][:resampleKernel]
		var a, b float32
		for j, y := range src {
			a += y * k1[j]
			b += y * k2[j]
		}
		f := float32(v - float64(o))
		to[n] = (1-f)*a + f*b
		r.at += r.ratio
	}
}
