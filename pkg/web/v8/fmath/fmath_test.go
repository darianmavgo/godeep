package fmath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

const bits = 400

func num(x float64) *big.Float         { return new(big.Float).SetPrec(bits).SetFloat64(x) }
func plus(a, b *big.Float) *big.Float  { return new(big.Float).SetPrec(bits).Add(a, b) }
func minus(a, b *big.Float) *big.Float { return new(big.Float).SetPrec(bits).Sub(a, b) }
func prod(a, b *big.Float) *big.Float  { return new(big.Float).SetPrec(bits).Mul(a, b) }
func over(a, b *big.Float) *big.Float  { return new(big.Float).SetPrec(bits).Quo(a, b) }
func root(a *big.Float) *big.Float     { return new(big.Float).SetPrec(bits).Sqrt(a) }

func taylor(t *big.Float, next func(t *big.Float, n float64) *big.Float) *big.Float {
	s, first := t, t.MantExp(nil)
	for n := 1.0; t.Sign() != 0 && t.MantExp(nil) > first-bits; n++ {
		t = next(t, n)
		s = plus(s, t)
	}
	return s
}

func bigExp(x *big.Float) *big.Float {
	k := max(x.MantExp(nil)+8, 0)
	x = new(big.Float).SetPrec(bits+64).SetMantExp(x, -k)
	r := taylor(new(big.Float).SetPrec(bits+64).SetInt64(1), func(t *big.Float, n float64) *big.Float { return over(prod(t, x), num(n)) })
	for range k {
		r = prod(r, r)
	}
	return r
}

func bigSincos(x *big.Float) (s, c *big.Float) {
	wide := func() *big.Float { return new(big.Float).SetPrec(1500) }
	q, _ := wide().Quo(x, twoPi()).Int(nil)
	x = wide().Sub(x, wide().Mul(wide().SetInt(q), twoPi()))
	x.SetPrec(bits)
	sq := prod(x, x)
	s = taylor(x, func(t *big.Float, n float64) *big.Float { return over(prod(t, sq), num(-2*n*(2*n+1))) })
	c = taylor(num(1), func(t *big.Float, n float64) *big.Float { return over(prod(t, sq), num(-2*n*(2*n-1))) })
	return s, c
}

func bigLog(x *big.Float) *big.Float {
	m := new(big.Float)
	k := x.MantExp(m) // math.Log is wrong for the smallest numbers
	f, _ := m.Float64()
	y := num(math.Log(f) + float64(k)*math.Ln2)
	for range 4 {
		y = plus(y, minus(over(x, bigExp(y)), num(1)))
	}
	return y
}

func bigAtan2(y, x *big.Float) *big.Float {
	fy, _ := y.Float64()
	fx, _ := x.Float64()
	a := num(math.Atan2(fy, fx))
	for range 4 {
		s, c := bigSincos(a)
		a = plus(a, over(minus(prod(y, c), prod(x, s)), plus(prod(x, c), prod(y, s))))
	}
	return a
}

// TestRounding compares the functions with results of 400 bits.
func TestRounding(t *testing.T) {
	one := num(1)
	rnd := rand.New(rand.NewPCG(1, 2))
	any := func(lo, hi int) func() float64 { // of any size between two powers of two
		return func() float64 {
			x := math.Ldexp(0.5+rnd.Float64()/2, lo+rnd.IntN(hi-lo+1))
			if rnd.IntN(2) == 0 {
				return -x
			}
			return x
		}
	}
	pos := func(f func() float64) func() float64 { return func() float64 { return math.Abs(f()) } }
	near := func(f func() float64) func() float64 { // near one, or anything
		return func() float64 {
			if rnd.IntN(2) == 0 {
				return 1 + any(-52, -1)()
			}
			return f()
		}
	}
	half := func(a *big.Float) *big.Float { return over(a, num(2)) }
	hyp := func(x, sign float64) *big.Float {
		e := bigExp(num(x))
		return half(plus(e, over(num(sign), e)))
	}
	unit := func() float64 {
		if x := any(-40, 0)(); rnd.IntN(2) == 0 {
			return x
		}
		return 1 - math.Abs(any(-52, -1)())
	}
	for _, c := range []struct {
		name string
		f    func(float64) float64
		in   func() float64
		want func(x float64) *big.Float
	}{
		{"exp", Exp, func() float64 { return -700 - 46*rnd.Float64() }, func(x float64) *big.Float { return bigExp(num(x)) }},
		{"exp", Exp, any(-40, 9), func(x float64) *big.Float { return bigExp(num(x)) }},
		{"expm1", Expm1, any(-60, 9), func(x float64) *big.Float { return minus(bigExp(num(x)), one) }},
		{"log", Log, near(pos(any(-1070, 1024))), func(x float64) *big.Float { return bigLog(num(x)) }},
		{"log2", Log2, near(pos(any(-1070, 1024))), func(x float64) *big.Float { return over(bigLog(num(x)), bigLog(num(2))) }},
		{"log10", Log10, near(pos(any(-1070, 1024))), func(x float64) *big.Float { return over(bigLog(num(x)), bigLog(num(10))) }},
		{"log1p", Log1p, func() float64 { return max(any(-60, 60)(), -rnd.Float64()) }, func(x float64) *big.Float { return bigLog(plus(one, num(x))) }},
		{"sin", Sin, any(-40, 1024), func(x float64) *big.Float { s, _ := bigSincos(num(x)); return s }},
		{"sin", Sin, any(-5, 27), func(x float64) *big.Float { s, _ := bigSincos(num(x)); return s }},
		{"cos", Cos, any(-30, 27), func(x float64) *big.Float { _, c := bigSincos(num(x)); return c }},
		{"tan", Tan, any(-30, 27), func(x float64) *big.Float { s, c := bigSincos(num(x)); return over(s, c) }},
		{"atan", Atan, any(-35, 60), func(x float64) *big.Float { return bigAtan2(num(x), one) }},
		{"asin", Asin, unit, func(x float64) *big.Float {
			return bigAtan2(num(x), root(prod(minus(one, num(x)), plus(one, num(x)))))
		}},
		{"acos", Acos, unit, func(x float64) *big.Float {
			return bigAtan2(root(prod(minus(one, num(x)), plus(one, num(x)))), num(x))
		}},
		{"sinh", Sinh, any(-35, 9), func(x float64) *big.Float { return hyp(x, -1) }},
		{"cosh", Cosh, any(-35, 9), func(x float64) *big.Float { return hyp(x, 1) }},
		{"tanh", Tanh, any(-35, 5), func(x float64) *big.Float { return over(hyp(x, -1), hyp(x, 1)) }},
		{"cbrt", Cbrt, any(-1070, 1024), func(x float64) *big.Float {
			y := num(math.Cbrt(x))
			for range 5 {
				y = minus(y, over(minus(prod(prod(y, y), y), num(x)), prod(num(3), prod(y, y))))
			}
			return y
		}},
	} {
		bad := 0
		for range 1000 {
			x := c.in()
			want, _ := c.want(x).Float64()
			if got := c.f(x); got != want {
				if bad++; bad < 4 {
					t.Errorf("%s(%v) = %v, want %v", c.name, x, got, want)
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of 1000 are wrong", c.name, bad)
		}
	}
	for range 2000 {
		x, y := math.Abs(any(-20, 20)()), any(-10, 5)()
		if rnd.IntN(2) == 0 {
			x, y = float64(1+rnd.IntN(200)), float64(rnd.IntN(400)-200)
		}
		want, _ := bigExp(prod(bigLog(num(x)), num(y))).Float64()
		if got := Pow(x, y); got != want {
			t.Errorf("pow(%v, %v) = %v, want %v", x, y, got, want)
		}
		x, y = any(-30, 30)(), any(-30, 30)()
		want, _ = bigAtan2(num(y), num(x)).Float64()
		if got := Atan2(y, x); got != want {
			t.Errorf("atan2(%v, %v) = %v, want %v", y, x, got, want)
		}
	}
}

// TestSpecial compares the values at the edges with package math.
func TestSpecial(t *testing.T) {
	inf, zero := math.Inf(1), math.Copysign(0, -1)
	edge := []float64{0, zero, 1, -1, inf, -inf, math.NaN(), 5e-324, -5e-324, 1e-310, math.MaxFloat64, -math.MaxFloat64, 0.5, -0.5, 2, -2, 3, -3}
	same := func(a, b float64) bool {
		return a != a && b != b || a == b && math.Signbit(a) == math.Signbit(b) || math.Abs(a-b) <= 4e-16*math.Abs(a)
	}
	for _, c := range []struct {
		name string
		f, g func(float64) float64
	}{
		{"exp", Exp, math.Exp}, {"expm1", Expm1, math.Expm1}, {"log", Log, math.Log}, {"log2", Log2, math.Log2}, {"log10", Log10, math.Log10},
		{"log1p", Log1p, math.Log1p}, {"sin", Sin, math.Sin}, {"cos", Cos, math.Cos}, {"tan", Tan, math.Tan}, {"asin", Asin, math.Asin},
		{"acos", Acos, math.Acos}, {"atan", Atan, math.Atan}, {"sinh", Sinh, math.Sinh}, {"cosh", Cosh, math.Cosh}, {"tanh", Tanh, math.Tanh},
		{"asinh", Asinh, math.Asinh}, {"acosh", Acosh, math.Acosh}, {"atanh", Atanh, math.Atanh}, {"cbrt", Cbrt, math.Cbrt},
	} {
		for _, x := range edge {
			if math.Abs(x) == math.MaxFloat64 && (c.name == "sin" || c.name == "cos" || c.name == "tan") {
				continue // package math is imprecise there
			}
			if c.name[:3] == "log" && x > 0 && x < 1e-307 {
				continue
			}
			if a, b := c.f(x), c.g(x); !same(a, b) {
				t.Errorf("%s(%v) = %v, want %v", c.name, x, a, b)
			}
		}
	}
	for _, x := range edge {
		for _, y := range edge {
			if a, b := Pow(x, y), math.Pow(x, y); !same(a, b) {
				t.Errorf("pow(%v, %v) = %v, want %v", x, y, a, b)
			}
			if a, b := Atan2(x, y), math.Atan2(x, y); !same(a, b) {
				t.Errorf("atan2(%v, %v) = %v, want %v", x, y, a, b)
			}
		}
	}
}

func BenchmarkFuncs(b *testing.B) {
	for _, c := range []struct {
		name string
		f    func(float64) float64
	}{{"exp", Exp}, {"log", Log}, {"sin", Sin}, {"goSin", math.Sin}, {"goLog", math.Log}, {"atan", Atan}, {"pow", func(x float64) float64 { return Pow(x, 2.4) }}, {"goPow", func(x float64) float64 { return math.Pow(x, 2.4) }}} {
		b.Run(c.name, func(b *testing.B) {
			s := 0.0
			for i := range b.N {
				s += c.f(float64(i&1023) * 0.01)
			}
			if s == 12 {
				b.Fatal()
			}
		})
	}
}

// TestQuick compares the quick sine with the precise one.
func TestQuick(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	slow := 0
	const n = 2000000
	for range n {
		x := (rnd.Float64() - 0.5) * math.Ldexp(1, rnd.IntN(21))
		s, c := sincos(dd{x, 0})
		a, ok := quick(x, 0)
		b, ok2 := quick(x, 1)
		if ok && a != s.hi || ok2 && b != c.hi {
			t.Fatalf("x = %v: sin %v, want %v; cos %v, want %v", x, a, s.hi, b, c.hi)
		}
		if !ok2 {
			slow++
		}
	}
	if slow > n/20 {
		t.Errorf("%d of %d needed the slow path", slow, n)
	}
}
