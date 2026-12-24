package v8

import (
	"math"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/fmath"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// numberToRadix implements Number.prototype.toString for a radix other than 10.
func numberToRadix(f float64, radix int) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	neg := f < 0
	f = math.Abs(f)
	integer := math.Floor(f)
	frac := f - integer
	// As many digits as are needed to tell f from its neighbours.
	delta := math.Max(0.5*(math.Nextafter(f, math.Inf(1))-f), math.Nextafter(0, 1))
	var fb []byte
	if frac >= delta {
		for {
			frac *= float64(radix)
			delta *= float64(radix)
			d := int(frac)
			fb = append(fb, digits[d])
			frac -= float64(d)
			if frac > 0.5 || frac == 0.5 && d&1 == 1 {
				if frac+delta > 1 {
					// Round up, with carry.
					for {
						if len(fb) == 0 {
							integer++
							break
						}
						c := strings.IndexByte(digits, fb[len(fb)-1]) + 1
						fb = fb[:len(fb)-1]
						if c < radix {
							fb = append(fb, digits[c])
							break
						}
					}
					break
				}
			}
			if frac < delta {
				break
			}
		}
	}
	// Digits that a double cannot tell apart are zeros, as in V8.
	zeros, r := 0, float64(radix)
	for integer/r >= 1<<53 {
		integer /= r
		zeros++
	}
	var ib []byte
	for {
		m := math.Mod(integer, r)
		ib = append(ib, digits[int(m)])
		if integer = (integer - m) / r; integer <= 0 {
			break
		}
	}
	slices.Reverse(ib)
	s := string(ib) + strings.Repeat("0", zeros)
	if len(fb) > 0 {
		s += "." + string(fb)
	}
	if neg {
		s = "-" + s
	}
	return s
}

func fixExp(s string) string {
	// Go writes e+06, JavaScript e+6.
	if i := strings.IndexByte(s, 'e'); i >= 0 {
		m, e := s[:i+2], strings.TrimLeft(s[i+2:], "0")
		if e == "" {
			e = "0"
		}
		return m + e
	}
	return s
}

// roundedDigits returns f with n digits, ties away from zero as V8 does.
func roundedDigits(f float64, n int, fixed bool) (digits string, exp int) {
	x := new(big.Float).SetPrec(0).SetFloat64(math.Abs(f))
	s := x.Text('e', 1100)
	i := strings.IndexByte(s, 'e')
	exp, _ = strconv.Atoi(s[i+1:])
	d := s[:1] + s[2:i]
	if fixed {
		n += exp + 1
	}
	if n < 0 {
		return "", exp
	}
	b := []byte(d[:n])
	if d[n] >= '5' {
		j := n - 1
		for ; j >= 0 && b[j] == '9'; j-- {
			b[j] = '0'
		}
		if j >= 0 {
			b[j]++
		} else {
			b = append([]byte{'1'}, b...)
			exp++
			if !fixed {
				b = b[:n]
			}
		}
	}
	return string(b), exp
}

func (iso *Isolate) thisNum(name string, v V) (float64, error) {
	if v.Kind() == value.KindObject && v.Obj().Boxed() != nil {
		v = *v.Obj().Boxed()
	}
	if v.Kind() == value.KindSmi || v.Kind() == value.KindNumber {
		return v.ToNumber(), nil
	}
	return 0, iso.typeError("Number.prototype.%s requires that 'this' be a Number", name)
}

func (iso *Isolate) installNumber() {
	p := iso.numProto
	zero := value.Smi(0)
	p.Data = &zero
	mk := func(ctx Ctx, nt V, a []V) (V, error) {
		v := value.Smi(0)
		if len(a) > 0 {
			x, err := ignition.ToNumeric(ctx, iso, a[0])
			if err != nil {
				return V{}, err
			}
			if x.Kind() == value.KindBigInt {
				f, _ := new(big.Float).SetInt(x.Big()).Float64()
				x = num(f)
			}
			v = x
		}
		if nt.Kind() == kindUndef {
			return v, nil
		}
		o, err := iso.newFrom(ctx, nt, p)
		if err != nil {
			return V{}, err
		}
		held := v // v itself stays off the heap: most calls make no object
		o.Data = &held
		return value.FromObject(o), nil
	}
	c := iso.ctor("Number", 1, p, func(ctx Ctx, _ V, a []V) (V, error) { return mk(ctx, V{}, a) }, mk).Own(iso.shapes)
	constants(c, map[string]float64{
		"MAX_VALUE": math.MaxFloat64, "MIN_VALUE": math.SmallestNonzeroFloat64, "NaN": math.NaN(), "NEGATIVE_INFINITY": math.Inf(-1),
		"POSITIVE_INFINITY": math.Inf(1), "MAX_SAFE_INTEGER": maxLen, "MIN_SAFE_INTEGER": -maxLen, "EPSILON": 0x1p-52,
	}, "MAX_VALUE", "MIN_VALUE", "NaN", "NEGATIVE_INFINITY", "POSITIVE_INFINITY", "MAX_SAFE_INTEGER", "MIN_SAFE_INTEGER", "EPSILON")
	test := func(name string, f func(float64) bool) {
		iso.method(c, name, 1, func(_ Ctx, _ V, a []V) (V, error) {
			v := arg(a, 0)
			return boolv((v.Kind() == value.KindSmi || v.Kind() == value.KindNumber) && f(v.ToNumber())), nil
		})
	}
	finite := func(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
	test("isFinite", finite)
	test("isInteger", func(f float64) bool { return finite(f) && f == math.Trunc(f) })
	test("isNaN", math.IsNaN)
	test("isSafeInteger", func(f float64) bool { return f == math.Trunc(f) && math.Abs(f) <= maxLen })
	g := iso.global
	pf := iso.method(g, "parseFloat", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		if v := arg(a, 0); v.Kind() == value.KindSmi {
			return v, nil
		}
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		return num(value.ParseFloatPrefix(s)), err
	})
	pi := iso.method(g, "parseInt", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		r, err := ignition.ToNumber(ctx, iso, arg(a, 1))
		return num(value.ParseIntPrefix(s, value.ToInt32(r))), err
	})
	c.Define("parseFloat", pf, value.HiddenFlags)
	c.Define("parseInt", pi, value.HiddenFlags)
	iso.method(g, "isFinite", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		f, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		return boolv(finite(f)), err
	})
	iso.method(g, "isNaN", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		f, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		return boolv(math.IsNaN(f)), err
	})

	def := func(name string, n int, f func(ctx Ctx, x float64, a []V) (V, error)) {
		iso.method(p, name, n, func(ctx Ctx, this V, a []V) (V, error) {
			x, err := iso.thisNum(name, this)
			if err != nil {
				return V{}, err
			}
			return f(ctx, x, a)
		})
	}
	sign := func(x float64) string {
		if x < 0 {
			return "-"
		}
		return ""
	}
	def("toExponential", 1, func(ctx Ctx, x float64, a []V) (V, error) {
		n, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if !finite(x) {
			return str(value.NumberToString(x)), nil
		}
		if n < 0 || n > 100 {
			return V{}, iso.throw("RangeError", "toExponential() argument must be between 0 and 100")
		}
		if arg(a, 0).Kind() == kindUndef {
			return str(fixExp(strconv.FormatFloat(x+0, 'e', -1, 64))), nil
		}
		if x == 0 {
			d := "0"
			if n > 0 {
				d += "." + strings.Repeat("0", int(n))
			}
			return str(d + "e+0"), nil
		}
		d, e := roundedDigits(x, int(n)+1, false)
		s := d[:1]
		if n > 0 {
			s += "." + d[1:]
		}
		es := "+"
		if e < 0 {
			es = ""
		}
		return str(sign(x) + s + "e" + es + strconv.Itoa(e)), nil
	})
	def("toFixed", 1, func(ctx Ctx, x float64, a []V) (V, error) {
		n, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if n < 0 || n > 100 {
			return V{}, iso.throw("RangeError", "toFixed() digits argument must be between 0 and 100")
		}
		if !finite(x) || math.Abs(x) >= 1e21 {
			return str(value.NumberToString(x)), nil
		}
		return str(toFixed(x, int(n))), nil
	})
	def("toPrecision", 1, func(ctx Ctx, x float64, a []V) (V, error) {
		if arg(a, 0).Kind() == kindUndef {
			return str(value.NumberToString(x)), nil
		}
		n, err := ignition.ToInt(ctx, iso, a[0])
		if err != nil {
			return V{}, err
		}
		if !finite(x) {
			return str(value.NumberToString(x)), nil
		}
		if n < 1 || n > 100 {
			return V{}, iso.throw("RangeError", "toPrecision() argument must be between 1 and 100")
		}
		k := int(n)
		d, e := strings.Repeat("0", k), 0
		if x != 0 {
			d, e = roundedDigits(x, k, false)
		}
		s := ""
		switch {
		case e < -6 || e >= k:
			s = d[:1]
			if k > 1 {
				s += "." + d[1:]
			}
			if e >= 0 {
				s += "e+" + strconv.Itoa(e)
			} else {
				s += "e" + strconv.Itoa(e)
			}
		case e == k-1:
			s = d
		case e >= 0:
			s = d[:e+1] + "." + d[e+1:]
		default:
			s = "0." + strings.Repeat("0", -e-1) + d
		}
		return str(sign(x) + s), nil
	})
	def("toString", 1, func(ctx Ctx, x float64, a []V) (V, error) {
		r := 10.0
		if v := arg(a, 0); v.Kind() != kindUndef {
			var err error
			if r, err = ignition.ToInt(ctx, iso, v); err != nil {
				return V{}, err
			}
		}
		if r < 2 || r > 36 {
			return V{}, iso.throw("RangeError", "toString() radix argument must be between 2 and 36")
		}
		if r == 10 {
			return str(value.NumberToString(x)), nil
		}
		return str(numberToRadix(x, int(r))), nil
	})
	def("valueOf", 0, func(_ Ctx, x float64, _ []V) (V, error) { return num(x), nil })
	def("toLocaleString", 0, func(ctx Ctx, x float64, a []V) (V, error) {
		iso.intlWho = "Number.prototype.toLocaleString"
		return iso.formatNumber(ctx, num(x), arg(a, 0), arg(a, 1))
	})

	// Boolean
	bp := iso.boolProto
	no := boolv(false)
	bp.Data = &no
	iso.ctor("Boolean", 1, bp, func(_ Ctx, _ V, a []V) (V, error) { return boolv(arg(a, 0).Truthy()), nil }, func(ctx Ctx, nt V, a []V) (V, error) {
		o, err := iso.newFrom(ctx, nt, bp)
		if err != nil {
			return V{}, err
		}
		b := boolv(arg(a, 0).Truthy())
		o.Data = &b
		return value.FromObject(o), nil
	})
	thisBool := func(name string, v V) (V, error) {
		if v.Kind() == value.KindObject && v.Obj().Boxed() != nil {
			v = *v.Obj().Boxed()
		}
		if v.Kind() != value.KindBool {
			return V{}, iso.typeError("Boolean.prototype.%s requires that 'this' be a Boolean", name)
		}
		return v, nil
	}
	iso.method(bp, "toString", 0, func(_ Ctx, this V, _ []V) (V, error) {
		b, err := thisBool("toString", this)
		if err != nil {
			return V{}, err
		}
		return str(b.ToString()), nil
	})
	iso.method(bp, "valueOf", 0, func(_ Ctx, this V, _ []V) (V, error) { return thisBool("valueOf", this) })
	iso.installBigInt()
	iso.installMath()
}

// toFixed formats x with n decimals.
func toFixed(x float64, n int) string {
	if x == 0 {
		x = 0
	}
	d, _ := roundedDigits(x, n, true)
	if x == 0 {
		d = strings.Repeat("0", n+1)
	}
	if len(d) <= n {
		d = strings.Repeat("0", n+1-len(d)) + d
	}
	s := d[:len(d)-n]
	if n > 0 {
		s += "." + d[len(d)-n:]
	}
	if x < 0 {
		s = "-" + s
	}
	return s
}

func (iso *Isolate) installBigInt() {
	p := iso.bigIntProto
	f := iso.ctor("BigInt", 1, p, func(ctx Ctx, _ V, a []V) (V, error) {
		x, err := ignition.ToPrimitive(ctx, iso, arg(a, 0), "number")
		if err != nil {
			return V{}, err
		}
		if x.Kind() == value.KindSmi || x.Kind() == value.KindNumber {
			n := x.ToNumber()
			if n != math.Trunc(n) || math.IsInf(n, 0) {
				return V{}, iso.throw("RangeError", "The number %s cannot be converted to a BigInt because it is not an integer", value.NumberToString(n))
			}
			b, _ := new(big.Float).SetFloat64(n).Int(nil)
			return value.FromBigInt(b), nil
		}
		b, err := ignition.ToBig(ctx, iso, x)
		if err != nil {
			return V{}, err
		}
		return value.FromBigInt(b), nil
	}, func(Ctx, V, []V) (V, error) { return V{}, iso.typeError("BigInt is not a constructor") })
	c := f.Own(iso.shapes)
	as := func(name string, signed bool) {
		iso.method(c, name, 2, func(ctx Ctx, _ V, a []V) (V, error) {
			n, err := ignition.ToIndex(ctx, iso, arg(a, 0), "Invalid value: not (convertible to) a safe integer")
			if err != nil {
				return V{}, err
			}
			b, err := ignition.ToBig(ctx, iso, arg(a, 1))
			if err != nil {
				return V{}, err
			}
			if n == 0 {
				return value.FromBigInt(nil), nil
			}
			if b.Sign() >= 0 && (b.BitLen() < n || !signed && b.BitLen() <= n) || signed && b.Sign() < 0 && b.BitLen() < n {
				return value.FromBigInt(b), nil
			}
			if n > 1<<30 {
				return V{}, iso.throw("RangeError", "Maximum BigInt size exceeded")
			}
			mod := new(big.Int).Lsh(big.NewInt(1), uint(n))
			r := new(big.Int).Mod(b, mod)
			if signed && r.Bit(n-1) == 1 {
				r.Sub(r, mod)
			}
			return value.FromBigInt(r), nil
		})
	}
	as("asUintN", false)
	as("asIntN", true)
	this := func(name string, v V) (*big.Int, error) {
		if v.Kind() == value.KindObject && v.Obj().Boxed() != nil {
			v = *v.Obj().Boxed()
		}
		if v.Kind() != value.KindBigInt {
			return nil, iso.typeError("BigInt.prototype.%s requires that 'this' be a BigInt", name)
		}
		return v.Big(), nil
	}
	iso.method(p, "toLocaleString", 0, func(ctx Ctx, t V, a []V) (V, error) {
		b, err := this("toLocaleString", t)
		if err != nil {
			return V{}, err
		}
		iso.intlWho = "BigInt.prototype.toLocaleString"
		return iso.formatNumber(ctx, value.FromBigInt(b), arg(a, 0), arg(a, 1))
	})
	iso.method(p, "toString", 0, func(ctx Ctx, t V, a []V) (V, error) {
		b, err := this("toString", t)
		if err != nil {
			return V{}, err
		}
		r := 10.0
		if v := arg(a, 0); v.Kind() != kindUndef {
			if r, err = ignition.ToInt(ctx, iso, v); err != nil {
				return V{}, err
			}
		}
		if r < 2 || r > 36 {
			return V{}, iso.throw("RangeError", "toString() radix argument must be between 2 and 36")
		}
		return str(b.Text(int(r))), nil
	})
	iso.method(p, "valueOf", 0, func(_ Ctx, t V, _ []V) (V, error) {
		b, err := this("valueOf", t)
		if err != nil {
			return V{}, err
		}
		return value.FromBigInt(b), nil
	})
	iso.tag(p, "BigInt")
}

func (iso *Isolate) installMath() {
	m := iso.newObj(iso.objProto)
	iso.global.Define("Math", value.FromObject(m), value.HiddenFlags)
	constants(m, map[string]float64{
		"E": math.E, "LN10": math.Ln10, "LN2": math.Ln2, "LOG10E": 0.4342944819032518, "LOG2E": math.Log2E, "PI": math.Pi, "SQRT1_2": math.Sqrt2 / 2, "SQRT2": math.Sqrt2,
	}, "E", "LN10", "LN2", "LOG10E", "LOG2E", "PI", "SQRT1_2", "SQRT2")
	iso.tag(m, "Math")
	one := func(name string, f func(float64) float64) {
		iso.method(m, name, 1, func(ctx Ctx, _ V, a []V) (V, error) {
			v := arg(a, 0)
			if v.Kind() == value.KindNumber {
				return num(f(v.Num())), nil
			}
			x, err := ignition.ToNumber(ctx, iso, v)
			if err != nil {
				return V{}, err
			}
			return num(f(x)), nil
		})
	}
	one("abs", math.Abs)
	one("acos", fmath.Acos)
	one("acosh", fmath.Acosh)
	one("asin", fmath.Asin)
	one("asinh", fmath.Asinh)
	one("atan", fmath.Atan)
	one("atanh", fmath.Atanh)
	one("ceil", math.Ceil)
	one("cbrt", fmath.Cbrt)
	one("expm1", fmath.Expm1)
	one("clz32", func(f float64) float64 { return float64(bits.LeadingZeros32(uint32(value.ToInt32(f)))) })
	one("cos", fmath.Cos)
	one("cosh", fmath.Cosh)
	one("exp", fmath.Exp)
	one("floor", math.Floor)
	one("fround", func(f float64) float64 { return float64(float32(f)) })
	one("f16round", func(f float64) float64 { return float64(value.Float16ToFloat32(value.Float64ToFloat16(f))) })
	one("log", fmath.Log)
	one("log1p", fmath.Log1p)
	one("log2", fmath.Log2)
	one("log10", fmath.Log10)
	one("round", func(f float64) float64 {
		if math.Abs(f) >= 1<<52 || f != f {
			return f
		}
		r := math.Floor(f)
		if f-r >= 0.5 {
			r++
		}
		return math.Copysign(r, f)
	})
	one("sign", func(f float64) float64 {
		if f > 0 {
			return 1
		} else if f < 0 {
			return -1
		}
		return f
	})
	one("sin", fmath.Sin)
	one("sinh", fmath.Sinh)
	one("sqrt", math.Sqrt)
	one("tan", fmath.Tan)
	one("tanh", fmath.Tanh)
	one("trunc", math.Trunc)
	two := func(name string, f func(a, b float64) float64) {
		iso.method(m, name, 2, func(ctx Ctx, _ V, a []V) (V, error) {
			x, err := ignition.ToNumber(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			y, err := ignition.ToNumber(ctx, iso, arg(a, 1))
			return num(f(x, y)), err
		})
	}
	two("atan2", fmath.Atan2)
	two("imul", func(a, b float64) float64 { return float64(value.ToInt32(a) * value.ToInt32(b)) })
	two("pow", value.Pow)
	minmax := func(name string, sign float64) {
		iso.method(m, name, 2, func(ctx Ctx, _ V, a []V) (V, error) {
			r := math.Inf(int(sign))
			for i, v := range a {
				if v.Kind() == value.KindSmi {
					if f := float64(v.Int()); (f-r)*sign < 0 || i == 0 {
						r = f
					} else if f == 0 && r == 0 && sign < 0 {
						r = 0
					}
					continue
				}
				f, err := ignition.ToNumber(ctx, iso, v)
				if err != nil {
					return V{}, err
				}
				if sign > 0 {
					// Go's math.Min returns -Inf when paired with NaN; JS Math.min returns NaN.
					if f != f || r != r {
						r = math.NaN()
					} else {
						r = math.Min(r, f)
					}
				} else {
					if f != f || r != r {
						r = math.NaN()
					} else {
						r = math.Max(r, f)
					}
				}
			}
			return num(r), nil
		})
	}
	minmax("max", -1)
	minmax("min", 1)
	iso.method(m, "hypot", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		l := make([]float64, len(a))
		big := 0.0
		nan := false
		for i, v := range a {
			f, err := ignition.ToNumber(ctx, iso, v)
			if err != nil {
				return V{}, err
			}
			l[i] = math.Abs(f)
			nan = nan || f != f
			big = math.Max(big, l[i])
		}
		for _, f := range l {
			if math.IsInf(f, 0) {
				return num(math.Inf(1)), nil
			}
		}
		if nan {
			return num(math.NaN()), nil
		}
		if big == 0 {
			return value.Smi(0), nil
		}
		sum, c := 0.0, 0.0
		for _, f := range l {
			n := f / big
			y := n*n - c
			t := sum + y
			c = (t - sum) - y
			sum = t
		}
		return num(math.Sqrt(sum) * big), nil
	})
	iso.method(m, "random", 0, func(Ctx, V, []V) (V, error) { return value.FromNumber(iso.mathRandom()), nil })
	iso.method(m, "sumPrecise", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		sum := new(big.Float).SetPrec(2200)
		inf, nan, any := 0, false, false
		negz := true
		err := ignition.Iterate(ctx, iso, arg(a, 0), func(v V) error {
			if v.Kind() != value.KindSmi && v.Kind() != value.KindNumber {
				return iso.typeError("%s is not a number", ignition.Describe(v))
			}
			f := v.ToNumber()
			switch {
			case f != f:
				nan = true
			case math.IsInf(f, 0):
				s := 1
				if f < 0 {
					s = -1
				}
				if inf != 0 && inf != s {
					nan = true
				}
				inf = s
			default:
				if f != 0 || !math.Signbit(f) {
					negz = false
				}
				if f != 0 {
					any = true
					sum.Add(sum, new(big.Float).SetFloat64(f))
				}
			}
			return nil
		})
		switch {
		case err != nil:
			return V{}, err
		case nan:
			return num(math.NaN()), nil
		case inf != 0:
			return num(math.Inf(inf)), nil
		case !any && negz:
			return num(math.Copysign(0, -1)), nil
		}
		f, _ := sum.Float64()
		return num(f + 0), nil
	})
}
