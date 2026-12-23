package temporal

import (
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // the zones, also where there is no file of them
)

// Zone is a time zone: a named one, or a fixed offset from UTC.
type Zone struct {
	ID      string
	primary string
	loc     *time.Location // nil for a fixed offset
	off     int64          // nanoseconds
}

// UTC is the zone without an offset.
var UTC = &Zone{ID: "UTC", primary: "UTC", loc: time.UTC}

var zones = sync.OnceValue(func() map[string][2]string {
	m := map[string][2]string{}
	for _, l := range strings.Split(zoneNames, "\n") {
		n, p, ok := strings.Cut(l, "=")
		if !ok {
			p = n
		}
		m[asciiLower(n)] = [2]string{n, p}
	}
	return m
})

// ZoneNames lists the primary time zone names.
func ZoneNames() []string {
	var l []string
	for _, z := range zones() {
		if z[0] == z[1] {
			l = append(l, z[0])
		}
	}
	return l
}

// ZoneByID finds a time zone by its name in any case or by an offset such as
// +05:30.
func ZoneByID(id string) (*Zone, error) {
	if id != "" && (id[0] == '+' || id[0] == '-') {
		off, sub, rest, ok := offset(id)
		if !ok || sub || rest != "" {
			return nil, rangeErr("Invalid time zone: %s", id)
		}
		return &Zone{ID: FormatOffset(off), off: off}, nil
	}
	n, ok := zones()[asciiLower(id)]
	if !ok {
		return nil, rangeErr("Invalid time zone: %s", id)
	}
	if n[1] == "UTC" {
		return &Zone{ID: n[0], primary: "UTC", loc: time.UTC}, nil
	}
	loc, err := time.LoadLocation(n[0])
	if err != nil {
		return nil, rangeErr("Invalid time zone: %s", id)
	}
	return &Zone{ID: n[0], primary: n[1], loc: loc}, nil
}

// Equal reports whether two zones are the same, by whichever name.
func (z *Zone) Equal(y *Zone) bool {
	if z.loc == nil || y.loc == nil {
		return z.loc == nil && y.loc == nil && z.off == y.off
	}
	return z.primary == y.primary
}

func goTime(ns *big.Int) time.Time {
	s, n := new(big.Int).DivMod(ns, big.NewInt(nsSecond), new(big.Int))
	return time.Unix(s.Int64(), n.Int64())
}

// Offset is the zone's offset from UTC at an instant, in nanoseconds.
func (z *Zone) Offset(ns *big.Int) int64 {
	if z.loc == nil {
		return z.off
	}
	_, s := goTime(ns).In(z.loc).Zone()
	return int64(s) * nsSecond
}

// Local is the date and time in the zone at an instant.
func (z *Zone) Local(ns *big.Int) DateTime { return FromUTC(ns, z.Offset(ns)) }

func plus(n *big.Int, d int64) *big.Int { return new(big.Int).Add(n, big.NewInt(d)) }

// possible lists the instants at which the zone's clocks show dt: two when
// they are set back, none when they skip it.
func (z *Zone) possible(dt DateTime) ([]*big.Int, error) {
	utc := dt.UTC()
	offs := []int64{z.off}
	if z.loc != nil {
		offs[0] = z.Offset(plus(utc, -nsDay))
		if o := z.Offset(plus(utc, nsDay)); o != offs[0] {
			offs = append(offs, o)
		}
	}
	var l []*big.Int
	for _, o := range offs {
		n := plus(utc, -o)
		if z.loc != nil && z.Offset(n) != o {
			continue
		}
		if err := CheckInstant(n); err != nil {
			return nil, err
		}
		l = append(l, n)
	}
	if len(l) == 2 && l[0].Cmp(l[1]) > 0 {
		l[0], l[1] = l[1], l[0]
	}
	return l, nil
}

// Instant finds when the zone's clocks show dt. how is "compatible",
// "earlier", "later" or "reject".
func (z *Zone) Instant(dt DateTime, how string) (*big.Int, error) {
	if err := dt.checkDays(); err != nil {
		// The first and last day are only partly in range.
		if err := dt.Check(); err != nil {
			return nil, err
		}
	}
	l, err := z.possible(dt)
	if err != nil {
		return nil, err
	}
	return z.pick(l, dt, how)
}

func (z *Zone) pick(l []*big.Int, dt DateTime, how string) (*big.Int, error) {
	if len(l) == 1 {
		return l[0], nil
	}
	if how == "reject" {
		return nil, rangeErr("The time is skipped or repeated in this time zone")
	}
	if len(l) == 2 {
		if how == "later" {
			return l[1], nil
		}
		return l[0], nil
	}
	utc := dt.UTC()
	before, after := z.Offset(plus(utc, -nsDay)), z.Offset(plus(utc, nsDay))
	n := plus(utc, -before)
	if how == "earlier" {
		n = plus(utc, -after)
	}
	return n, CheckInstant(n)
}

// StartOfDay is the first instant of a date.
func (z *Zone) StartOfDay(d Date) (*big.Int, error) {
	dt := DateTime{Date: d}
	l, err := z.possible(dt)
	if err != nil {
		return nil, err
	}
	if len(l) > 0 {
		return l[0], nil
	}
	utc := dt.UTC()
	n := plus(utc, -z.Offset(plus(utc, -nsDay))) // after the clocks changed
	start, _ := goTime(n).In(z.loc).ZoneBounds()
	return plus(new(big.Int).Mul(big.NewInt(start.Unix()), big.NewInt(nsSecond)), 0), nil
}

// Transition is when the offset next changes after ns, or last changed
// before it. It returns nil if there is no such time.
func (z *Zone) Transition(ns *big.Int, next bool) *big.Int {
	if z.loc == nil {
		return nil
	}
	t := goTime(ns).In(z.loc)
	if !next {
		t = t.Add(-1)
	}
	for {
		start, end := t.ZoneBounds()
		at := end
		if !next {
			at = start
		}
		if at.IsZero() || at.Year() > 2500 {
			return nil
		}
		_, a := at.In(z.loc).Zone()
		_, b := at.Add(-1).In(z.loc).Zone()
		if a != b {
			n := new(big.Int).Mul(big.NewInt(at.Unix()), big.NewInt(nsSecond))
			if CheckInstant(n) != nil {
				return nil
			}
			return n
		}
		if t = at; !next {
			t = at.Add(-1)
		}
	}
}

// add moves an instant by a duration: the date by the calendar and the clock,
// then the time.
func (z *Zone) add(ns *big.Int, c *Calendar, d internal, constrain bool) (*big.Int, error) {
	if d.DateDuration.sign() != 0 {
		dt := z.Local(ns)
		date, err := c.Add(dt.Date, d.DateDuration, constrain)
		if err != nil {
			return nil, err
		}
		dt.Date = date
		if err = dt.Check(); err != nil {
			return nil, err
		}
		if ns, err = z.Instant(dt, "compatible"); err != nil {
			return nil, err
		}
	}
	r := new(big.Int).Add(ns, d.time)
	return r, CheckInstant(r)
}

// Offsets says what an offset given with a local time means.
type Offsets struct {
	Has     bool  // an offset was given
	Exact   bool  // it was Z: the time is UTC
	Ns      int64 // the offset
	Minutes bool  // it had no seconds, so it matches one that rounds to it
}

// Resolve finds the instant of a local time in the zone. A nil time is the
// start of the day. how is the disambiguation, use the offset option: "use",
// "prefer", "ignore" or "reject".
func (z *Zone) Resolve(d Date, t *Time, o Offsets, how, use string) (*big.Int, error) {
	if t == nil {
		return z.StartOfDay(d)
	}
	dt := DateTime{d, *t}
	if !o.Exact && (!o.Has || use == "ignore") {
		return z.Instant(dt, how)
	}
	if o.Exact || use == "use" {
		n := plus(dt.UTC(), -o.Ns)
		return n, CheckInstant(n)
	}
	if err := d.checkDays(); err != nil {
		return nil, err
	}
	l, err := z.possible(dt)
	if err != nil {
		return nil, err
	}
	utc := dt.UTC()
	for _, n := range l {
		off := new(big.Int).Sub(utc, n)
		if off.Int64() == o.Ns || o.Minutes && Round(off, big.NewInt(nsMinute), "halfExpand").Int64() == o.Ns {
			return n, nil
		}
	}
	if use == "reject" {
		return nil, rangeErr("The offset does not match the time zone")
	}
	return z.pick(l, dt, how)
}

// FormatOffset writes an offset as +HH:MM, with seconds if it has any.
func FormatOffset(ns int64) string {
	c := '+'
	if ns < 0 {
		c, ns = '-', -ns
	}
	s := fmt.Sprintf("%c%02d:%02d", c, ns/nsHour, ns/nsMinute%60)
	if ns%nsMinute != 0 {
		s += fmt.Sprintf(":%02d", ns/nsSecond%60) + fraction(ns%nsSecond, -1)
	}
	return s
}

// FormatOffsetMinutes rounds an offset to minutes first.
func FormatOffsetMinutes(ns int64) string {
	return FormatOffset(Round(big.NewInt(ns), big.NewInt(nsMinute), "halfExpand").Int64())
}
