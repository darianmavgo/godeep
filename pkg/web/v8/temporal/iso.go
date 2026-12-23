// Package temporal implements the date and time arithmetic of JavaScript's
// Temporal: ISO dates and times, calendars, durations, time zones, rounding
// and the string formats. It knows nothing of JavaScript values; pkg/web/v8
// binds it to them.
package temporal

import (
	"fmt"
	"math/big"
)

// Error is a failed operation: a TypeError if Type is set, else a RangeError.
type Error struct {
	Type bool
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func rangeErr(f string, a ...any) error { return &Error{Msg: fmt.Sprintf(f, a...)} }
func typeErr(f string, a ...any) error  { return &Error{Type: true, Msg: fmt.Sprintf(f, a...)} }

// Date is a day in the ISO 8601 calendar.
type Date struct{ Year, Month, Day int }

// Time is a time of day.
type Time struct{ Hour, Minute, Second, Ms, Us, Ns int }

// DateTime is a date with a time and no time zone.
type DateTime struct {
	Date
	Time
}

const (
	nsSecond = int64(1e9)
	nsMinute = 60 * nsSecond
	nsHour   = 60 * nsMinute
	nsDay    = 24 * nsHour
	// maxDays is how far an instant may be from the epoch.
	maxDays = 100000000
)

var (
	bigDay     = big.NewInt(nsDay)
	maxInstant = new(big.Int).Mul(big.NewInt(maxDays), bigDay)
)

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func floorMod(a, b int) int { return a - floorDiv(a, b)*b }

func floorDiv64(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func cmp(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// DaysInMonth is the length of an ISO month.
func DaysInMonth(y, m int) int {
	switch m {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if isLeap(y) {
			return 29
		}
		return 28
	}
	return 31
}

// Days counts the days from 1970-01-01. The month may be out of range.
func (d Date) Days() int {
	m := d.Month - 1
	y := d.Year + floorDiv(m, 12)
	m = floorMod(m, 12) + 1
	if m <= 2 {
		y--
		m += 12
	}
	return 365*y + floorDiv(y, 4) - floorDiv(y, 100) + floorDiv(y, 400) + (153*(m-3)+2)/5 + d.Day - 1 - 719468
}

// DateOf is the inverse of Days.
func DateOf(days int) Date {
	z := days + 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	y, m := yoe+era*400, mp+3
	if m > 12 {
		m -= 12
		y++
	}
	return Date{y, m, doy - (153*mp+2)/5 + 1}
}

// Compare orders two dates.
func (d Date) Compare(e Date) int {
	if c := cmp(d.Year, e.Year); c != 0 {
		return c
	}
	if c := cmp(d.Month, e.Month); c != 0 {
		return c
	}
	return cmp(d.Day, e.Day)
}

func (d Date) valid() bool {
	return d.Month >= 1 && d.Month <= 12 && d.Day >= 1 && d.Day <= DaysInMonth(d.Year, d.Month)
}

// AddDays moves a date by n days.
func (d Date) AddDays(n int) Date { return DateOf(d.Days() + n) }

// Weekday is 1 for Monday to 7 for Sunday.
func (d Date) Weekday() int { return floorMod(d.Days()+3, 7) + 1 }

// YearDay counts from 1.
func (d Date) YearDay() int { return d.Days() - Date{d.Year, 1, 1}.Days() + 1 }

// Week is the ISO 8601 week and the year it belongs to.
func (d Date) Week() (year, week int) {
	thu := d.AddDays(4 - d.Weekday())
	return thu.Year, (thu.YearDay()-1)/7 + 1
}

// NewDate checks a date. With constrain the month and day are clamped.
func NewDate(y, m, d int, constrain bool) (Date, error) {
	r := Date{y, m, d}
	if constrain {
		r.Month = min(max(m, 1), 12)
		r.Day = min(max(d, 1), DaysInMonth(y, r.Month))
	} else if !r.valid() {
		return r, rangeErr("Invalid date: %d-%d-%d", y, m, d)
	}
	return r, r.check()
}

// check reports whether PlainDate can represent d.
func (d Date) check() error {
	if d.Year < -271821 || d.Year > 275760 || d.Days() < -maxDays-1 || d.Days() > maxDays {
		return rangeErr("Date is outside the supported range")
	}
	return nil
}

// CheckMonth reports whether PlainYearMonth can represent d's month.
func (d Date) CheckMonth() error {
	if c := (Date{d.Year, d.Month, 1}); c.Compare(Date{-271821, 4, 1}) < 0 || c.Compare(Date{275760, 9, 1}) > 0 {
		return rangeErr("Year and month are outside the supported range")
	}
	return nil
}

// NewTime checks a time of day. With constrain the fields are clamped.
func NewTime(v [6]float64, constrain bool) (Time, error) {
	var n [6]int
	for i, f := range v {
		hi := [6]float64{23, 59, 59, 999, 999, 999}[i]
		if f < 0 || f > hi {
			if !constrain {
				return Time{}, rangeErr("Invalid time")
			}
			f = min(max(f, 0), hi)
		}
		n[i] = int(f)
	}
	return Time{n[0], n[1], n[2], n[3], n[4], n[5]}, nil
}

// Nanos is the time since midnight.
func (t Time) Nanos() int64 {
	return int64(t.Hour)*nsHour + int64(t.Minute)*nsMinute + int64(t.Second)*nsSecond + int64(t.Ms)*1e6 + int64(t.Us)*1e3 + int64(t.Ns)
}

// TimeOf splits a time since midnight.
func TimeOf(n int64) Time {
	return Time{int(n / nsHour), int(n / nsMinute % 60), int(n / nsSecond % 60), int(n / 1e6 % 1000), int(n / 1e3 % 1000), int(n % 1000)}
}

// Compare orders two times of day.
func (t Time) Compare(u Time) int {
	switch a, b := t.Nanos(), u.Nanos(); {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Add moves a time by n nanoseconds; days counts the midnights passed.
func (t Time) Add(n *big.Int) (r Time, days int64) {
	d, m := new(big.Int).DivMod(new(big.Int).Add(big.NewInt(t.Nanos()), n), bigDay, new(big.Int))
	return TimeOf(m.Int64()), d.Int64()
}

// Compare orders two dates with times.
func (a DateTime) Compare(b DateTime) int {
	if c := a.Date.Compare(b.Date); c != 0 {
		return c
	}
	return a.Time.Compare(b.Time)
}

// UTC is the time in nanoseconds from the epoch if a is read as UTC.
func (a DateTime) UTC() *big.Int {
	n := new(big.Int).Mul(big.NewInt(int64(a.Days())), bigDay)
	return n.Add(n, big.NewInt(a.Nanos()))
}

// Check reports whether PlainDateTime can represent a.
func (a DateTime) Check() error {
	if n := a.Days(); n < -maxDays-1 || n > maxDays || n == -maxDays-1 && a.Nanos() == 0 {
		return rangeErr("Date and time are outside the supported range")
	}
	return nil
}

// checkDays is the narrower limit for times that must become instants.
func (d Date) checkDays() error {
	if n := d.Days(); n < -maxDays || n > maxDays {
		return rangeErr("Date is outside the supported range")
	}
	return nil
}

// CheckInstant reports whether n nanoseconds from the epoch is a valid time.
func CheckInstant(n *big.Int) error {
	if n.CmpAbs(maxInstant) > 0 {
		return rangeErr("Time value is outside the supported range")
	}
	return nil
}

// FromUTC splits nanoseconds from the epoch, shifted by off nanoseconds.
func FromUTC(n *big.Int, off int64) DateTime {
	d, m := new(big.Int).DivMod(new(big.Int).Add(n, big.NewInt(off)), bigDay, new(big.Int))
	return DateTime{DateOf(int(d.Int64())), TimeOf(m.Int64())}
}

// Unit is a unit of time, from the longest to the shortest.
type Unit int

const (
	Year Unit = iota
	Month
	Week
	Day
	Hour
	Minute
	Second
	Millisecond
	Microsecond
	Nanosecond
	Auto
	NoUnit
)

var unitNames = [...]string{"year", "month", "week", "day", "hour", "minute", "second", "millisecond", "microsecond", "nanosecond", "auto"}

func (u Unit) String() string { return unitNames[u] }

// ParseUnit reads a unit's singular or plural name.
func ParseUnit(s string) (Unit, bool) {
	for i, n := range unitNames {
		if s == n || s == n+"s" && Unit(i) != Auto {
			return Unit(i), true
		}
	}
	return NoUnit, false
}

// Date reports whether u is a day or longer, Calendar whether its length
// depends on the calendar.
func (u Unit) Date() bool     { return u <= Day }
func (u Unit) Calendar() bool { return u <= Week }

// Nanos is the length of a day or a shorter unit.
func (u Unit) Nanos() int64 {
	return [...]int64{0, 0, 0, nsDay, nsHour, nsMinute, nsSecond, 1e6, 1e3, 1}[u]
}

// Larger is the longer of two units.
func Larger(a, b Unit) Unit { return min(a, b) }

// MaxIncrement is the number of u in the next longer unit, 0 if any
// rounding increment is allowed.
func (u Unit) MaxIncrement() int {
	return [...]int{0, 0, 0, 0, 24, 60, 60, 1000, 1000, 1000}[u]
}

// CheckIncrement checks a rounding increment against the number it must
// divide.
func CheckIncrement(n, dividend int, inclusive bool) error {
	hi := dividend
	if !inclusive {
		hi = max(dividend-1, 1)
	}
	if n > hi || dividend%n != 0 {
		return rangeErr("roundingIncrement value is out of range.")
	}
	return nil
}
