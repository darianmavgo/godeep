package temporal

import "math/big"

// Mode is a rounding mode of Temporal.
type Mode string

// Modes lists the rounding modes.
var Modes = []string{"ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfExpand", "halfTrunc", "halfEven"}

// Negate is the mode that rounds -x as m rounds x.
func (m Mode) Negate() Mode {
	switch m {
	case "ceil":
		return "floor"
	case "floor":
		return "ceil"
	case "halfCeil":
		return "halfFloor"
	case "halfFloor":
		return "halfCeil"
	}
	return m
}

// up reports whether a magnitude between two multiples rounds away from
// zero. half compares it with the middle, odd is whether the lower multiple
// is odd.
func (m Mode) up(neg bool, half int, odd bool) bool {
	if neg {
		m = m.Negate()
	}
	switch m {
	case "ceil", "expand":
		return true
	case "floor", "trunc":
		return false
	}
	if half != 0 {
		return half > 0
	}
	switch m {
	case "halfCeil", "halfExpand":
		return true
	case "halfEven":
		return odd
	}
	return false
}

// Round rounds x to a multiple of inc.
func Round(x, inc *big.Int, m Mode) *big.Int {
	return roundAs(x, inc, m, x.Sign() < 0)
}

func roundAs(x, inc *big.Int, m Mode, neg bool) *big.Int {
	a := new(big.Int).Abs(x)
	q, r := new(big.Int).QuoRem(a, inc, new(big.Int))
	if r.Sign() != 0 && m.up(neg, new(big.Int).Lsh(r, 1).Cmp(inc), q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	q.Mul(q, inc)
	if x.Sign() < 0 {
		q.Neg(q)
	}
	return q
}

// RoundInstant rounds x to a multiple of inc towards the future or past, as
// if all times were after the epoch.
func RoundInstant(x *big.Int, inc int64, m Mode) *big.Int {
	b := big.NewInt(inc)
	q, r := new(big.Int).DivMod(x, b, new(big.Int))
	if r.Sign() != 0 && m.up(false, new(big.Int).Lsh(r, 1).Cmp(b), q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	return q.Mul(q, b)
}

// RoundTime rounds a time of day; days is 1 if it reaches midnight. With
// unit Day the time is rounded to whole days.
func RoundTime(t Time, inc int, u Unit, m Mode) (Time, int) {
	n := Round(big.NewInt(t.Nanos()), big.NewInt(int64(inc)*u.Nanos()), m).Int64()
	return TimeOf(n % nsDay), int(n / nsDay)
}
