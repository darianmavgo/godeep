// Package fmath has the functions of JavaScript's Math object, rounded
// correctly: the result is the double nearest to the true value, as in the
// C library that Chromium's V8 uses. Package math is often off by one in the
// last digit, which scripts can see.
//
// Each function works with about 90 bits, in pairs of doubles, and rounds
// once. A true value would have to be within 2^-30 of a unit in the last
// place of the middle between two doubles for that to go wrong.
package fmath

import (
	"math"
	"math/big"
	"sync"
)

//go:generate sh -c "go run ./gen | gofmt > tables.go"

// dd is the sum of two doubles, the second below half a unit of the first.
type dd struct{ hi, lo float64 }

// sum2 is a+b exactly.
func sum2(a, b float64) dd {
	s := a + b
	t := s - a
	return dd{s, (a - (s - t)) + (b - t)}
}

// fast2 is a+b exactly if |a| >= |b| or a is 0.
func fast2(a, b float64) dd {
	s := a + b
	return dd{s, b - (s - a)}
}

// mul2 is a*b exactly.
func mul2(a, b float64) dd {
	p := a * b
	return dd{p, math.FMA(a, b, -p)}
}

func (a dd) add(b dd) dd {
	s, t := sum2(a.hi, b.hi), sum2(a.lo, b.lo)
	s = fast2(s.hi, s.lo+t.hi)
	return fast2(s.hi, s.lo+t.lo)
}

func (a dd) mul(b dd) dd {
	p := mul2(a.hi, b.hi)
	return fast2(p.hi, p.lo+(a.hi*b.lo+a.lo*b.hi))
}

func (a dd) times(b float64) dd {
	p := mul2(a.hi, b)
	return fast2(p.hi, p.lo+a.lo*b)
}

// scale multiplies by a power of two.
func (a dd) scale(f float64) dd { return dd{a.hi * f, a.lo * f} }

func (a dd) neg() dd { return dd{-a.hi, -a.lo} }

func (a dd) div(b dd) dd {
	q := a.hi / b.hi
	r := a.add(b.times(-q))
	return fast2(q, (r.hi+r.lo)/b.hi)
}

func (a dd) sqrt() dd {
	s := math.Sqrt(a.hi)
	if s == 0 {
		return dd{}
	}
	r := a.add(mul2(s, s).neg())
	return fast2(s, (r.hi+r.lo)/(2*s))
}

// ldexp rounds a*2^k once.
func (a dd) ldexp(k int) float64 {
	switch {
	case k > 1023:
		return a.hi * 0x1p1023 * math.Ldexp(1, min(k-1023, 1023))
	case k >= -960:
		return a.hi * math.Ldexp(1, k)
	case k < -1100:
		return a.hi * 0x1p-1074 * 0x1p-1074
	}
	if _, e := math.Frexp(a.hi); e+k >= -1021 {
		return a.hi * 0x1p-900 * math.Ldexp(1, k+900)
	}
	// The result is a small multiple of the least double.
	v := math.Ldexp(a.hi, k+1074)
	n := math.RoundToEven(v)
	if d := v - n; d == 0.5 && a.lo > 0 {
		n++
	} else if d == -0.5 && a.lo < 0 {
		n--
	}
	return math.Ldexp(n, -1074)
}

// reduce is x - n*step.
func reduce(x dd, n float64, step *[4]float64) dd {
	p, q := mul2(n, step[0]), mul2(n, step[1])
	r := sum2(x.hi, -p.hi)
	r = r.add(sum2(x.lo, -p.lo))
	r = r.add(q.neg())
	return r.add(dd{-n * step[2], 0})
}

// expm1 returns m and k with exp(x) = (t + m)*2^k, where t is a number
// between 1 and 2. If k is 0 and t is 1, m is precise even for tiny x.
func expParts(x dd) (t, m dd, k int) {
	n := math.RoundToEven(x.hi * (128 / math.Ln2))
	r := x
	if n != 0 {
		r = reduce(x, n, &lnStep)
	}
	// exp(r) - 1 = r + r²/2 + r³/6 + …
	h := r.hi
	high := h * h * h * h * (1./24 + h*(1./120+h*(1./720+h*(1./5040+h/40320))))
	sq := r.mul(r)
	p := sq.scale(0.5).add(sq.mul(r).mul(dd{1. / 6, 0x1.5555555555555p-57}))
	p = r.add(p.add(dd{high, 0}))
	i := int(n)
	t = expTable[i&127]
	if i&127 != 0 {
		p = p.mul(t)
	}
	return t, p, i >> 7
}

// Exp is e to the power x.
func Exp(x float64) float64 {
	switch {
	case x != x || x > 710:
		return x * math.Inf(1)
	case x < -746:
		return 0
	}
	return exp(dd{x, 0})
}

func exp(x dd) float64 {
	t, m, k := expParts(x)
	return t.add(m).ldexp(k)
}

// expm1 is exp(x) - 1 for |x| < 300.
func expm1(x dd) dd {
	t, m, k := expParts(x)
	if k == 0 && t.hi == 1 {
		return m
	}
	return t.add(m).scale(math.Ldexp(1, k)).add(dd{-1, 0})
}

// Expm1 is e to the power x, less one.
func Expm1(x float64) float64 {
	switch {
	case x != x || x == 0 || math.Abs(x) < 0x1p-60:
		return x
	case x > 200:
		return Exp(x)
	case x < -50:
		return -1
	}
	return expm1(dd{x, 0}).hi
}

// log1p is the logarithm of 1+f for a sum between a half and two.
func log1p(f dd) dd {
	y := math.Log1p(f.hi)
	if y == 0 {
		return f
	}
	// One step of Newton's method: log(1+f) = y + log((1+f)/exp(y)).
	m := expm1(dd{y, 0})
	e := f.add(m.neg())
	d := (e.hi + e.lo) / (1 + m.hi)
	return fast2(y, d-d*d/2)
}

// logParts returns m and k with log(x) = m + k ln 2 for x > 0.
func logParts(x float64) (m dd, k int) {
	x, k = math.Frexp(x)
	if x < math.Sqrt2/2 {
		x, k = x*2, k-1
	}
	return log1p(dd{x - 1, 0}), k
}

func logOf(x float64) dd {
	m, k := logParts(x)
	return ln2.times(float64(k)).add(m)
}

// badLog is the logarithm of a number that is not positive and finite.
func badLog(x float64) (float64, bool) {
	switch {
	case x != x || x < 0:
		return math.NaN(), true
	case x == 0:
		return math.Inf(-1), true
	case x > math.MaxFloat64:
		return x, true
	}
	return 0, false
}

// Log is the natural logarithm.
func Log(x float64) float64 {
	if r, ok := badLog(x); ok {
		return r
	}
	return logOf(x).hi
}

// Log2 is the logarithm to base 2.
func Log2(x float64) float64 {
	if r, ok := badLog(x); ok {
		return r
	}
	m, k := logParts(x)
	return dd{float64(k), 0}.add(m.mul(invLn2)).hi
}

// Log10 is the logarithm to base 10.
func Log10(x float64) float64 {
	if r, ok := badLog(x); ok {
		return r
	}
	return logOf(x).mul(invLn10).hi
}

// Log1p is the natural logarithm of 1+x.
func Log1p(x float64) float64 {
	switch {
	case x == 0 || math.Abs(x) < 0x1p-60:
		return x
	case x > 0x1p120:
		return Log(x)
	}
	if r, ok := badLog(1 + x); ok && x <= -1 || x != x {
		return r
	}
	if x > -0.5 && x < 1 {
		return log1p(dd{x, 0}).hi
	}
	s := sum2(1, x)
	_, k := math.Frexp(s.hi)
	s = s.scale(math.Ldexp(1, 1-k)) // between 1 and 2
	if s.hi > math.Sqrt2 {
		s, k = s.scale(0.5), k+1
	}
	return ln2.times(float64(k - 1)).add(log1p(s.add(dd{-1, 0}))).hi
}

var twoPi = sync.OnceValue(func() *big.Float {
	// Machin's formula, with bits enough for the largest double.
	const bits = 1400
	atan := func(n int64) *big.Int {
		p := new(big.Int).Lsh(big.NewInt(1), bits)
		p.Quo(p, big.NewInt(n))
		s := new(big.Int).Set(p)
		sq := big.NewInt(-n * n)
		for k := int64(3); p.Sign() != 0; k += 2 {
			p.Quo(p, sq)
			s.Add(s, new(big.Int).Quo(p, big.NewInt(k)))
		}
		return s
	}
	v := atan(5)
	v.Sub(v.Lsh(v, 2), atan(239))
	f := new(big.Float).SetPrec(bits).SetInt(v)
	return f.SetMantExp(f, 3-bits)
})

// sincos returns the sine and the cosine of a finite x.
func sincos(x dd) (sin, cos dd) {
	if math.Abs(x.hi) > 0x1p26 {
		b := new(big.Float).SetPrec(1400).SetFloat64(x.hi)
		q, _ := new(big.Float).Quo(b, twoPi()).Int(nil)
		b.Sub(b, new(big.Float).SetPrec(1400).Mul(new(big.Float).SetPrec(1400).SetInt(q), twoPi()))
		x.hi, _ = b.Float64()
		x.lo, _ = b.Sub(b, new(big.Float).SetFloat64(x.hi)).Float64()
	}
	n := math.RoundToEven(x.hi * (256 / math.Pi))
	r := x
	if n != 0 {
		r = reduce(x, n, &piStep)
	}
	h, sq := r.hi, r.mul(r)
	q := sq.hi
	s := r.add(sq.mul(r).mul(dd{-1. / 6, -0x1.5555555555555p-57}).add(dd{h * q * q * (1./120 - q*(1./5040-q/362880)), 0}))
	// c is cos(r) - 1.
	c := sq.scale(-0.5).add(sq.mul(sq).mul(dd{1. / 24, 0x1.5555555555555p-59}).add(dd{-q * q * q * (1./720 - q*(1./40320-q/3628800)), 0}))
	i := int(int64(n)) & 511
	quarter := (i + 64) >> 7 & 3
	i -= quarter * 128
	if i > 128 {
		i -= 512
	}
	if i == 0 {
		sin, cos = s, dd{1, 0}.add(c)
	} else {
		t := sinTable[max(i, -i)]
		if i < 0 {
			t[0] = t[0].neg()
		}
		sin = t[0].add(t[1].mul(s).add(t[0].mul(c)))
		cos = t[1].add(t[1].mul(c).add(t[0].mul(s).neg()))
	}
	switch quarter {
	case 1:
		return cos, sin.neg()
	case 2:
		return sin.neg(), cos.neg()
	case 3:
		return cos.neg(), sin
	}
	return sin, cos
}

// quick is the sine of x + quarter turns for x of ordinary size. It works with
// about 60 bits, and reports whether that was enough to round the result.
func quick(x float64, quarter int) (float64, bool) {
	n := math.RoundToEven(x * (256 / math.Pi))
	p := mul2(n, piStep[0])
	r := sum2(x-p.hi, -p.lo-n*piStep[1])
	i := int(int64(n)) + quarter*128
	neg := i&256 != 0
	if i &= 255; i > 128 {
		i = 256 - i
		r.hi, r.lo = -r.hi, -r.lo
	}
	if i < 4 {
		return 0, false // near zero, where more bits are needed
	}
	var s, c dd
	if i <= 64 {
		s, c = sinTable[i][0], sinTable[i][1]
	} else {
		s, c = sinTable[128-i][1], sinTable[128-i][0]
	}
	h := r.hi
	q := h * h
	m := mul2(c.hi, h)
	e := m.lo + s.lo + c.lo*h + c.hi*(r.lo-h*q*(1./6-q*(1./120-q/5040))) - s.hi*q*(0.5-q*(1./24-q*(1./720-q/40320)))
	t := fast2(s.hi, m.hi)
	e += t.lo
	const err = 0x1p-66
	a, b := t.hi+(e-err), t.hi+(e+err)
	if neg {
		a = -a
	}
	return a, a == b || a == -b
}

// Sin is the sine.
func Sin(x float64) float64 {
	if x == 0 || math.Abs(x) < 0x1p-30 {
		return x
	}
	if math.IsInf(x, 0) || x != x {
		return math.NaN()
	}
	if math.Abs(x) < 0x1p20 {
		if r, ok := quick(x, 0); ok {
			return r
		}
	}
	s, _ := sincos(dd{x, 0})
	return s.hi
}

// Cos is the cosine.
func Cos(x float64) float64 {
	if math.IsInf(x, 0) || x != x {
		return math.NaN()
	}
	if math.Abs(x) < 0x1p20 {
		if r, ok := quick(x, 1); ok {
			return r
		}
	}
	_, c := sincos(dd{x, 0})
	return c.hi
}

// Tan is the tangent.
func Tan(x float64) float64 {
	if x == 0 || math.Abs(x) < 0x1p-30 {
		return x
	}
	if math.IsInf(x, 0) || x != x {
		return math.NaN()
	}
	s, c := sincos(dd{x, 0})
	return s.div(c).hi
}

// atan2 is the angle of the point (x, y), where neither is huge or tiny.
func atan2(y, x dd) dd {
	a := math.Atan2(y.hi, x.hi)
	s, c := sincos(dd{a, 0})
	d := y.mul(c).add(x.mul(s).neg()).div(x.mul(c).add(y.mul(s)))
	return fast2(a, d.hi+d.lo)
}

// Atan is the arc tangent.
func Atan(x float64) float64 {
	if x == 0 || x != x || math.Abs(x) < 0x1p-30 {
		return x
	}
	return Atan2(x, 1)
}

// Atan2 is the angle of the point (x, y).
func Atan2(y, x float64) float64 {
	a := math.Atan2(y, x)
	if x == 0 || y == 0 || math.IsInf(x, 0) || math.IsInf(y, 0) || a != a {
		return a
	}
	_, ky := math.Frexp(y)
	_, kx := math.Frexp(x)
	switch {
	case ky-kx > 120:
		return a
	case ky-kx < -120 && x > 0:
		return y / x
	case ky-kx < -120:
		return a
	}
	y, x = math.Ldexp(y, -kx), math.Ldexp(x, -kx)
	r := atan2(dd{y, 0}, dd{x, 0})
	if x > 0 && ky-kx < -30 { // a(1 - a²/3), where only the sign of the rest matters
		return y / x
	}
	return r.hi
}

// Asin is the arc sine.
func Asin(x float64) float64 {
	if x == 0 || math.Abs(x) < 0x1p-30 {
		return x
	}
	if !(x >= -1 && x <= 1) {
		return math.NaN()
	}
	return atan2(dd{x, 0}, sum2(1, -x).mul(sum2(1, x)).sqrt()).hi
}

// Acos is the arc cosine.
func Acos(x float64) float64 {
	if !(x >= -1 && x <= 1) {
		return math.NaN()
	}
	if x == 1 {
		return 0
	}
	return atan2(sum2(1, -x).mul(sum2(1, x)).sqrt(), dd{x, 0}).hi
}

// Sinh is the hyperbolic sine.
func Sinh(x float64) float64 {
	a := math.Abs(x)
	if a > 40 || a != a {
		if a > 711 {
			return x * math.Inf(1)
		} else if a != a {
			return x
		}
		t, m, k := expParts(dd{a, 0})
		return math.Copysign(t.add(m).ldexp(k-1), x)
	}
	if a < 0x1p-30 {
		return x
	}
	m := expm1(dd{a, 0})
	return math.Copysign(m.add(m.div(m.add(dd{1, 0}))).hi/2, x)
}

// Cosh is the hyperbolic cosine.
func Cosh(x float64) float64 {
	x = math.Abs(x)
	if x > 711 || x != x {
		return x * math.Inf(1)
	}
	t, m, k := expParts(dd{x, 0})
	e := t.add(m)
	if x > 40 {
		return e.ldexp(k - 1)
	}
	e = e.scale(math.Ldexp(1, k))
	return e.add(dd{1, 0}.div(e)).hi / 2
}

// Tanh is the hyperbolic tangent.
func Tanh(x float64) float64 {
	a := math.Abs(x)
	switch {
	case a != a || a < 0x1p-30:
		return x
	case a > 22:
		return math.Copysign(1, x)
	}
	m := expm1(dd{2 * a, 0})
	return math.Copysign(m.div(m.add(dd{2, 0})).hi, x)
}

// Acosh, Asinh and Atanh are V8's own formulas, which are not rounded
// correctly.

// Acosh is the inverse of Cosh.
func Acosh(x float64) float64 {
	switch {
	case !(x >= 1):
		return math.NaN()
	case x >= 0x1p28:
		return Log(x) + math.Ln2
	case x > 2:
		t := float64(x * x)
		return Log(float64(2*x) - 1/(x+math.Sqrt(t-1)))
	}
	t := x - 1
	return Log1p(t + math.Sqrt(float64(2*t)+float64(t*t)))
}

// Asinh is the inverse of Sinh.
func Asinh(x float64) float64 {
	a := math.Abs(x)
	var w float64
	t := float64(x * x)
	switch {
	case x != x || a > math.MaxFloat64 || a < 0x1p-28:
		return x
	case a >= 0x1.00001p28:
		w = Log(a) + math.Ln2
	case a >= 0x1.00001p1:
		w = Log(float64(2*a) + 1/(math.Sqrt(t+1)+a))
	default:
		w = Log1p(a + t/(1+math.Sqrt(1+t)))
	}
	return math.Copysign(w, x)
}

// Atanh is the inverse of Tanh.
func Atanh(x float64) float64 {
	a := math.Abs(x)
	var t float64
	switch {
	case !(a <= 1):
		return math.NaN()
	case a == 1:
		return x * math.Inf(1)
	case a < 0x1p-28:
		return x
	case a < 0.5:
		t = a + a
		t = 0.5 * Log1p(t+float64(t*a)/(1-a))
	default:
		t = 0.5 * Log1p((a+a)/(1-a))
	}
	return math.Copysign(t, x)
}

// Cbrt is the cube root.
func Cbrt(x float64) float64 {
	if x == 0 || x != x || math.IsInf(x, 0) {
		return x
	}
	f, k := math.Frexp(x)
	for k%3 != 0 {
		f, k = f/2, k+1
	}
	y := math.Cbrt(f)
	r := mul2(y, y).times(y).add(dd{-f, 0})
	return math.Ldexp(fast2(y, -(r.hi+r.lo)/(3*y*y)).hi, k/3)
}

// Pow is x to the power y as C defines it.
func Pow(x, y float64) float64 {
	a := math.Abs(x)
	switch {
	case y == 2:
		return x * x
	case y == 1:
		return x
	case x == 0 || y == 0 || a == 1 || !(a <= math.MaxFloat64) || !(math.Abs(y) <= math.MaxFloat64) || x < 0 && y != math.Trunc(y):
		return math.Pow(x, y)
	}
	sign := 1.0
	if x < 0 && math.Abs(y) < 0x1p53 && int64(y)&1 != 0 {
		sign = -1
	}
	if y == math.Trunc(y) && math.Abs(y) <= 1024 {
		// Products of integers are exact here.
		f, k := math.Frexp(a)
		n := int(math.Abs(y))
		k *= n
		r, b, e := dd{1, 0}, dd{f, 0}, 0 // b is worth b*2^e
		for ; ; n >>= 1 {
			if n&1 != 0 {
				r = r.mul(b)
				k += e
				if r.hi < 0.5 {
					r, k = r.scale(2), k-1
				}
			}
			if n <= 1 {
				break
			}
			b, e = b.mul(b), 2*e
			if b.hi < 0.5 {
				b, e = b.scale(2), e-1
			}
		}
		if y < 0 {
			r, k = dd{1, 0}.div(r), -k
		}
		return sign * r.ldexp(k)
	}
	l := logOf(a)
	switch p := l.hi * y; {
	case p > 710:
		return sign * math.Inf(1)
	case p < -746:
		return sign * 0
	}
	return sign * exp(l.times(y))
}
