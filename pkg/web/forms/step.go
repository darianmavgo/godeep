package forms

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Range is which values the attributes min, max and step of an input let it
// have, all as Number has them.
type Range struct {
	Min, Max, Base, Step *big.Rat
	Any                  bool     // no step is asked for
	slack                *big.Rat // how far off a step counts as on it
	over                 bool     // from Min past midnight to Max
}

// Steppable reports whether inputs of type typ have values that are numbers
// or times.
func Steppable(typ string) bool { return typ == "number" || typ == "range" || DateKinds(typ) != "" }

// Number is the value v of an input of type typ as a number: months since 1970
// for a month and milliseconds for other dates and times.
func Number(typ, v string) (*big.Rat, bool) {
	if typ == "number" || typ == "range" {
		if !aNumber.MatchString(v) {
			return nil, false
		}
		if x, err := strconv.ParseFloat(v, 64); err != nil {
			return nil, false
		} else if x == 0 {
			return new(big.Rat), true // of no size, whatever its exponent is
		}
		return new(big.Rat).SetString(v)
	}
	t, ok := parseDate(typ, v)
	if !ok {
		return nil, false
	}
	if typ == "month" {
		return ratOf(int64(t.Year()-1970)*12 + int64(t.Month()) - 1), true
	}
	return ratOf(t.UnixMilli()), true
}

// text is the value of an input of type typ that Number has as x, "" if
// there is none.
func (r *Range) text(typ string, x *big.Rat) string {
	switch typ {
	case "number", "range":
		return decimal(x)
	}
	clock := "15:04"
	if !r.Any {
		if !into(r.Step, 1000) {
			clock = "15:04:05.000"
		} else if !into(r.Step, 60000) {
			clock = "15:04:05"
		}
	}
	return dateText(typ, floor(x), clock)
}

// NumberText is the value that the input n has if a script sets its number, or
// with date its date, to x: "" if there is none.
func NumberText(n *dom.Node, x float64, date bool) string {
	typ := Type(n)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return ""
	}
	if date && typ == "month" {
		s := dateText("date", floor(ofFloat(x)), "")
		return s[:max(0, len(s)-3)]
	}
	return RangeOf(n).text(typ, ofFloat(x))
}

// RangeOf is what the input n, which is Steppable, can have.
func RangeOf(n *dom.Node) *Range {
	typ := Type(n)
	r := &Range{Base: new(big.Rat), slack: new(big.Rat)}
	unit, by, lo, hi := int64(1), int64(1), ofFloat(-math.MaxFloat64), ofFloat(math.MaxFloat64)
	switch typ {
	case "range":
		lo, hi = ratOf(0), ratOf(100)
	case "date":
		unit, lo, hi = dayLong, ratOf(firstDate), ratOf(lastDate)
	case "week":
		unit, lo, hi = 7*dayLong, ratOf(firstDate), ratOf(lastDate)
		r.Base = ratOf(-3 * dayLong) // a Monday
	case "month":
		lo, hi = ratOf((1-1970)*12), ratOf((lastYear-1970)*12+8)
	case "time":
		unit, by, lo, hi = 1000, 60, ratOf(0), ratOf(dayLong-1)
	case "datetime-local":
		unit, by, lo, hi = 1000, 60, ratOf(firstDate), ratOf(lastDate)
	}
	min, hasMin := Number(typ, n.Get("min"))
	if hasMin {
		lo, r.Base = min, min
	} else if v, _ := n.Marked("value"); v != "" {
		if x, ok := Number(typ, v); ok {
			r.Base = x
		}
	}
	max, hasMax := Number(typ, n.Get("max"))
	if hasMax {
		hi = max
	}
	r.Min, r.Max = lo, hi
	r.over = typ == "time" && (hasMin || hasMax) && hi.Cmp(lo) < 0

	step, ok := Number("number", n.Get("step"))
	r.Any = strings.EqualFold(n.Get("step"), "any")
	if !ok || step.Sign() <= 0 {
		step = ratOf(by)
	}
	scale := ratOf(unit)
	switch typ {
	case "number", "range":
		r.Step = step
		r.slack = new(big.Rat).Quo(step, ratOf(1<<24))
	case "time", "datetime-local":
		r.Step = atLeastOne(new(big.Rat).Mul(step, scale))
	default:
		r.Step = new(big.Rat).Mul(atLeastOne(step), scale)
	}
	return r
}

// under and overs report whether x is less or more than it may be.
func (r *Range) under(x *big.Rat) bool {
	if r.over {
		return x.Cmp(r.Max) > 0 && x.Cmp(r.Min) < 0
	}
	return x.Cmp(r.Min) < 0
}

func (r *Range) above(x *big.Rat) bool {
	if r.over {
		return r.under(x)
	}
	return x.Cmp(r.Max) > 0
}

// off reports whether x is between two steps.
func (r *Range) off(x *big.Rat) bool {
	if r.Any {
		return false
	}
	d := new(big.Rat).Sub(x, r.Base)
	d.Abs(d)
	if new(big.Rat).Quo(d, ratOf(1<<53)).Cmp(r.Step) > 0 {
		return false // finer than numbers are
	}
	left := d.Sub(d, new(big.Rat).Mul(r.Step, round(new(big.Rat).Quo(d, r.Step))))
	left.Abs(left)
	return r.slack.Cmp(left) < 0 && left.Cmp(new(big.Rat).Sub(r.Step, r.slack)) < 0
}

// at is the step that is how of the steps from the base to x.
func (r *Range) at(x *big.Rat, how func(*big.Rat) *big.Rat) *big.Rat {
	steps := new(big.Rat).Sub(x, r.Base)
	steps = how(steps.Quo(steps, r.Step))
	return steps.Add(r.Base, steps.Mul(steps, r.Step))
}

// Near is the value nearest to x that a slider can have.
func (r *Range) Near(x *big.Rat) *big.Rat {
	if r.Max.Cmp(r.Min) < 0 {
		return r.Min
	}
	if x.Cmp(r.Max) > 0 {
		x = r.Max
	}
	if x.Cmp(r.Min) < 0 {
		x = r.Min
	}
	if r.Any {
		return x
	}
	to := r.at(x, round)
	if to.Cmp(r.Max) > 0 {
		to.Sub(to, r.Step)
	} else if to.Cmp(r.Min) < 0 {
		to.Add(to, r.Step)
	}
	if to.Cmp(r.Min) < 0 || to.Cmp(r.Max) > 0 {
		return x
	}
	return to
}

// Moved is the value of the input n after count steps from the one it has, as
// a script asks for them. same is that there is no such value.
func Moved(n *dom.Node, count float64) (v string, same bool) {
	typ, r := Type(n), RangeOf(n)
	was, ok := Number(typ, Value(n))
	if !ok {
		was = new(big.Rat)
	}
	to := r.move(was, !ok, count, r.Any)
	if to == nil {
		return "", true
	}
	return r.text(typ, to), false
}

// move is the value count steps from was, nil for none. lost is that was
// stands for a value that is none.
func (r *Range) move(was *big.Rat, lost bool, count float64, free bool) *big.Rat {
	if r.Min.Cmp(r.Max) > 0 {
		return nil
	}
	last := r.Max
	if x := r.at(r.Max, down); x.Cmp(last) <= 0 {
		last = x
	}
	if last.Cmp(r.Min) < 0 {
		return nil
	}
	to, left, off := was, count, !free && r.off(was)
	if off && count < 0 {
		to = r.at(was, down)
		left++
	} else if off && count > 0 {
		to = r.at(was, up)
		left--
	}
	to = new(big.Rat).Add(to, new(big.Rat).Mul(r.Step, ofFloat(left)))
	if !free && !off {
		to = r.at(to, round)
	}
	if to.Cmp(r.Min) < 0 {
		to = r.at(r.Min, up)
	}
	if to.Cmp(r.Max) > 0 {
		to = last
	}
	if !lost && (left < 0 && was.Cmp(to) < 0 || left > 0 && was.Cmp(to) > 0) {
		return nil
	}
	return to
}

// Step is the value of a number field after an arrow key: the next that its
// step allows, up or down. ok is false if there is none.
func Step(n *dom.Node, up bool) (v string, ok bool) {
	typ, r := Type(n), RangeOf(n)
	was, has := Number(typ, Value(n))
	if !has {
		was = new(big.Rat)
	}
	count, end, other := 1.0, r.Max, r.Min
	if !up {
		count, end, other = -1, r.Min, r.Max
	}
	if up && was.Cmp(other) < 0 || !up && was.Cmp(other) > 0 {
		return r.text(typ, other), true
	}
	if up && was.Cmp(end) >= 0 || !up && was.Cmp(end) <= 0 {
		return r.text(typ, was), !has
	}
	to := r.move(was, false, count, strings.EqualFold(n.Get("step"), "any"))
	if to == nil || has && to.Cmp(was) == 0 {
		return "", false
	}
	return r.text(typ, to), true
}

func ratOf(v int64) *big.Rat { return new(big.Rat).SetInt64(v) }

// ofFloat is the number that v is written as.
func ofFloat(v float64) *big.Rat {
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
	return r
}

func atLeastOne(x *big.Rat) *big.Rat {
	if x = round(x); x.Cmp(ratOf(1)) < 0 {
		return ratOf(1)
	}
	return x
}

func into(x *big.Rat, unit int64) bool { return new(big.Rat).Quo(x, ratOf(unit)).IsInt() }

func floor(x *big.Rat) *big.Int { return new(big.Int).Div(x.Num(), x.Denom()) }

func down(x *big.Rat) *big.Rat { return new(big.Rat).SetInt(floor(x)) }

func up(x *big.Rat) *big.Rat {
	x = down(new(big.Rat).Neg(x))
	return x.Neg(x)
}

// round is the nearest whole number, away from zero in the middle.
func round(x *big.Rat) *big.Rat {
	half := big.NewRat(1, 2)
	if x.Sign() < 0 {
		return up(half.Sub(x, half))
	}
	return down(half.Add(x, half))
}

// decimal writes x as Chromium writes the value of a number field, with 15
// digits where it isn't whole.
func decimal(x *big.Rat) string {
	if x.Sign() == 0 {
		return "0"
	}
	sign := ""
	if x.Sign() < 0 {
		sign, x = "-", new(big.Rat).Neg(x)
	}
	if s := x.Num().String(); x.IsInt() && len(s) <= 18 {
		return sign + s
	}
	digits := 15
	if x.IsInt() {
		digits = 18
	}
	s := new(big.Float).SetPrec(2200).SetRat(x).Text('e', digits-1)
	digit, exp, _ := strings.Cut(s, "e")
	at, _ := strconv.Atoi(exp)
	all := strings.TrimRight(strings.Replace(digit, ".", "", 1), "0")
	switch {
	case x.IsInt():
		if len(all) > 1 {
			all = all[:1] + "." + all[1:]
		}
		return sign + all + "e+" + strconv.Itoa(at)
	case at < -6:
		if len(all) > 1 {
			all = all[:1] + "." + all[1:]
		}
		return sign + all + "e" + strconv.Itoa(at)
	case at < 0:
		return sign + "0." + strings.Repeat("0", -at-1) + all
	case len(all) <= at+1:
		return sign + all + strings.Repeat("0", at+1-len(all))
	}
	return sign + all[:at+1] + "." + all[at+1:]
}

// AsDate is the value of the date or time field n in milliseconds since 1970.
func AsDate(n *dom.Node) (float64, bool) {
	t, ok := parseDate(Type(n), Value(n))
	return float64(t.UnixMilli()), ok
}

// AsNumber is the value of the input n as a script gets its number.
func AsNumber(n *dom.Node) (float64, bool) {
	x, ok := Number(Type(n), Value(n))
	if !ok {
		return 0, false
	}
	f, _ := x.Float64()
	return f, true
}

// SlidTo is the value nearest to v that the slider n can have.
func SlidTo(n *dom.Node, v float64) string {
	return decimal(RangeOf(n).Near(ofFloat(v)))
}
