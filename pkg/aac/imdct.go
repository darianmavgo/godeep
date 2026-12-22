package aac

import (
	"math"
	"math/cmplx"
)

// transform is the inverse MDCT of m coefficients to 2m samples (4.6.11),
// by way of a DCT-IV and a complex FFT of m/2 points.
type transform struct {
	m      int
	before []complex128 // exp(-i pi (4n+1) / 4m)
	after  []complex128 // exp(-i pi k / m)
	roots  []complex128 // of the FFT
	t, y   []complex128
	dct    []float64
}

func newTransform(m int) *transform {
	t := &transform{m: m, t: make([]complex128, m/2), dct: make([]float64, m)}
	for n := 0; n < m/2; n++ {
		t.before = append(t.before, cmplx.Exp(complex(0, -math.Pi*float64(4*n+1)/float64(4*m))))
		t.after = append(t.after, cmplx.Exp(complex(0, -math.Pi*float64(n)/float64(m))))
		t.roots = append(t.roots, cmplx.Exp(complex(0, -2*math.Pi*float64(n)/float64(m/2))))
	}
	return t
}

// fft transforms x, whose length is a power of two, in place.
func (t *transform) fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		b := n >> 1
		for ; j&b != 0; b >>= 1 {
			j ^= b
		}
		if j ^= b; i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half, step := size/2, n/size
		for at := 0; at < n; at += size {
			for k := 0; k < half; k++ {
				a, b := x[at+k], x[at+k+half]*t.roots[k*step]
				x[at+k], x[at+k+half] = a+b, a-b
			}
		}
	}
}

// inverse fills out (2m samples) from in.
func (t *transform) inverse(in []float64, out []float64) {
	m := t.m
	for n := range t.t {
		t.t[n] = complex(in[2*n], in[m-1-2*n]) * t.before[n]
	}
	t.fft(t.t)
	scale := complex(1/float64(m), 0)
	for k, v := range t.t {
		c := v * t.after[k] * scale
		t.dct[2*k], t.dct[m-1-2*k] = real(c), -imag(c)
	}
	// The DCT-IV continued: odd about m, and negated after 2m.
	for n := 0; n < m/2; n++ {
		out[n] = t.dct[m/2+n]
		out[m/2+n] = -t.dct[m-1-n]
		out[m+n] = -t.dct[m/2-1-n]
		out[m+m/2+n] = -t.dct[n]
	}
}

// Windows' rising halves, sine and Kaiser-Bessel derived.
var windowLong, windowShort = windows(1024, 4), windows(128, 6)

func windows(n int, alpha float64) (w [2][]float64) {
	for i := 0; i < n; i++ {
		w[0] = append(w[0], math.Sin(math.Pi/float64(2*n)*(float64(i)+0.5)))
	}
	bessel := func(x float64) float64 {
		sum, term := 1.0, 1.0
		for k := 1.0; term > sum*1e-17; k++ {
			term *= x / 2 / k * (x / 2 / k)
			sum += term
		}
		return sum
	}
	kaiser, total := make([]float64, n+1), 0.0
	for i := range kaiser {
		x := 2*float64(i)/float64(n) - 1
		kaiser[i] = bessel(math.Pi * alpha * math.Sqrt(1-x*x))
		total += kaiser[i]
	}
	sum := 0.0
	for i := 0; i < n; i++ {
		sum += kaiser[i]
		w[1] = append(w[1], math.Sqrt(sum/total))
	}
	return w
}

// forward is the MDCT of 2m windowed samples to m coefficients, scaled so
// that inverse, windowed and overlapped, gives the samples back.
func (t *transform) forward(in, out []float64) {
	m := t.m
	// Fold to m samples, whose DCT-IV it is.
	d := t.dct
	for n := 0; n < m/2; n++ {
		d[n] = -in[m+m/2-1-n] - in[m+m/2+n]
		d[m/2+n] = in[n] - in[m-1-n]
	}
	for n := range t.t {
		t.t[n] = complex(d[2*n], d[m-1-2*n]) * t.before[n]
	}
	t.fft(t.t)
	for k, v := range t.t {
		c := v * t.after[k] * 2
		out[2*k], out[m-1-2*k] = real(c), -imag(c)
	}
}
