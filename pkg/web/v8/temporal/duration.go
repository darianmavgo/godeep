package temporal

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// DateDuration is the part of a duration in days and longer units.
type DateDuration struct{ Years, Months, Weeks, Days int64 }

func (d DateDuration) sign() int {
	for _, v := range [...]int64{d.Years, d.Months, d.Weeks, d.Days} {
		if v != 0 {
			return sign64(v)
		}
	}
	return 0
}

func sign64(v int64) int {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	}
	return 0
}

// Duration holds whole numbers, indexed by Unit from Year to Nanosecond.
type Duration [10]float64

// internal is a duration as the arithmetic uses it: dates by unit, and the
// rest in nanoseconds.
type internal struct {
	DateDuration
	time *big.Int
}

func (d internal) sign() int {
	if s := d.DateDuration.sign(); s != 0 {
		return s
	}
	return d.time.Sign()
}

var maxTime = func() *big.Int { // 2^53 seconds
	n := new(big.Int).Lsh(big.NewInt(1), 53)
	return n.Mul(n, big.NewInt(nsSecond))
}()

// Sign is -1, 0 or 1.
func (d Duration) Sign() int {
	for _, v := range d {
		if v != 0 {
			return int(math.Copysign(1, v))
		}
	}
	return 0
}

func bigOf(f float64) *big.Int {
	n, _ := new(big.Float).SetFloat64(f).Int(nil)
	return n
}

// timeOf adds up the units from u on.
func (d Duration) timeOf(u Unit) *big.Int {
	n := new(big.Int)
	for ; u <= Nanosecond; u++ {
		if d[u] != 0 {
			n.Add(n, new(big.Int).Mul(bigOf(d[u]), big.NewInt(u.Nanos())))
		}
	}
	return n
}

// Check validates a duration and removes negative zeros.
func (d Duration) Check() (Duration, error) {
	s := d.Sign()
	bad := rangeErr("Invalid duration")
	for i, v := range d {
		if math.IsInf(v, 0) || math.IsNaN(v) || v < 0 && s > 0 || v > 0 && s < 0 {
			return d, bad
		}
		d[i] = v + 0
	}
	for _, v := range d[:Day] {
		if math.Abs(v) >= 1<<32 {
			return d, bad
		}
	}
	if d.timeOf(Day).CmpAbs(maxTime) >= 0 {
		return d, bad
	}
	return d, nil
}

// Negate flips the sign.
func (d Duration) Negate() Duration {
	for i, v := range d {
		d[i] = 0 - v
	}
	return d
}

// Abs drops the sign.
func (d Duration) Abs() Duration {
	if d.Sign() < 0 {
		return d.Negate()
	}
	return d
}

// Largest is the longest unit that is not zero.
func (d Duration) Largest() Unit {
	for u, v := range d {
		if v != 0 {
			return Unit(u)
		}
	}
	return Nanosecond
}

func (d Duration) date() DateDuration {
	return DateDuration{int64(d[Year]), int64(d[Month]), int64(d[Week]), int64(d[Day])}
}

func (d Duration) internal() internal { return internal{d.date(), d.timeOf(Hour)} }

// internal24 counts days as 24 hours of time.
func (d Duration) internal24() internal {
	r := internal{d.date(), d.timeOf(Day)}
	r.Days = 0
	return r
}

func checkTime(n *big.Int) error {
	if n.CmpAbs(maxTime) >= 0 {
		return rangeErr("Invalid duration")
	}
	return nil
}

// duration spreads the time over units from largest down.
func (d internal) duration(largest Unit) (Duration, error) {
	var r Duration
	n := new(big.Int).Set(d.time)
	days := new(big.Int)
	for u := max(largest, Day); u <= Nanosecond; u++ {
		var q *big.Int
		q, n = new(big.Int).QuoRem(n, big.NewInt(u.Nanos()), new(big.Int))
		if u == Day {
			days = q
			continue
		}
		r[u], _ = new(big.Float).SetInt(q).Float64()
	}
	r[Year], r[Month], r[Week] = float64(d.Years), float64(d.Months), float64(d.Weeks)
	r[Day], _ = new(big.Float).SetInt(days.Add(days, big.NewInt(d.Days))).Float64()
	return r.Check()
}

// Add adds two durations without calendar units.
func (d Duration) Add(e Duration) (Duration, error) {
	largest := Larger(d.Largest(), e.Largest())
	if largest.Calendar() {
		return d, rangeErr("Cannot add durations with years, months or weeks")
	}
	n := d.timeOf(Day)
	n.Add(n, e.timeOf(Day))
	if err := checkTime(n); err != nil {
		return d, err
	}
	return internal{time: n}.duration(largest)
}

// Relative is the start that calendar units are measured from: a date, or an
// instant in a time zone if Zone is set.
type Relative struct {
	Cal  *Calendar
	Date Date
	Zone *Zone
	Ns   *big.Int
}

// Compare orders two durations. rel may be nil.
func (d Duration) Compare(e Duration, rel *Relative) (int, error) {
	if d == e {
		return 0, nil
	}
	a, b := d.Largest(), e.Largest()
	if rel != nil && rel.Zone != nil && (a.Date() || b.Date()) {
		x, err := rel.Zone.add(rel.Ns, rel.Cal, d.internal(), true)
		if err != nil {
			return 0, err
		}
		y, err := rel.Zone.add(rel.Ns, rel.Cal, e.internal(), true)
		if err != nil {
			return 0, err
		}
		return x.Cmp(y), nil
	}
	total := func(d Duration) (*big.Int, error) {
		days := int64(d[Day])
		if a.Calendar() || b.Calendar() {
			if rel == nil {
				return nil, rangeErr("relativeTo is required to compare years, months or weeks")
			}
			u := d.date()
			u.Days = 0
			later, err := rel.Cal.Add(rel.Date, u, true)
			if err != nil {
				return nil, err
			}
			days += int64(later.Days() - rel.Date.Days())
		}
		n := d.timeOf(Hour)
		n.Add(n, new(big.Int).Mul(big.NewInt(days), bigDay))
		return n, checkTime(n)
	}
	x, err := total(d)
	if err != nil {
		return 0, err
	}
	y, err := total(e)
	if err != nil {
		return 0, err
	}
	return x.Cmp(y), nil
}

// Rounding says how the difference of two times is expressed.
type Rounding struct {
	Largest, Smallest Unit
	Increment         int
	Mode              Mode
}

// exact reports whether nothing needs rounding.
func (r Rounding) exact(smallest Unit) bool { return r.Smallest == smallest && r.Increment == 1 }

// step is the multiple of nanoseconds to round to; a billion days don't fit an
// int64.
func (r Rounding) step() *big.Int {
	return new(big.Int).Mul(big.NewInt(int64(r.Increment)), big.NewInt(r.Smallest.Nanos()))
}

// frame is where a difference starts and ends, for rounding it.
type frame struct {
	start        DateTime
	zone         *Zone // nil for plain times
	cal          *Calendar
	origin, dest *big.Int
	dates        bool // the first day a PlainDate can be has no midnight that a PlainDateTime can be
}

// at is the time a date duration after the start.
func (f *frame) at(d Date) (*big.Int, error) {
	dt := DateTime{d, f.start.Time}
	if f.zone != nil {
		return f.zone.Instant(dt, "compatible")
	}
	if !f.dates {
		if err := dt.Check(); err != nil {
			return nil, err
		}
	}
	return dt.UTC(), nil
}

func (f *frame) after(u DateDuration) (*big.Int, error) {
	d, err := f.cal.Add(f.start.Date, u, true)
	if err != nil {
		return nil, err
	}
	return f.at(d)
}

type nudged struct {
	d        internal
	ns       *big.Int
	expanded bool
}

// nudgeCalendar rounds to a unit whose length depends on where it starts.
// total is the exact length in that unit.
func (f *frame) nudgeCalendar(d internal, sign int, inc int, u Unit, m Mode) (r nudged, total *big.Rat, err error) {
	step := int64(inc * sign)
	trunc := func(v int64) int64 { return v / int64(inc) * int64(inc) }
	var base int64
	var with func(v int64) DateDuration
	switch u {
	case Year:
		base = d.Years
		with = func(v int64) DateDuration { return DateDuration{Years: v} }
	case Month:
		base = d.Months
		with = func(v int64) DateDuration { return DateDuration{Years: d.Years, Months: v} }
	case Week:
		start, err := f.cal.Add(f.start.Date, DateDuration{Years: d.Years, Months: d.Months}, true)
		if err != nil {
			return r, nil, err
		}
		end := start.AddDays(int(d.Days))
		if err = end.check(); err != nil {
			return r, nil, err
		}
		base = d.Weeks + ISO.Until(start, end, Week).Weeks
		with = func(v int64) DateDuration { return DateDuration{Years: d.Years, Months: d.Months, Weeks: v} }
	default:
		base = d.Days
		with = func(v int64) DateDuration {
			return DateDuration{Years: d.Years, Months: d.Months, Weeks: d.Weeks, Days: v}
		}
	}
	r1 := trunc(base)
	var start, end *big.Int
	window := func() error {
		var err error
		if start = f.origin; with(r1) != (DateDuration{}) {
			if start, err = f.after(with(r1)); err != nil {
				return err
			}
		}
		end, err = f.after(with(r1 + step))
		return err
	}
	inside := func() bool { return start.Cmp(f.dest)*sign <= 0 && f.dest.Cmp(end)*sign <= 0 }
	if err = window(); err != nil {
		return r, nil, err
	}
	if !inside() {
		r1 += step
		if err = window(); err != nil {
			return r, nil, err
		}
		r.expanded = true
	}
	span := new(big.Int).Sub(end, start)
	if span.Sign() == 0 || !inside() {
		return r, nil, rangeErr("Cannot round the duration in this time zone")
	}
	part := new(big.Int).Sub(f.dest, start)
	total = new(big.Rat).SetFrac(part, span)
	total.Mul(total, new(big.Rat).SetInt64(step))
	total.Add(total, new(big.Rat).SetInt64(r1))
	part.Abs(part)
	span.Abs(span)
	up := part.Cmp(span) == 0 || part.Sign() != 0 && m.up(sign < 0, new(big.Int).Lsh(part, 1).Cmp(span), r1/int64(inc)%2 != 0)
	r.d.time = new(big.Int)
	if up {
		r.d.DateDuration, r.ns, r.expanded = with(r1+step), end, true
	} else {
		r.d.DateDuration, r.ns = with(r1), start
	}
	return r, total, nil
}

// nudgeZoned rounds the time of day, which may reach into the next day of a
// time zone.
func (f *frame) nudgeZoned(d internal, sign int, inc int, u Unit, m Mode) (r nudged, err error) {
	date, err := f.cal.Add(f.start.Date, d.DateDuration, true)
	if err != nil {
		return r, err
	}
	start, err := f.at(date)
	if err != nil {
		return r, err
	}
	end, err := f.at(date.AddDays(sign))
	if err != nil {
		return r, err
	}
	span := new(big.Int).Sub(end, start)
	if span.Sign() != sign {
		return r, rangeErr("Cannot round the duration in this time zone")
	}
	step := Rounding{Smallest: u, Increment: inc}.step()
	n := Round(d.time, step, m)
	beyond := new(big.Int).Sub(n, span)
	r.d = d
	if beyond.Sign() != -sign {
		r.expanded = true
		r.d.Days += int64(sign)
		n = Round(beyond, step, m)
		r.ns = new(big.Int).Add(n, end)
	} else {
		r.ns = new(big.Int).Add(n, start)
	}
	r.d.time = n
	return r, nil
}

// nudgeTime rounds days of 24 hours and time.
func (f *frame) nudgeTime(d internal, o Rounding) (r nudged) {
	n := new(big.Int).Add(d.time, new(big.Int).Mul(big.NewInt(d.Days), bigDay))
	to := Round(n, o.step(), o.Mode)
	diff := new(big.Int).Sub(to, n)
	whole, rounded := new(big.Int).Quo(n, bigDay), new(big.Int).Quo(to, bigDay)
	r.expanded = new(big.Int).Sub(rounded, whole).Sign() == n.Sign()
	r.ns = diff.Add(diff, f.dest)
	r.d = d
	r.d.Days, r.d.time = 0, to
	if o.Largest.Date() {
		r.d.Days = rounded.Int64()
		r.d.time = new(big.Int).Rem(to, bigDay)
	}
	return r
}

// round rounds the difference d of f's ends.
func (f *frame) round(d internal, o Rounding) (internal, error) {
	sign := 1
	if d.sign() < 0 {
		sign = -1
	}
	var r nudged
	var err error
	switch {
	case o.Smallest.Calendar() || f.zone != nil && o.Smallest == Day:
		r, _, err = f.nudgeCalendar(d, sign, o.Increment, o.Smallest, o.Mode)
	case f.zone != nil:
		r, err = f.nudgeZoned(d, sign, o.Increment, o.Smallest, o.Mode)
	default:
		r = f.nudgeTime(d, o)
	}
	if err != nil || !r.expanded || o.Smallest == Week {
		return r.d, err
	}
	// The rounding may have completed a longer unit.
	for u := Larger(o.Smallest, Day) - 1; u >= o.Largest; u-- {
		if u == Week && o.Largest != Week {
			continue
		}
		var end DateDuration
		switch u {
		case Year:
			end = DateDuration{Years: r.d.Years + int64(sign)}
		case Month:
			end = DateDuration{Years: r.d.Years, Months: r.d.Months + int64(sign)}
		default:
			end = DateDuration{Years: r.d.Years, Months: r.d.Months, Weeks: r.d.Weeks + int64(sign)}
		}
		ns, err := f.after(end)
		if err != nil {
			break // it would end after the last date there is
		}
		if r.ns.Cmp(ns) == -sign {
			break
		}
		r.d = internal{end, new(big.Int)}
	}
	return r.d, nil
}

func ratFloat(r *big.Rat) float64 {
	f, _ := r.Float64()
	return f
}

// total is the difference d of f's ends in one unit.
func (f *frame) total(d internal, u Unit) (float64, error) {
	if u.Calendar() || f.zone != nil && u == Day {
		sign := 1
		if d.sign() < 0 {
			sign = -1
		}
		_, t, err := f.nudgeCalendar(d, sign, 1, u, "trunc")
		if err != nil {
			return 0, err
		}
		return ratFloat(t), nil
	}
	n := new(big.Int).Add(d.time, new(big.Int).Mul(big.NewInt(d.Days), bigDay))
	return ratFloat(new(big.Rat).SetFrac(n, big.NewInt(u.Nanos()))), nil
}

func diffDateTime(a, b DateTime, c *Calendar, largest Unit) internal {
	n := b.Nanos() - a.Nanos()
	end := b.Date
	if s := sign64(n); s != 0 && s == a.Date.Compare(b.Date) {
		end = end.AddDays(s)
		n -= int64(s) * nsDay
	}
	r := internal{c.Until(a.Date, end, Larger(Day, largest)), big.NewInt(n)}
	if !largest.Date() {
		r.time.Add(r.time, new(big.Int).Mul(big.NewInt(r.Days), bigDay))
		r.Days = 0
	}
	return r
}

func plainFrame(a, b DateTime, c *Calendar) (*frame, error) {
	if err := a.Check(); err != nil {
		return nil, err
	}
	if err := b.Check(); err != nil {
		return nil, err
	}
	return &frame{start: a, cal: c, origin: a.UTC(), dest: b.UTC()}, nil
}

func dateFrame(a, b Date, c *Calendar) *frame {
	x, y := DateTime{Date: a}, DateTime{Date: b}
	return &frame{start: x, cal: c, origin: x.UTC(), dest: y.UTC(), dates: true}
}

func untilDateTime(a, b DateTime, c *Calendar, o Rounding) (internal, error) {
	if a == b {
		return internal{time: new(big.Int)}, nil
	}
	f, err := plainFrame(a, b, c)
	if err != nil {
		return internal{}, err
	}
	d := diffDateTime(a, b, c, o.Largest)
	if o.exact(Nanosecond) {
		return d, nil
	}
	return f.round(d, o)
}

// UntilDateTime is the time from a to b.
func UntilDateTime(a, b DateTime, c *Calendar, o Rounding) (Duration, error) {
	d, err := untilDateTime(a, b, c, o)
	if err != nil {
		return Duration{}, err
	}
	return d.duration(o.Largest)
}

// UntilDate is the time from a to b in days or longer units.
func UntilDate(a, b Date, c *Calendar, o Rounding) (Duration, error) {
	if a == b {
		return Duration{}, nil
	}
	d := internal{c.Until(a, b, o.Largest), new(big.Int)}
	if !o.exact(Day) {
		var err error
		if d, err = dateFrame(a, b, c).round(d, o); err != nil {
			return Duration{}, err
		}
	}
	return d.duration(Day)
}

// UntilMonth is the time from the month that starts at a to that at b.
func UntilMonth(a, b Date, c *Calendar, o Rounding) (Duration, error) {
	if a == b {
		return Duration{}, nil
	}
	if err := a.check(); err != nil {
		return Duration{}, err
	}
	if err := b.check(); err != nil {
		return Duration{}, err
	}
	d := internal{c.Until(a, b, o.Largest), new(big.Int)}
	d.Days = 0
	if !o.exact(Month) {
		var err error
		if d, err = dateFrame(a, b, c).round(d, o); err != nil {
			return Duration{}, err
		}
	}
	return d.duration(Day)
}

// UntilTime is the time from a to b on one day.
func UntilTime(a, b Time, o Rounding) (Duration, error) {
	n := Round(big.NewInt(b.Nanos()-a.Nanos()), o.step(), o.Mode)
	return internal{time: n}.duration(o.Largest)
}

// UntilInstant is the time from a to b in hours or shorter units.
func UntilInstant(a, b *big.Int, o Rounding) (Duration, error) {
	n := Round(new(big.Int).Sub(b, a), o.step(), o.Mode)
	return internal{time: n}.duration(o.Largest)
}

func diffZoned(a, b *big.Int, z *Zone, c *Calendar, largest Unit) (internal, error) {
	if a.Cmp(b) == 0 {
		return internal{time: new(big.Int)}, nil
	}
	start, end := z.Local(a), z.Local(b)
	if start.Date == end.Date {
		return internal{time: new(big.Int).Sub(b, a)}, nil
	}
	sign := b.Cmp(a)
	most, back := 1, 0
	if sign > 0 {
		most = 2
	}
	if sign64(end.Nanos()-start.Nanos()) == -sign {
		back++
	}
	for ; back <= most; back++ {
		mid := DateTime{end.Date.AddDays(-back * sign), start.Time}
		ns, err := z.Instant(mid, "compatible")
		if err != nil {
			return internal{}, err
		}
		if n := new(big.Int).Sub(b, ns); n.Sign() != -sign {
			return internal{c.Until(start.Date, mid.Date, Larger(largest, Day)), n}, nil
		}
	}
	return internal{}, rangeErr("Cannot measure the time between these dates in this time zone")
}

func untilZoned(a, b *big.Int, z *Zone, c *Calendar, o Rounding) (internal, error) {
	if !o.Largest.Date() {
		n := new(big.Int).Sub(b, a)
		return internal{time: Round(n, o.step(), o.Mode)}, nil
	}
	d, err := diffZoned(a, b, z, c, o.Largest)
	if err != nil || o.exact(Nanosecond) {
		return d, err
	}
	return (&frame{start: z.Local(a), zone: z, cal: c, origin: a, dest: b}).round(d, o)
}

// UntilZoned is the time from a to b in a time zone.
func UntilZoned(a, b *big.Int, z *Zone, c *Calendar, o Rounding) (Duration, error) {
	if a.Cmp(b) == 0 {
		return Duration{}, nil
	}
	d, err := untilZoned(a, b, z, c, o)
	if err != nil {
		return Duration{}, err
	}
	return d.duration(max(o.Largest, Hour))
}

// target moves rel's date by d, counting days as 24 hours.
func (d Duration) target(rel *Relative) (DateTime, error) {
	in := d.internal24()
	t, days := Time{}.Add(in.time)
	in.Days = days
	date, err := rel.Cal.Add(rel.Date, in.DateDuration, true)
	return DateTime{date, t}, err
}

// Round rounds and balances a duration. rel may be nil.
func (d Duration) Round(o Rounding, rel *Relative) (Duration, error) {
	switch {
	case rel != nil && rel.Zone != nil:
		end, err := rel.Zone.add(rel.Ns, rel.Cal, d.internal(), true)
		if err != nil {
			return d, err
		}
		r, err := untilZoned(rel.Ns, end, rel.Zone, rel.Cal, o)
		if err != nil {
			return d, err
		}
		return r.duration(max(o.Largest, Hour))
	case rel != nil:
		end, err := d.target(rel)
		if err != nil {
			return d, err
		}
		return UntilDateTime(DateTime{Date: rel.Date}, end, rel.Cal, o)
	}
	if d.Largest().Calendar() || o.Largest.Calendar() {
		return d, rangeErr("relativeTo is required to round years, months or weeks")
	}
	n := Round(d.timeOf(Day), o.step(), o.Mode)
	if err := checkTime(n); err != nil {
		return d, err
	}
	return internal{time: n}.duration(o.Largest)
}

// Total is the duration in one unit. rel may be nil.
func (d Duration) Total(u Unit, rel *Relative) (float64, error) {
	switch {
	case rel != nil && rel.Zone != nil:
		end, err := rel.Zone.add(rel.Ns, rel.Cal, d.internal(), true)
		if err != nil {
			return 0, err
		}
		if !u.Date() {
			return ratFloat(new(big.Rat).SetFrac(new(big.Int).Sub(end, rel.Ns), big.NewInt(u.Nanos()))), nil
		}
		diff, err := diffZoned(rel.Ns, end, rel.Zone, rel.Cal, u)
		if err != nil {
			return 0, err
		}
		return (&frame{start: rel.Zone.Local(rel.Ns), zone: rel.Zone, cal: rel.Cal, origin: rel.Ns, dest: end}).total(diff, u)
	case rel != nil:
		start := DateTime{Date: rel.Date}
		end, err := d.target(rel)
		if err != nil || start == end {
			return 0, err
		}
		f, err := plainFrame(start, end, rel.Cal)
		if err != nil {
			return 0, err
		}
		return f.total(diffDateTime(start, end, rel.Cal, u), u)
	}
	if d.Largest().Calendar() || u.Calendar() {
		return 0, rangeErr("relativeTo is required to total years, months or weeks")
	}
	return ratFloat(new(big.Rat).SetFrac(d.timeOf(Day), big.NewInt(u.Nanos()))), nil
}

// AddTo moves a date by a duration: the time counts as whole days.
func (d Duration) AddTo(a Date, c *Calendar, constrain bool) (Date, error) {
	in := d.internal()
	in.Days += new(big.Int).Quo(in.time, bigDay).Int64()
	return c.Add(a, in.DateDuration, constrain)
}

// AddToMonth moves a month by a duration.
func (d Duration) AddToMonth(a Date, c *Calendar, constrain bool) (Date, error) {
	if d[Week] != 0 || d[Day] != 0 || d.timeOf(Hour).Sign() != 0 {
		return a, rangeErr("Only years and months can be added to a PlainYearMonth")
	}
	if err := a.check(); err != nil {
		return a, err
	}
	r, err := c.Add(a, d.date(), constrain)
	if err == nil {
		err = r.CheckMonth()
	}
	return r, err
}

// AddToDateTime moves a date and time by a duration.
func (d Duration) AddToDateTime(a DateTime, c *Calendar, constrain bool) (DateTime, error) {
	in := d.internal()
	t, days := a.Time.Add(in.time)
	in.Days += days
	date, err := c.Add(a.Date, in.DateDuration, constrain)
	r := DateTime{date, t}
	if err == nil {
		err = r.Check()
	}
	return r, err
}

// AddToTime moves a time of day by a duration, around midnight if needed.
func (d Duration) AddToTime(t Time) Time {
	t, _ = t.Add(d.timeOf(Hour))
	return t
}

// AddToInstant moves an instant by a duration without days.
func (d Duration) AddToInstant(n *big.Int) (*big.Int, error) {
	if d.Largest().Date() {
		return nil, rangeErr("Only hours and shorter units can be added to an Instant")
	}
	r := new(big.Int).Add(n, d.timeOf(Hour))
	return r, CheckInstant(r)
}

// AddToZoned moves an instant by a duration in a time zone.
func (d Duration) AddToZoned(n *big.Int, z *Zone, c *Calendar, constrain bool) (*big.Int, error) {
	return z.add(n, c, d.internal(), constrain)
}

// Precision is how much of the seconds a string shows: digits is the number
// of decimals, -1 for as many as needed, or -2 to stop at the minute.
type Precision struct {
	Digits    int
	Unit      Unit
	Increment int
}

func fraction(ns int64, digits int) string {
	if digits == 0 || digits < 0 && ns == 0 {
		return ""
	}
	s := strconv.FormatInt(1e9+ns, 10)[1:]
	if digits < 0 {
		return "." + strings.TrimRight(s, "0")
	}
	return "." + s[:digits]
}

// Format writes a duration in ISO 8601 form.
func (d Duration) Format(digits int) string {
	var b strings.Builder
	if d.Sign() < 0 {
		b.WriteByte('-')
	}
	b.WriteByte('P')
	put := func(u Unit, c byte) {
		if d[u] != 0 {
			b.WriteString(bigOf(math.Abs(d[u])).String())
			b.WriteByte(c)
		}
	}
	put(Year, 'Y')
	put(Month, 'M')
	put(Week, 'W')
	put(Day, 'D')
	n := d.timeOf(Second)
	n.Abs(n)
	sec, ns := new(big.Int).QuoRem(n, big.NewInt(nsSecond), new(big.Int))
	zero := d.Largest() >= Second
	hm := d[Hour] != 0 || d[Minute] != 0
	secs := n.Sign() != 0 || zero || digits >= 0
	if hm || secs {
		b.WriteByte('T')
		put(Hour, 'H')
		put(Minute, 'M')
		if secs {
			b.WriteString(sec.String())
			b.WriteString(fraction(ns.Int64(), digits))
			b.WriteByte('S')
		}
	}
	return b.String()
}

// FormatRounded rounds the seconds first.
func (d Duration) FormatRounded(p Precision, m Mode) (string, error) {
	if p.Unit != Nanosecond || p.Increment != 1 {
		largest := Larger(d.Largest(), Second)
		in := d.internal()
		in.time = Round(in.time, big.NewInt(int64(p.Increment)*p.Unit.Nanos()), m)
		if err := checkTime(in.time); err != nil {
			return "", err
		}
		var err error
		if d, err = in.duration(largest); err != nil {
			return "", err
		}
	}
	return d.Format(p.Digits), nil
}
