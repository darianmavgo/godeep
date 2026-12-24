package aac

import (
	"math"
	"math/cmplx"
)

// The filter banks of spectral band replication (ISO/IEC 14496-3 4.6.18.4):
// 32 samples at a time become 32 bands, and 64 bands become 64 samples.

const (
	coreBands = 32
	allBands  = 64
	slots     = 2 * frame / allBands // of 64 bands in a frame
)

// qmfWindow is the 640 coefficients: the second half mirrors the first, but
// for two.
var qmfWindow = func() (w [640]float64) {
	copy(w[:], qmfHalf[:])
	for i := 321; i < 640; i++ {
		w[i] = qmfHalf[640-i]
	}
	w[384], w[512] = -w[384], -w[512]
	return w
}()

var qmfTurns = func() (t struct {
	in, inAfter         []complex128
	outBefore, outAfter []complex128
}) {
	turn := func(x float64) complex128 { return cmplx.Exp(complex(0, math.Pi*x)) }
	for n := 0; n < 64; n++ {
		t.in = append(t.in, turn(float64(n)/64))
		t.inAfter = append(t.inAfter, 2*turn(-(float64(n)+0.5)/128))
		t.outBefore = append(t.outBefore, turn(-255*(float64(n)+0.5)/128)/64)
	}
	for n := 0; n < 128; n++ {
		t.outAfter = append(t.outAfter, turn(float64(n)/128))
	}
	return t
}()

var roots64, roots128 = positive(64), positive(128)

// positive has the roots for sums with exp(+2 pi i k n / size).
func positive(size int) *transform {
	t := &transform{}
	for n := 0; n < size/2; n++ {
		t.roots = append(t.roots, cmplx.Exp(complex(0, 2*math.Pi*float64(n)/float64(size))))
	}
	return t
}

// analysis is the first bank, with the samples that it still needs.
type analysis struct{ last [320 - coreBands]float64 }

// slot gives the bands of the next 32 samples.
func (a *analysis) slot(in []float32, out []complex128) {
	// x has the newest sample first.
	var x [320]float64
	copy(x[coreBands:], a.last[:])
	for i, v := range in[:coreBands] {
		x[coreBands-1-i] = float64(v)
	}
	copy(a.last[:], x[:])
	var u [64]complex128
	for n := range u {
		s := 0.0
		for j := n; j < 320; j += 64 {
			s += x[j] * qmfWindow[2*j]
		}
		u[n] = complex(s, 0) * qmfTurns.in[n]
	}
	roots64.fft(u[:])
	for k := range out[:coreBands] {
		out[k] = u[k] * qmfTurns.inAfter[k]
	}
}

// synthesis is the second one.
type synthesis struct {
	v  [1280]float64 // twice around, from at on
	at int
}

func (s *synthesis) slot(in []complex128, out []float32) {
	var x [128]complex128
	for k, v := range in[:allBands] {
		x[k] = v * qmfTurns.outBefore[k]
	}
	roots128.fft(x[:])
	if s.at -= 128; s.at < 0 {
		s.at = 1280 - 128
	}
	for n, v := range x {
		s.v[s.at+n] = real(v)*real(qmfTurns.outAfter[n]) - imag(v)*imag(qmfTurns.outAfter[n])
	}
	for i := range out[:allBands] {
		sum := 0.0
		for j := 0; j < 5; j++ {
			sum += s.v[(s.at+256*j+i)%1280]*qmfWindow[128*j+i] + s.v[(s.at+256*j+192+i)%1280]*qmfWindow[128*j+64+i]
		}
		out[i] = float32(sum)
	}
}
