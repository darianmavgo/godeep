package v8

import (
	"cmp"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/temporal"
	"godeep/pkg/web/v8/value"
)

// The states of Temporal's objects.
type (
	tInstant struct{ ns *big.Int }
	tZoned   struct {
		ns   *big.Int
		zone *temporal.Zone
		cal  *temporal.Calendar
	}
	tDate struct {
		d   temporal.Date
		cal *temporal.Calendar
	}
	tDateTime struct {
		dt  temporal.DateTime
		cal *temporal.Calendar
	}
	tTime  struct{ t temporal.Time }
	tMonth struct {
		d   temporal.Date
		cal *temporal.Calendar
	}
	tMonthDay struct {
		d   temporal.Date
		cal *temporal.Calendar
	}
	tDuration struct{ d temporal.Duration }
)

func (z *tZoned) local() temporal.DateTime { return z.zone.Local(z.ns) }

// tClass is one of Temporal's constructors.
type tClass struct {
	iso   *Isolate
	name  string
	proto *value.Object
	own   *value.Object // the constructor's properties
}

type temporalClasses struct {
	instant, zoned, date, dateTime, time, month, monthDay, duration *tClass
}

// temporalErr makes a JavaScript exception of an error of package temporal.
func (iso *Isolate) temporalErr(err error) error {
	if e, ok := err.(*temporal.Error); ok {
		if e.Type {
			return iso.throw("TypeError", "%s", e.Msg)
		}
		return iso.throw("RangeError", "%s", e.Msg)
	}
	return err
}

func (c *tClass) make(data any) V {
	o := c.iso.newObj(c.proto)
	o.Data = data
	return value.FromObject(o)
}

// result makes an object of c unless err is set.
func (c *tClass) result(data any, err error) (V, error) {
	if err != nil {
		return V{}, c.iso.temporalErr(err)
	}
	return c.make(data), nil
}

// slot is the state of a Temporal object, or nil.
func slot(v V) any {
	if v.Kind() != value.KindObject {
		return nil
	}
	switch v.Obj().Data.(type) {
	case *tInstant, *tZoned, *tDate, *tDateTime, *tTime, *tMonth, *tMonthDay, *tDuration:
		return v.Obj().Data
	}
	return nil
}

func tSelf[T any](c *tClass, name string, v V) (*T, error) {
	if x, ok := slot(v).(*T); ok {
		return x, nil
	}
	return nil, c.iso.incompatible("Temporal."+c.name+".prototype."+name, v)
}

func tMethod[T any](c *tClass, name string, n int, f func(ctx Ctx, x *T, a []V) (V, error)) {
	c.iso.method(c.proto, name, n, func(ctx Ctx, this V, a []V) (V, error) {
		x, err := tSelf[T](c, name, this)
		if err != nil {
			return V{}, err
		}
		v, err := f(ctx, x, a)
		return v, c.iso.temporalErr(err)
	})
}

func tGetter[T any](c *tClass, name string, f func(x *T) V) {
	c.iso.getter(c.proto, name, name, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := tSelf[T](c, name, this)
		if err != nil {
			return V{}, err
		}
		return f(x), nil
	})
}

// --- Numbers, options ---

// smallInt converts a whole number; one that is too large for any date stays so.
func smallInt(f float64) int { return int(max(min(f, 1<<53), -1<<53)) }

// whole is ToIntegerWithTruncation.
func (iso *Isolate) whole(ctx Ctx, v V) (float64, error) {
	f, err := ignition.ToNumber(ctx, iso, v)
	if err != nil {
		return 0, err
	}
	if f != f || math.IsInf(f, 0) {
		return 0, iso.throw("RangeError", "Expected a finite number")
	}
	return math.Trunc(f) + 0, nil
}

func (iso *Isolate) wholes(ctx Ctx, a []V, def ...int) ([]int, error) {
	out := make([]int, len(def))
	for i, d := range def {
		if v := arg(a, i); v.Kind() == kindUndef && d >= 0 {
			out[i] = d
		} else {
			f, err := iso.whole(ctx, v)
			if err != nil {
				return nil, err
			}
			out[i] = smallInt(f)
		}
	}
	return out, nil
}

func (o *options) constrain() bool {
	return o.str("overflow", "constrain", "constrain", "reject") == "constrain"
}

func (o *options) mode(def temporal.Mode) temporal.Mode {
	return temporal.Mode(o.str("roundingMode", string(def), temporal.Modes...))
}

func (o *options) increment() int {
	v := o.raw("roundingIncrement")
	if v.Kind() == kindUndef || o.err != nil {
		return 1
	}
	f, err := o.iso.whole(o.ctx, v)
	if err == nil && (f < 1 || f > 1e9) {
		err = o.iso.throw("RangeError", "roundingIncrement value is out of range.")
	}
	o.err = err
	return int(f)
}

// unit reads a unit option: NoUnit if it is not given.
func (o *options) unit(key string, auto bool) temporal.Unit {
	v := o.raw(key)
	if o.err != nil || v.Kind() == kindUndef {
		return temporal.NoUnit
	}
	s, err := ignition.ToStr(o.ctx, o.iso, v)
	if err != nil {
		o.err = err
		return temporal.NoUnit
	}
	if s == "auto" && auto {
		return temporal.Auto
	}
	u, ok := temporal.ParseUnit(s)
	if !ok {
		o.err = o.iso.throw("RangeError", "Value %s out of range for Temporal options property %s", s, key)
	}
	return u
}

func (o *options) calendarName() string {
	return o.str("calendarName", "auto", "auto", "always", "never", "critical")
}

func (o *options) fail(format string, a ...any) {
	if o.err == nil {
		o.err = o.iso.throw("RangeError", format, a...)
	}
}

// digits reads fractionalSecondDigits: -1 for auto.
func (o *options) digits() int {
	v := o.raw("fractionalSecondDigits")
	if v.Kind() == kindUndef || o.err != nil {
		return -1
	}
	if !v.IsNumeric() {
		var s string
		if s, o.err = ignition.ToStr(o.ctx, o.iso, v); o.err == nil && s != "auto" {
			o.fail("fractionalSecondDigits value is out of range.")
		}
		return -1
	}
	f := math.Floor(v.ToNumber())
	if !(f >= 0 && f <= 9) {
		o.fail("fractionalSecondDigits value is out of range.")
		return -1
	}
	return int(f)
}

func precision(digits int, u temporal.Unit) temporal.Precision {
	switch u {
	case temporal.Minute:
		return temporal.Precision{Digits: -2, Unit: u, Increment: 1}
	case temporal.Second:
		return temporal.Precision{Digits: 0, Unit: u, Increment: 1}
	case temporal.Millisecond:
		return temporal.Precision{Digits: 3, Unit: u, Increment: 1}
	case temporal.Microsecond:
		return temporal.Precision{Digits: 6, Unit: u, Increment: 1}
	case temporal.Nanosecond:
		return temporal.Precision{Digits: 9, Unit: u, Increment: 1}
	}
	inc := func(n int) int { return []int{1, 10, 100}[n] }
	switch {
	case digits < 0:
		return temporal.Precision{Digits: -1, Unit: temporal.Nanosecond, Increment: 1}
	case digits == 0:
		return temporal.Precision{Digits: 0, Unit: temporal.Second, Increment: 1}
	case digits <= 3:
		return temporal.Precision{Digits: digits, Unit: temporal.Millisecond, Increment: inc(3 - digits)}
	case digits <= 6:
		return temporal.Precision{Digits: digits, Unit: temporal.Microsecond, Increment: inc(6 - digits)}
	}
	return temporal.Precision{Digits: digits, Unit: temporal.Nanosecond, Increment: inc(9 - digits)}
}

// timeUnit checks a smallestUnit for a string.
func (o *options) timeUnit(u temporal.Unit) temporal.Unit {
	if u != temporal.NoUnit && (u <= temporal.Hour || u > temporal.Nanosecond) {
		o.fail("smallestUnit value is out of range.")
	}
	return u
}

// difference reads the options of until and since. Units run from first to
// last; def is the default largest unit.
func (iso *Isolate) difference(ctx Ctx, v V, first, last, smallest, def temporal.Unit, since bool) (temporal.Rounding, error) {
	o, err := iso.getOptions(ctx, v, false)
	if err != nil {
		return temporal.Rounding{}, err
	}
	r := temporal.Rounding{Largest: o.unit("largestUnit", true), Increment: o.increment(), Mode: o.mode("trunc"), Smallest: o.unit("smallestUnit", false)}
	if r.Largest == temporal.NoUnit {
		r.Largest = temporal.Auto
	}
	if r.Smallest == temporal.NoUnit {
		r.Smallest = smallest
	}
	if r.Largest != temporal.Auto && (r.Largest < first || r.Largest > last) {
		o.fail("largestUnit value is out of range.")
	}
	if r.Smallest < first || r.Smallest > last {
		o.fail("smallestUnit value is out of range.")
	}
	if r.Largest == temporal.Auto {
		r.Largest = temporal.Larger(def, r.Smallest)
	}
	if r.Largest > r.Smallest {
		o.fail("smallestUnit must be smaller than largestUnit.")
	}
	if o.err == nil {
		if n := r.Smallest.MaxIncrement(); n > 0 {
			o.err = temporal.CheckIncrement(r.Increment, n, false)
		}
	}
	if since {
		r.Mode = r.Mode.Negate()
	}
	return r, o.err
}

// roundTo reads the argument of a round method, which may be just a unit.
func (iso *Isolate) roundTo(ctx Ctx, v V) (*options, error) {
	if v.Kind() == kindUndef {
		return nil, iso.typeError("Options must be an object or a unit")
	}
	if v.Kind() == value.KindString {
		o := iso.newObj(nil)
		o.Set("smallestUnit", v)
		v = value.FromObject(o)
	}
	return iso.getOptions(ctx, v, false)
}

// rounding reads the options of a round method that has only smallestUnit.
func (iso *Isolate) rounding(ctx Ctx, v V, first temporal.Unit) (inc int, u temporal.Unit, m temporal.Mode, err error) {
	o, err := iso.roundTo(ctx, v)
	if err != nil {
		return
	}
	inc, m, u = o.increment(), o.mode("halfExpand"), o.unit("smallestUnit", false)
	if u < first || u > temporal.Nanosecond {
		o.fail("smallestUnit value is out of range.")
	}
	return inc, u, m, o.err
}

// --- Calendars, time zones and fields ---

func (iso *Isolate) toCalendar(v V) (*temporal.Calendar, error) {
	switch x := slot(v).(type) {
	case *tZoned:
		return x.cal, nil
	case *tDate:
		return x.cal, nil
	case *tDateTime:
		return x.cal, nil
	case *tMonth:
		return x.cal, nil
	case *tMonthDay:
		return x.cal, nil
	}
	if v.Kind() != value.KindString {
		return nil, iso.typeError("Calendar must be a string")
	}
	return temporal.ParseCalendar(v.Str())
}

// calendarArg is the calendar argument of a constructor.
func (iso *Isolate) calendarArg(v V) (*temporal.Calendar, error) {
	if v.Kind() == kindUndef {
		return temporal.ISO, nil
	}
	if v.Kind() != value.KindString {
		return nil, iso.typeError("Calendar must be a string")
	}
	return temporal.CalendarByID(v.Str())
}

// calendarOf is the calendar of a property bag.
func (iso *Isolate) calendarOf(ctx Ctx, item V) (*temporal.Calendar, error) {
	if slot(item) != nil {
		if c, err := iso.toCalendar(item); err == nil {
			return c, nil
		}
	}
	v, err := ignition.GetV(ctx, iso, item, "calendar")
	if err != nil || v.Kind() == kindUndef {
		return temporal.ISO, err
	}
	return iso.toCalendar(v)
}

func (iso *Isolate) toZone(v V) (*temporal.Zone, error) {
	if z, ok := slot(v).(*tZoned); ok {
		return z.zone, nil
	}
	if v.Kind() != value.KindString {
		return nil, iso.typeError("Time zone must be a string")
	}
	return temporal.ParseZone(v.Str())
}

// tFields are the properties read from an object.
type tFields struct {
	temporal.Fields
	time   [6]*float64
	offset *temporal.Offsets
	zone   *temporal.Zone
	any    bool
}

var tTimeFields = []string{"hour", "minute", "second", "millisecond", "microsecond", "nanosecond"}

const (
	fDate     = "day era eraYear month monthCode year"
	fMonth    = "era eraYear month monthCode year"
	fMonthDay = "day era eraYear month monthCode year"
	fTime     = " hour microsecond millisecond minute nanosecond second"
	fDateTime = "day era eraYear hour microsecond millisecond minute month monthCode nanosecond second year"
	fOffset   = "day era eraYear hour microsecond millisecond minute month monthCode nanosecond offset second year"
	fZoned    = "day era eraYear hour microsecond millisecond minute month monthCode nanosecond offset second timeZone year"
)

// fields reads the named properties in order.
func (iso *Isolate) fields(ctx Ctx, item V, cal *temporal.Calendar, names string) (*tFields, error) {
	f := &tFields{}
	text := func(v V, name string) (*string, error) {
		p, err := ignition.ToPrimitive(ctx, iso, v, "string")
		if err != nil {
			return nil, err
		}
		if p.Kind() != value.KindString {
			return nil, iso.typeError("%s must be a string", name)
		}
		s := p.Str()
		return &s, nil
	}
	for _, name := range strings.Fields(names) {
		if strings.HasPrefix(name, "era") && !cal.HasEras() {
			continue
		}
		v, err := ignition.GetV(ctx, iso, item, name)
		if err != nil {
			return nil, err
		}
		if v.Kind() == kindUndef {
			continue
		}
		f.any = true
		switch name {
		case "era":
			var s string
			s, err = ignition.ToStr(ctx, iso, v)
			f.Era = &s
		case "monthCode":
			if f.Code, err = text(v, name); err == nil {
				if _, _, ok := temporal.ParseCode(*f.Code); !ok {
					err = iso.throw("RangeError", "Invalid monthCode: %s", *f.Code)
				}
			}
		case "offset":
			var s *string
			if s, err = text(v, name); err == nil {
				var o temporal.Offsets
				o, err = temporal.ParseOffset(*s)
				f.offset = &o
			}
		case "timeZone":
			f.zone, err = iso.toZone(v)
		default:
			var x float64
			if x, err = iso.whole(ctx, v); err != nil {
				break
			}
			if i := slices.Index(tTimeFields, name); i >= 0 {
				f.time[i] = &x
				break
			}
			n := smallInt(x)
			switch name {
			case "day", "month":
				if n < 1 {
					err = iso.throw("RangeError", "%s must be positive", name)
				}
				if name == "day" {
					f.Day = &n
				} else {
					f.Month = &n
				}
			case "eraYear":
				f.EraYear = &n
			case "year":
				if math.Abs(x) > 1<<53 && cal == temporal.ISO {
					// Only whether it is a leap year can matter.
					n = 4000000 + int(math.Mod(x, 400))
				}
				f.Year = &n
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return f, nil
}

// partial reads the argument of a with method.
func (iso *Isolate) partial(ctx Ctx, v V, cal *temporal.Calendar, names string) (*tFields, error) {
	if !v.IsObject() || slot(v) != nil && !isDuration(v) {
		return nil, iso.typeError("Expected an object with date or time fields")
	}
	for _, k := range []string{"calendar", "timeZone"} {
		x, err := ignition.GetV(ctx, iso, v, k)
		if err != nil {
			return nil, err
		}
		if x.Kind() != kindUndef {
			return nil, iso.typeError("%s is not allowed here", k)
		}
	}
	f, err := iso.fields(ctx, v, cal, names)
	if err == nil && !f.any {
		err = iso.typeError("Expected at least one date or time field")
	}
	return f, err
}

func isDuration(v V) bool { _, ok := slot(v).(*tDuration); return ok }

// over fills in what f does not say from date d.
func (f *tFields) over(d temporal.Date, cal *temporal.Calendar, day, year bool) temporal.Fields {
	c, r := cal.Of(d), f.Fields
	if r.Day == nil && day {
		r.Day = &c.Day
	}
	if r.Month == nil && r.Code == nil {
		r.Code = &c.Code
	}
	if year && r.Year == nil && r.Era == nil && r.EraYear == nil {
		r.Year = &c.Year
	}
	return r
}

// clock is the time of day in f, with the missing parts from t.
func (f *tFields) clock(t temporal.Time, constrain bool) (temporal.Time, error) {
	v := [6]float64{float64(t.Hour), float64(t.Minute), float64(t.Second), float64(t.Ms), float64(t.Us), float64(t.Ns)}
	for i, x := range f.time {
		if x != nil {
			v[i] = *x
		}
	}
	return temporal.NewTime(v, constrain)
}

func (f *tFields) hasTime() bool {
	return slices.ContainsFunc(f.time[:], func(x *float64) bool { return x != nil })
}

// --- Conversions from any value ---

func (iso *Isolate) overflow(ctx Ctx, opts V) (bool, error) {
	o, err := iso.getOptions(ctx, opts, false)
	if err != nil {
		return false, err
	}
	c := o.constrain()
	return c, o.err
}

func (iso *Isolate) wantString(v V, what string) error {
	if v.Kind() != value.KindString {
		return iso.typeError("%s must be an object or a string", what)
	}
	return nil
}

var errZulu = &temporal.Error{Msg: "A time in UTC cannot be used as a local time"}

func (iso *Isolate) toDate(ctx Ctx, v, opts V) (*tDate, error) {
	if v.IsObject() {
		var r *tDate
		switch x := slot(v).(type) {
		case *tDate:
			r = &tDate{x.d, x.cal}
		case *tDateTime:
			r = &tDate{x.dt.Date, x.cal}
		case *tZoned:
			r = &tDate{x.local().Date, x.cal}
		}
		if r != nil {
			_, err := iso.overflow(ctx, opts)
			return r, err
		}
		cal, err := iso.calendarOf(ctx, v)
		if err != nil {
			return nil, err
		}
		f, err := iso.fields(ctx, v, cal, fDate)
		if err != nil {
			return nil, err
		}
		c, err := iso.overflow(ctx, opts)
		if err != nil {
			return nil, err
		}
		d, err := cal.DateFrom(f.Fields, c)
		return &tDate{d, cal}, err
	}
	if err := iso.wantString(v, "Temporal.PlainDate"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseDateTime(v.Str())
	if err != nil {
		return nil, err
	}
	if p.Offset.Exact {
		return nil, errZulu
	}
	cal, err := p.CalendarOrISO()
	if err != nil {
		return nil, err
	}
	if _, err := iso.overflow(ctx, opts); err != nil {
		return nil, err
	}
	d, err := temporal.NewDate(p.Date.Year, p.Date.Month, p.Date.Day, false)
	return &tDate{d, cal}, err
}

func (iso *Isolate) toDateTime(ctx Ctx, v, opts V) (*tDateTime, error) {
	if v.IsObject() {
		var r *tDateTime
		switch x := slot(v).(type) {
		case *tDateTime:
			r = &tDateTime{x.dt, x.cal}
		case *tDate:
			r = &tDateTime{temporal.DateTime{Date: x.d}, x.cal}
		case *tZoned:
			r = &tDateTime{x.local(), x.cal}
		}
		if r != nil {
			if _, err := iso.overflow(ctx, opts); err != nil {
				return nil, err
			}
			return r, r.dt.Check()
		}
		cal, err := iso.calendarOf(ctx, v)
		if err != nil {
			return nil, err
		}
		f, err := iso.fields(ctx, v, cal, fDateTime)
		if err != nil {
			return nil, err
		}
		c, err := iso.overflow(ctx, opts)
		if err != nil {
			return nil, err
		}
		dt, err := f.dateTime(cal, c)
		return &tDateTime{dt, cal}, err
	}
	if err := iso.wantString(v, "Temporal.PlainDateTime"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseDateTime(v.Str())
	if err != nil {
		return nil, err
	}
	if p.Offset.Exact {
		return nil, errZulu
	}
	cal, err := p.CalendarOrISO()
	if err != nil {
		return nil, err
	}
	if _, err := iso.overflow(ctx, opts); err != nil {
		return nil, err
	}
	dt := temporal.DateTime{Date: p.Date}
	if p.Time != nil {
		dt.Time = *p.Time
	}
	return &tDateTime{dt, cal}, dt.Check()
}

func (f *tFields) dateTime(cal *temporal.Calendar, constrain bool) (dt temporal.DateTime, err error) {
	if dt.Date, err = cal.DateFrom(f.Fields, constrain); err != nil {
		return
	}
	if dt.Time, err = f.clock(temporal.Time{}, constrain); err != nil {
		return
	}
	return dt, dt.Check()
}

func (iso *Isolate) toTime(ctx Ctx, v, opts V) (*tTime, error) {
	if v.IsObject() {
		var r *tTime
		switch x := slot(v).(type) {
		case *tTime:
			r = &tTime{x.t}
		case *tDateTime:
			r = &tTime{x.dt.Time}
		case *tZoned:
			r = &tTime{x.local().Time}
		}
		if r != nil {
			_, err := iso.overflow(ctx, opts)
			return r, err
		}
		f, err := iso.fields(ctx, v, temporal.ISO, fTime)
		if err != nil {
			return nil, err
		}
		if !f.any {
			return nil, iso.typeError("Expected at least one time field")
		}
		c, err := iso.overflow(ctx, opts)
		if err != nil {
			return nil, err
		}
		t, err := f.clock(temporal.Time{}, c)
		return &tTime{t}, err
	}
	if err := iso.wantString(v, "Temporal.PlainTime"); err != nil {
		return nil, err
	}
	t, err := temporal.ParseTime(v.Str())
	if err != nil {
		return nil, err
	}
	_, err = iso.overflow(ctx, opts)
	return &tTime{t}, err
}

func (iso *Isolate) toMonth(ctx Ctx, v, opts V) (*tMonth, error) {
	if v.IsObject() {
		if x, ok := slot(v).(*tMonth); ok {
			_, err := iso.overflow(ctx, opts)
			return &tMonth{x.d, x.cal}, err
		}
		cal, err := iso.calendarOf(ctx, v)
		if err != nil {
			return nil, err
		}
		f, err := iso.fields(ctx, v, cal, fMonth)
		if err != nil {
			return nil, err
		}
		c, err := iso.overflow(ctx, opts)
		if err != nil {
			return nil, err
		}
		d, err := cal.YearMonthFrom(f.Fields, c)
		return &tMonth{d, cal}, err
	}
	if err := iso.wantString(v, "Temporal.PlainYearMonth"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseMonth(v.Str())
	if err != nil {
		return nil, err
	}
	if p.Offset.Exact {
		return nil, errZulu
	}
	cal, err := p.CalendarOrISO()
	if err != nil {
		return nil, err
	}
	if _, err := iso.overflow(ctx, opts); err != nil {
		return nil, err
	}
	d := p.Date
	d.Day = max(d.Day, 1)
	if err := d.CheckMonth(); err != nil {
		return nil, err
	}
	d, err = cal.YearMonthFrom((&tFields{}).over(d, cal, false, true), true)
	return &tMonth{d, cal}, err
}

func (iso *Isolate) toMonthDay(ctx Ctx, v, opts V) (*tMonthDay, error) {
	if v.IsObject() {
		if x, ok := slot(v).(*tMonthDay); ok {
			_, err := iso.overflow(ctx, opts)
			return &tMonthDay{x.d, x.cal}, err
		}
		cal, err := iso.calendarOf(ctx, v)
		if err != nil {
			return nil, err
		}
		f, err := iso.fields(ctx, v, cal, fMonthDay)
		if err != nil {
			return nil, err
		}
		c, err := iso.overflow(ctx, opts)
		if err != nil {
			return nil, err
		}
		d, err := cal.MonthDayFrom(f.Fields, c)
		return &tMonthDay{d, cal}, err
	}
	if err := iso.wantString(v, "Temporal.PlainMonthDay"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseMonthDay(v.Str())
	if err != nil {
		return nil, err
	}
	if p.Offset.Exact {
		return nil, errZulu
	}
	cal, err := p.CalendarOrISO()
	if err != nil {
		return nil, err
	}
	if _, err := iso.overflow(ctx, opts); err != nil {
		return nil, err
	}
	if cal == temporal.ISO {
		return &tMonthDay{temporal.Date{Year: 1972, Month: p.Date.Month, Day: p.Date.Day}, cal}, nil
	}
	d, err := temporal.NewDate(p.Date.Year, p.Date.Month, p.Date.Day, false)
	if err != nil {
		return nil, err
	}
	d, err = cal.MonthDayFrom((&tFields{}).over(d, cal, true, false), true)
	return &tMonthDay{d, cal}, err
}

func (iso *Isolate) toInstant(ctx Ctx, v V) (*big.Int, error) {
	if v.IsObject() {
		switch x := slot(v).(type) {
		case *tInstant:
			return x.ns, nil
		case *tZoned:
			return x.ns, nil
		}
		var err error
		if v, err = ignition.ToPrimitive(ctx, iso, v, "string"); err != nil {
			return nil, err
		}
	}
	if err := iso.wantString(v, "Temporal.Instant"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseDateTime(v.Str())
	if err != nil {
		return nil, err
	}
	if !p.Offset.Has && !p.Offset.Exact || p.Time == nil {
		return nil, iso.throw("RangeError", "Invalid time value: %s", v.Str())
	}
	ns := temporal.DateTime{Date: p.Date, Time: *p.Time}.UTC()
	if !p.Offset.Exact {
		ns.Sub(ns, big.NewInt(p.Offset.Ns))
	}
	return ns, temporal.CheckInstant(ns)
}

// zonedOpts are the options of ZonedDateTime.from and with.
type zonedOpts struct {
	how, use  string
	constrain bool
}

func (iso *Isolate) zonedOptions(ctx Ctx, v V, use string) (r zonedOpts, err error) {
	o, err := iso.getOptions(ctx, v, false)
	if err != nil {
		return r, err
	}
	r.how = o.str("disambiguation", "compatible", "compatible", "earlier", "later", "reject")
	r.use = o.str("offset", use, "prefer", "use", "ignore", "reject")
	r.constrain = o.constrain()
	return r, o.err
}

func (iso *Isolate) toZoned(ctx Ctx, v, opts V) (*tZoned, error) {
	if v.IsObject() {
		if x, ok := slot(v).(*tZoned); ok {
			_, err := iso.zonedOptions(ctx, opts, "reject")
			return &tZoned{x.ns, x.zone, x.cal}, err
		}
		cal, err := iso.calendarOf(ctx, v)
		if err != nil {
			return nil, err
		}
		f, err := iso.fields(ctx, v, cal, fZoned)
		if err != nil {
			return nil, err
		}
		if f.zone == nil {
			return nil, iso.typeError("timeZone is required")
		}
		o, err := iso.zonedOptions(ctx, opts, "reject")
		if err != nil {
			return nil, err
		}
		return f.zoned(f.zone, cal, o)
	}
	if err := iso.wantString(v, "Temporal.ZonedDateTime"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseDateTime(v.Str())
	if err != nil {
		return nil, err
	}
	if p.Zone == "" {
		return nil, iso.throw("RangeError", "Time zone is missing: %s", v.Str())
	}
	z, err := temporal.ZoneByID(p.Zone)
	if err != nil {
		return nil, err
	}
	cal, err := p.CalendarOrISO()
	if err != nil {
		return nil, err
	}
	o, err := iso.zonedOptions(ctx, opts, "reject")
	if err != nil {
		return nil, err
	}
	ns, err := z.Resolve(p.Date, p.Time, p.Offset, o.how, o.use)
	return &tZoned{ns, z, cal}, err
}

func (f *tFields) zoned(z *temporal.Zone, cal *temporal.Calendar, o zonedOpts) (*tZoned, error) {
	d, err := cal.DateFrom(f.Fields, o.constrain)
	if err != nil {
		return nil, err
	}
	t, err := f.clock(temporal.Time{}, o.constrain)
	if err != nil {
		return nil, err
	}
	var off temporal.Offsets
	if f.offset != nil {
		off = *f.offset
		off.Minutes = false
	}
	ns, err := z.Resolve(d, &t, off, o.how, o.use)
	return &tZoned{ns, z, cal}, err
}

var tDurationFields = []string{"years", "months", "weeks", "days", "hours", "minutes", "seconds", "milliseconds", "microseconds", "nanoseconds"}

// durationFields reads an object's units over those in d.
func (iso *Isolate) durationFields(ctx Ctx, v V, d temporal.Duration) (temporal.Duration, error) {
	found := false
	for _, k := range []int{3, 4, 8, 7, 5, 1, 9, 6, 2, 0} { // alphabetical
		x, err := ignition.GetV(ctx, iso, v, tDurationFields[k])
		if err != nil {
			return d, err
		}
		if x.Kind() == kindUndef {
			continue
		}
		found = true
		if d[k], err = iso.integral(ctx, x); err != nil {
			return d, err
		}
	}
	if !found {
		return d, iso.typeError("Expected at least one duration field")
	}
	return d.Check()
}

func (iso *Isolate) integral(ctx Ctx, v V) (float64, error) {
	f, err := ignition.ToNumber(ctx, iso, v)
	if err == nil && (f != math.Trunc(f) || math.IsInf(f, 0)) {
		err = iso.throw("RangeError", "Durations must be made of integers")
	}
	return f, err
}

func (iso *Isolate) toDuration(ctx Ctx, v V) (temporal.Duration, error) {
	if x, ok := slot(v).(*tDuration); ok {
		return x.d, nil
	}
	if v.IsObject() {
		return iso.durationFields(ctx, v, temporal.Duration{})
	}
	if err := iso.wantString(v, "Temporal.Duration"); err != nil {
		return temporal.Duration{}, err
	}
	return temporal.ParseDuration(v.Str())
}

// relative reads the relativeTo option.
func (iso *Isolate) relative(ctx Ctx, v V) (*temporal.Relative, error) {
	if v.Kind() == kindUndef {
		return nil, nil
	}
	in := func(z *temporal.Zone, cal *temporal.Calendar, d temporal.Date, t *temporal.Time, o temporal.Offsets) (*temporal.Relative, error) {
		if z == nil {
			d, err := temporal.NewDate(d.Year, d.Month, d.Day, false)
			return &temporal.Relative{Cal: cal, Date: d}, err
		}
		ns, err := z.Resolve(d, t, o, "compatible", "reject")
		if err != nil {
			return nil, err
		}
		return &temporal.Relative{Cal: cal, Zone: z, Ns: ns}, nil
	}
	if v.IsObject() {
		switch x := slot(v).(type) {
		case *tZoned:
			return &temporal.Relative{Cal: x.cal, Zone: x.zone, Ns: x.ns}, nil
		case *tDate:
			return &temporal.Relative{Cal: x.cal, Date: x.d}, nil
		case *tDateTime:
			return &temporal.Relative{Cal: x.cal, Date: x.dt.Date}, nil
		}
		cal, err := iso.calendarOf(ctx, v)
		if err != nil {
			return nil, err
		}
		f, err := iso.fields(ctx, v, cal, fZoned)
		if err != nil {
			return nil, err
		}
		d, err := cal.DateFrom(f.Fields, true)
		if err != nil {
			return nil, err
		}
		t, err := f.clock(temporal.Time{}, true)
		if err != nil {
			return nil, err
		}
		var o temporal.Offsets
		if f.offset != nil {
			o = *f.offset
			o.Minutes = false
		}
		return in(f.zone, cal, d, &t, o)
	}
	if err := iso.wantString(v, "relativeTo"); err != nil {
		return nil, err
	}
	p, err := temporal.ParseDateTime(v.Str())
	if err != nil {
		return nil, err
	}
	var z *temporal.Zone
	if p.Zone != "" {
		if z, err = temporal.ZoneByID(p.Zone); err != nil {
			return nil, err
		}
	} else if p.Offset.Exact {
		return nil, errZulu
	}
	cal, err := p.CalendarOrISO()
	if err != nil {
		return nil, err
	}
	return in(z, cal, p.Date, p.Time, p.Offset)
}

func sameCalendar(a, b *temporal.Calendar) error {
	if a != b {
		return &temporal.Error{Msg: "Calendars " + a.ID + " and " + b.ID + " are not the same"}
	}
	return nil
}

// --- Text ---

func instantText(ns *big.Int, z *temporal.Zone, p temporal.Precision, m temporal.Mode) string {
	ns = temporal.RoundInstant(ns, p.Unit.Nanos()*int64(p.Increment), m)
	off, dt := "Z", temporal.FromUTC(ns, 0)
	if z != nil {
		dt, off = z.Local(ns), temporal.FormatOffsetMinutes(z.Offset(ns))
	}
	return dt.Date.String() + "T" + dt.Time.Format(p.Digits) + off
}

func monthText(m *tMonth, show string) string {
	s := m.d.String()
	if m.cal == temporal.ISO && show != "always" && show != "critical" {
		return s[:len(s)-3]
	}
	return s + temporal.CalendarSuffix(m.cal, show)
}

func monthDayText(m *tMonthDay, show string) string {
	s := m.d.String()
	if m.cal == temporal.ISO && show != "always" && show != "critical" {
		return s[len(s)-5:]
	}
	return s + temporal.CalendarSuffix(m.cal, show)
}

func (z *tZoned) text(p temporal.Precision, m temporal.Mode, show, offset, zone string) string {
	ns := temporal.RoundInstant(z.ns, p.Unit.Nanos()*int64(p.Increment), m)
	dt := z.zone.Local(ns)
	s := dt.Date.String() + "T" + dt.Time.Format(p.Digits)
	if offset == "auto" {
		s += temporal.FormatOffsetMinutes(z.zone.Offset(ns))
	}
	switch zone {
	case "auto":
		s += "[" + z.zone.ID + "]"
	case "critical":
		s += "[!" + z.zone.ID + "]"
	}
	return s + temporal.CalendarSuffix(z.cal, show)
}

func dateTimeText(dt temporal.DateTime, p temporal.Precision, m temporal.Mode) (string, error) {
	t, days := temporal.RoundTime(dt.Time, p.Increment, p.Unit, m)
	dt.Time, dt.Date = t, dt.Date.AddDays(days)
	return dt.Date.String() + "T" + t.Format(p.Digits), dt.Check()
}

var autoPrecision = precision(-1, temporal.NoUnit)

// tText is what toJSON of a Temporal object returns.
func tText(x any) string {
	switch x := x.(type) {
	case *tInstant:
		return instantText(x.ns, nil, autoPrecision, "trunc")
	case *tZoned:
		return x.text(autoPrecision, "trunc", "auto", "auto", "auto")
	case *tDate:
		return x.d.String() + temporal.CalendarSuffix(x.cal, "auto")
	case *tDateTime:
		return x.dt.Date.String() + "T" + x.dt.Time.Format(-1) + temporal.CalendarSuffix(x.cal, "auto")
	case *tTime:
		return x.t.Format(-1)
	case *tMonth:
		return monthText(x, "auto")
	case *tMonthDay:
		return monthDayText(x, "auto")
	case *tDuration:
		return x.d.Format(-1)
	}
	return ""
}

// --- Installation ---

func (iso *Isolate) installTemporal() {
	ns := iso.newObj(iso.objProto)
	iso.global.Define("Temporal", value.FromObject(ns), value.HiddenFlags)
	iso.tag(ns, "Temporal")
	class := func(name string, n int, mk func(ctx Ctx, a []V) (any, error)) *tClass {
		p := iso.newObj(iso.objProto)
		f := &value.Function{Name: name, NParams: n, Strict: true, Realm: iso.realm()}
		iso.in.SetDefault("Temporal."+name, p)
		f.Native = func(Ctx, V, []V) (V, error) {
			return V{}, iso.typeError("Constructor Temporal.%s requires 'new'", name)
		}
		f.New = func(ctx Ctx, nt V, a []V) (V, error) {
			x, err := mk(ctx, a)
			if err != nil {
				return V{}, iso.temporalErr(err)
			}
			o, err := iso.newFrom(ctx, nt, p)
			if err != nil {
				return V{}, err
			}
			o.Data = x
			return value.FromObject(o), nil
		}
		c := &tClass{iso: iso, name: name, proto: p, own: f.Own(iso.shapes)}
		c.own.Define("prototype", value.FromObject(p), 0)
		p.Define("constructor", value.FromFunc(f), value.HiddenFlags)
		ns.Define(name, value.FromFunc(f), value.HiddenFlags)
		iso.tag(p, "Temporal."+name)
		iso.method(p, "valueOf", 0, func(Ctx, V, []V) (V, error) {
			return V{}, iso.typeError("Cannot convert a Temporal.%s to a primitive value; use compare() or equals()", name)
		})
		return c
	}
	t := &temporalClasses{}
	iso.temporal = t
	iso.installPlainDate(t, class)
	iso.installPlainTime(t, class)
	iso.installPlainDateTime(t, class)
	iso.installZoned(t, class)
	iso.installInstant(t, class)
	iso.installMonths(t, class)
	iso.installDuration(t, class)
	iso.installNow(t, ns)
	iso.method(iso.dateProto, "toTemporalInstant", 0, func(_ Ctx, this V, _ []V) (V, error) {
		if this.Kind() != value.KindObject || this.Obj().DateData() == nil {
			return V{}, iso.typeError("this is not a Date object.")
		}
		ms := this.Obj().DateData().Ms
		if ms != ms {
			return V{}, iso.throw("RangeError", "Invalid time value")
		}
		return t.instant.make(&tInstant{msToNs(ms)}), nil
	})
}

type tClassMaker = func(name string, n int, mk func(ctx Ctx, a []V) (any, error)) *tClass

func msToNs(ms float64) *big.Int {
	n := big.NewInt(int64(ms))
	return n.Mul(n, big.NewInt(1e6))
}

// nsToMs rounds down.
func nsToMs(n *big.Int) float64 {
	q, _ := new(big.Int).DivMod(n, big.NewInt(1e6), new(big.Int))
	return float64(q.Int64())
}

// tStatics defines from and compare.
func tStatics(c *tClass, from func(ctx Ctx, v, opts V) (V, error), n int, compare func(ctx Ctx, a, b V, opts V) (int, error), cn int) {
	c.iso.method(c.own, "from", n, func(ctx Ctx, _ V, a []V) (V, error) {
		v, err := from(ctx, arg(a, 0), arg(a, 1))
		return v, c.iso.temporalErr(err)
	})
	if compare != nil {
		c.iso.method(c.own, "compare", cn, func(ctx Ctx, _ V, a []V) (V, error) {
			r, err := compare(ctx, arg(a, 0), arg(a, 1), arg(a, 2))
			return intv(r), c.iso.temporalErr(err)
		})
	}
}

// tJSON defines toJSON.
func tJSON[T any](c *tClass) {
	tMethod(c, "toJSON", 0, func(_ Ctx, x *T, _ []V) (V, error) { return str(tText(x)), nil })
}

// tLocale defines toLocaleString. need and def are the parts of a date that
// are required and shown by default.
func tLocale[T any](c *tClass, need, def string) {
	tMethod(c, "toLocaleString", 0, func(ctx Ctx, x *T, a []V) (V, error) {
		return c.iso.temporalLocale(ctx, any(x), arg(a, 0), arg(a, 1), need, def)
	})
}

// tDateGetters defines the properties that come from the calendar.
func tDateGetters[T any](c *tClass, names string, at func(x *T) (temporal.Date, *temporal.Calendar)) {
	tGetter(c, "calendarId", func(x *T) V { _, cal := at(x); return str(cal.ID) })
	for _, name := range strings.Fields(names) {
		tGetter(c, name, func(x *T) V {
			d, cal := at(x)
			f := cal.Of(d)
			switch name {
			case "era":
				if f.Era == "" {
					return V{}
				}
				return str(f.Era)
			case "eraYear":
				if f.Era == "" {
					return V{}
				}
				return intv(f.EraYear)
			case "year":
				return intv(f.Year)
			case "month":
				return intv(f.Month)
			case "monthCode":
				return str(f.Code)
			case "day":
				return intv(f.Day)
			case "dayOfWeek":
				return intv(d.Weekday())
			case "dayOfYear":
				return intv(f.YearDay)
			case "weekOfYear", "yearOfWeek":
				if cal != temporal.ISO {
					return V{}
				}
				y, w := d.Week()
				if name == "weekOfYear" {
					return intv(w)
				}
				return intv(y)
			case "daysInWeek":
				return intv(7)
			case "daysInMonth":
				return intv(f.DaysInMonth)
			case "daysInYear":
				return intv(f.DaysInYear)
			case "monthsInYear":
				return intv(f.MonthsInYear)
			}
			return boolv(f.Leap)
		})
	}
}

func tTimeGetters[T any](c *tClass, at func(x *T) temporal.Time) {
	for i, name := range tTimeFields {
		tGetter(c, name, func(x *T) V {
			t := at(x)
			return intv([...]int{t.Hour, t.Minute, t.Second, t.Ms, t.Us, t.Ns}[i])
		})
	}
}

const tAllDate = "era eraYear year month monthCode day dayOfWeek dayOfYear weekOfYear yearOfWeek daysInWeek daysInMonth daysInYear monthsInYear inLeapYear"

func (iso *Isolate) installPlainDate(t *temporalClasses, class tClassMaker) {
	c := class("PlainDate", 3, func(ctx Ctx, a []V) (any, error) {
		n, err := iso.wholes(ctx, a, -1, -1, -1)
		if err != nil {
			return nil, err
		}
		cal, err := iso.calendarArg(arg(a, 3))
		if err != nil {
			return nil, err
		}
		d, err := temporal.NewDate(n[0], n[1], n[2], false)
		return &tDate{d, cal}, err
	})
	t.date = c
	tStatics(c, func(ctx Ctx, v, opts V) (V, error) {
		x, err := iso.toDate(ctx, v, opts)
		return c.result(x, err)
	}, 1, func(ctx Ctx, a, b, _ V) (int, error) {
		x, err := iso.toDate(ctx, a, V{})
		if err != nil {
			return 0, err
		}
		y, err := iso.toDate(ctx, b, V{})
		if err != nil {
			return 0, err
		}
		return x.d.Compare(y.d), nil
	}, 2)
	tDateGetters(c, tAllDate, func(x *tDate) (temporal.Date, *temporal.Calendar) { return x.d, x.cal })
	tMethod(c, "toPlainYearMonth", 0, func(_ Ctx, x *tDate, _ []V) (V, error) { return t.monthOf(x.d, x.cal) })
	tMethod(c, "toPlainMonthDay", 0, func(_ Ctx, x *tDate, _ []V) (V, error) { return t.monthDayOf(x.d, x.cal) })
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tDate, a []V) (V, error) {
			d, con, err := iso.addArgs(ctx, a, neg)
			if err != nil {
				return V{}, err
			}
			r, err := d.AddTo(x.d, x.cal, con)
			return c.result(&tDate{r, x.cal}, err)
		})
	}
	add("add", false)
	add("subtract", true)
	tMethod(c, "with", 1, func(ctx Ctx, x *tDate, a []V) (V, error) {
		f, err := iso.partial(ctx, arg(a, 0), x.cal, fDate)
		if err != nil {
			return V{}, err
		}
		con, err := iso.overflow(ctx, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		d, err := x.cal.DateFrom(f.over(x.d, x.cal, true, true), con)
		return c.result(&tDate{d, x.cal}, err)
	})
	tMethod(c, "withCalendar", 1, func(_ Ctx, x *tDate, a []V) (V, error) {
		cal, err := iso.toCalendar(arg(a, 0))
		return c.result(&tDate{x.d, cal}, err)
	})
	until := func(name string, since bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tDate, a []V) (V, error) {
			y, err := iso.toDate(ctx, arg(a, 0), V{})
			if err != nil {
				return V{}, err
			}
			if err := sameCalendar(x.cal, y.cal); err != nil {
				return V{}, err
			}
			o, err := iso.difference(ctx, arg(a, 1), temporal.Year, temporal.Day, temporal.Day, temporal.Day, since)
			if err != nil {
				return V{}, err
			}
			d, err := temporal.UntilDate(x.d, y.d, x.cal, o)
			return t.durationOf(d, err, since)
		})
	}
	until("until", false)
	until("since", true)
	tMethod(c, "equals", 1, func(ctx Ctx, x *tDate, a []V) (V, error) {
		y, err := iso.toDate(ctx, arg(a, 0), V{})
		if err != nil {
			return V{}, err
		}
		return boolv(x.d == y.d && x.cal == y.cal), nil
	})
	tMethod(c, "toPlainDateTime", 0, func(ctx Ctx, x *tDate, a []V) (V, error) {
		dt := temporal.DateTime{Date: x.d}
		if v := arg(a, 0); v.Kind() != kindUndef {
			y, err := iso.toTime(ctx, v, V{})
			if err != nil {
				return V{}, err
			}
			dt.Time = y.t
		}
		return t.dateTime.result(&tDateTime{dt, x.cal}, dt.Check())
	})
	tMethod(c, "toZonedDateTime", 1, func(ctx Ctx, x *tDate, a []V) (V, error) {
		item, at := arg(a, 0), V{}
		if item.IsObject() && slot(item) == nil {
			v, err := ignition.GetV(ctx, iso, item, "timeZone")
			if err != nil {
				return V{}, err
			}
			if v.Kind() != kindUndef {
				if at, err = ignition.GetV(ctx, iso, item, "plainTime"); err != nil {
					return V{}, err
				}
				item = v
			}
		}
		z, err := iso.toZone(item)
		if err != nil {
			return V{}, err
		}
		if at.Kind() == kindUndef {
			n, err := z.StartOfDay(x.d)
			return t.zoned.result(&tZoned{n, z, x.cal}, err)
		}
		y, err := iso.toTime(ctx, at, V{})
		if err != nil {
			return V{}, err
		}
		dt := temporal.DateTime{Date: x.d, Time: y.t}
		if err := dt.Check(); err != nil {
			return V{}, err
		}
		n, err := z.Instant(dt, "compatible")
		return t.zoned.result(&tZoned{n, z, x.cal}, err)
	})
	tMethod(c, "toString", 0, func(ctx Ctx, x *tDate, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		show := o.calendarName()
		return str(x.d.String() + temporal.CalendarSuffix(x.cal, show)), o.err
	})
	tLocale[tDate](c, "date", "date")
	tJSON[tDate](c)
}

func (t *temporalClasses) monthOf(d temporal.Date, cal *temporal.Calendar) (V, error) {
	r, err := cal.YearMonthFrom((&tFields{}).over(d, cal, false, true), true)
	return t.month.result(&tMonth{r, cal}, err)
}

func (t *temporalClasses) monthDayOf(d temporal.Date, cal *temporal.Calendar) (V, error) {
	r, err := cal.MonthDayFrom((&tFields{}).over(d, cal, true, false), true)
	return t.monthDay.result(&tMonthDay{r, cal}, err)
}

func (t *temporalClasses) durationOf(d temporal.Duration, err error, neg bool) (V, error) {
	if neg {
		d = d.Negate()
	}
	return t.duration.result(&tDuration{d}, err)
}

// addArgs reads the arguments of add and subtract.
func (iso *Isolate) addArgs(ctx Ctx, a []V, neg bool) (temporal.Duration, bool, error) {
	d, err := iso.toDuration(ctx, arg(a, 0))
	if err != nil {
		return d, false, err
	}
	if neg {
		d = d.Negate()
	}
	con, err := iso.overflow(ctx, arg(a, 1))
	return d, con, err
}

func (iso *Isolate) installPlainTime(t *temporalClasses, class tClassMaker) {
	c := class("PlainTime", 0, func(ctx Ctx, a []V) (any, error) {
		n, err := iso.wholes(ctx, a, 0, 0, 0, 0, 0, 0)
		if err != nil {
			return nil, err
		}
		r, err := temporal.NewTime(sixFloats(n), false)
		return &tTime{r}, err
	})
	t.time = c
	tStatics(c, func(ctx Ctx, v, opts V) (V, error) {
		x, err := iso.toTime(ctx, v, opts)
		return c.result(x, err)
	}, 1, func(ctx Ctx, a, b, _ V) (int, error) {
		x, err := iso.toTime(ctx, a, V{})
		if err != nil {
			return 0, err
		}
		y, err := iso.toTime(ctx, b, V{})
		if err != nil {
			return 0, err
		}
		return x.t.Compare(y.t), nil
	}, 2)
	tTimeGetters(c, func(x *tTime) temporal.Time { return x.t })
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tTime, a []V) (V, error) {
			d, err := iso.toDuration(ctx, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			if neg {
				d = d.Negate()
			}
			return c.make(&tTime{d.AddToTime(x.t)}), nil
		})
	}
	add("add", false)
	add("subtract", true)
	tMethod(c, "with", 1, func(ctx Ctx, x *tTime, a []V) (V, error) {
		f, err := iso.partial(ctx, arg(a, 0), temporal.ISO, fTime)
		if err != nil {
			return V{}, err
		}
		con, err := iso.overflow(ctx, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		r, err := f.clock(x.t, con)
		return c.result(&tTime{r}, err)
	})
	until := func(name string, since bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tTime, a []V) (V, error) {
			y, err := iso.toTime(ctx, arg(a, 0), V{})
			if err != nil {
				return V{}, err
			}
			o, err := iso.difference(ctx, arg(a, 1), temporal.Hour, temporal.Nanosecond, temporal.Nanosecond, temporal.Hour, since)
			if err != nil {
				return V{}, err
			}
			d, err := temporal.UntilTime(x.t, y.t, o)
			return t.durationOf(d, err, since)
		})
	}
	until("until", false)
	until("since", true)
	tMethod(c, "round", 1, func(ctx Ctx, x *tTime, a []V) (V, error) {
		inc, u, m, err := iso.rounding(ctx, arg(a, 0), temporal.Hour)
		if err != nil {
			return V{}, err
		}
		if err := temporal.CheckIncrement(inc, u.MaxIncrement(), false); err != nil {
			return V{}, err
		}
		r, _ := temporal.RoundTime(x.t, inc, u, m)
		return c.make(&tTime{r}), nil
	})
	tMethod(c, "equals", 1, func(ctx Ctx, x *tTime, a []V) (V, error) {
		y, err := iso.toTime(ctx, arg(a, 0), V{})
		if err != nil {
			return V{}, err
		}
		return boolv(x.t == y.t), nil
	})
	tMethod(c, "toString", 0, func(ctx Ctx, x *tTime, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		n, m := o.digits(), o.mode("trunc")
		p := precision(n, o.timeUnit(o.unit("smallestUnit", false)))
		if o.err != nil {
			return V{}, o.err
		}
		r, _ := temporal.RoundTime(x.t, p.Increment, p.Unit, m)
		return str(r.Format(p.Digits)), nil
	})
	tLocale[tTime](c, "time", "time")
	tJSON[tTime](c)
}

func sixFloats(n []int) (f [6]float64) {
	for i := range f {
		f[i] = float64(n[i])
	}
	return f
}

func (iso *Isolate) installPlainDateTime(t *temporalClasses, class tClassMaker) {
	c := class("PlainDateTime", 3, func(ctx Ctx, a []V) (any, error) {
		n, err := iso.wholes(ctx, a, -1, -1, -1, 0, 0, 0, 0, 0, 0)
		if err != nil {
			return nil, err
		}
		cal, err := iso.calendarArg(arg(a, 9))
		if err != nil {
			return nil, err
		}
		d, err := temporal.NewDate(n[0], n[1], n[2], false)
		if err != nil {
			return nil, err
		}
		r, err := temporal.NewTime(sixFloats(n[3:]), false)
		if err != nil {
			return nil, err
		}
		dt := temporal.DateTime{Date: d, Time: r}
		return &tDateTime{dt, cal}, dt.Check()
	})
	t.dateTime = c
	tStatics(c, func(ctx Ctx, v, opts V) (V, error) {
		x, err := iso.toDateTime(ctx, v, opts)
		return c.result(x, err)
	}, 1, func(ctx Ctx, a, b, _ V) (int, error) {
		x, err := iso.toDateTime(ctx, a, V{})
		if err != nil {
			return 0, err
		}
		y, err := iso.toDateTime(ctx, b, V{})
		if err != nil {
			return 0, err
		}
		return x.dt.Compare(y.dt), nil
	}, 2)
	tDateGetters(c, tAllDate, func(x *tDateTime) (temporal.Date, *temporal.Calendar) { return x.dt.Date, x.cal })
	tTimeGetters(c, func(x *tDateTime) temporal.Time { return x.dt.Time })
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
			d, con, err := iso.addArgs(ctx, a, neg)
			if err != nil {
				return V{}, err
			}
			r, err := d.AddToDateTime(x.dt, x.cal, con)
			return c.result(&tDateTime{r, x.cal}, err)
		})
	}
	add("add", false)
	add("subtract", true)
	tMethod(c, "with", 1, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
		f, err := iso.partial(ctx, arg(a, 0), x.cal, fDateTime)
		if err != nil {
			return V{}, err
		}
		con, err := iso.overflow(ctx, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		var dt temporal.DateTime
		if dt.Date, err = x.cal.DateFrom(f.over(x.dt.Date, x.cal, true, true), con); err != nil {
			return V{}, err
		}
		if dt.Time, err = f.clock(x.dt.Time, con); err != nil {
			return V{}, err
		}
		return c.result(&tDateTime{dt, x.cal}, dt.Check())
	})
	tMethod(c, "withPlainTime", 0, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
		dt := temporal.DateTime{Date: x.dt.Date}
		if v := arg(a, 0); v.Kind() != kindUndef {
			y, err := iso.toTime(ctx, v, V{})
			if err != nil {
				return V{}, err
			}
			dt.Time = y.t
		}
		return c.result(&tDateTime{dt, x.cal}, dt.Check())
	})
	tMethod(c, "withCalendar", 1, func(_ Ctx, x *tDateTime, a []V) (V, error) {
		cal, err := iso.toCalendar(arg(a, 0))
		return c.result(&tDateTime{x.dt, cal}, err)
	})
	until := func(name string, since bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
			y, err := iso.toDateTime(ctx, arg(a, 0), V{})
			if err != nil {
				return V{}, err
			}
			if err := sameCalendar(x.cal, y.cal); err != nil {
				return V{}, err
			}
			o, err := iso.difference(ctx, arg(a, 1), temporal.Year, temporal.Nanosecond, temporal.Nanosecond, temporal.Day, since)
			if err != nil {
				return V{}, err
			}
			d, err := temporal.UntilDateTime(x.dt, y.dt, x.cal, o)
			return t.durationOf(d, err, since)
		})
	}
	until("until", false)
	until("since", true)
	tMethod(c, "round", 1, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
		inc, u, m, err := iso.rounding(ctx, arg(a, 0), temporal.Day)
		if err != nil {
			return V{}, err
		}
		if err := dayIncrement(inc, u); err != nil {
			return V{}, err
		}
		r, days := temporal.RoundTime(x.dt.Time, inc, u, m)
		dt := temporal.DateTime{Date: x.dt.Date.AddDays(days), Time: r}
		return c.result(&tDateTime{dt, x.cal}, dt.Check())
	})
	tMethod(c, "equals", 1, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
		y, err := iso.toDateTime(ctx, arg(a, 0), V{})
		if err != nil {
			return V{}, err
		}
		return boolv(x.dt == y.dt && x.cal == y.cal), nil
	})
	tMethod(c, "toZonedDateTime", 1, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
		z, err := iso.toZone(arg(a, 0))
		if err != nil {
			return V{}, err
		}
		o, err := iso.getOptions(ctx, arg(a, 1), false)
		if err != nil {
			return V{}, err
		}
		how := o.str("disambiguation", "compatible", "compatible", "earlier", "later", "reject")
		if o.err != nil {
			return V{}, o.err
		}
		n, err := z.Instant(x.dt, how)
		return t.zoned.result(&tZoned{n, z, x.cal}, err)
	})
	tMethod(c, "toPlainDate", 0, func(_ Ctx, x *tDateTime, _ []V) (V, error) { return t.date.make(&tDate{x.dt.Date, x.cal}), nil })
	tMethod(c, "toPlainTime", 0, func(_ Ctx, x *tDateTime, _ []V) (V, error) { return t.time.make(&tTime{x.dt.Time}), nil })
	tMethod(c, "toString", 0, func(ctx Ctx, x *tDateTime, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		show, n, m := o.calendarName(), o.digits(), o.mode("trunc")
		p := precision(n, o.timeUnit(o.unit("smallestUnit", false)))
		if o.err != nil {
			return V{}, o.err
		}
		s, err := dateTimeText(x.dt, p, m)
		return str(s + temporal.CalendarSuffix(x.cal, show)), err
	})
	tLocale[tDateTime](c, "any", "all")
	tJSON[tDateTime](c)
}

// dayIncrement checks the increment of a round method that allows days.
func dayIncrement(inc int, u temporal.Unit) error {
	if u == temporal.Day {
		return temporal.CheckIncrement(inc, 1, true)
	}
	return temporal.CheckIncrement(inc, u.MaxIncrement(), false)
}

func (iso *Isolate) installInstant(t *temporalClasses, class tClassMaker) {
	c := class("Instant", 1, func(ctx Ctx, a []V) (any, error) {
		n, err := ignition.ToBig(ctx, iso, arg(a, 0))
		if err != nil {
			return nil, err
		}
		return &tInstant{n}, temporal.CheckInstant(n)
	})
	t.instant = c
	tStatics(c, func(ctx Ctx, v, _ V) (V, error) {
		n, err := iso.toInstant(ctx, v)
		return c.result(&tInstant{n}, err)
	}, 1, func(ctx Ctx, a, b, _ V) (int, error) {
		x, err := iso.toInstant(ctx, a)
		if err != nil {
			return 0, err
		}
		y, err := iso.toInstant(ctx, b)
		if err != nil {
			return 0, err
		}
		return x.Cmp(y), nil
	}, 2)
	iso.method(c.own, "fromEpochMilliseconds", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		f, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if f != math.Trunc(f) || math.Abs(f) > 8.64e15 {
			return V{}, iso.throw("RangeError", "Invalid time value")
		}
		return c.make(&tInstant{msToNs(f)}), nil
	})
	iso.method(c.own, "fromEpochNanoseconds", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		n, err := ignition.ToBig(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return c.result(&tInstant{n}, temporal.CheckInstant(n))
	})
	tGetter(c, "epochMilliseconds", func(x *tInstant) V { return num(nsToMs(x.ns)) })
	tGetter(c, "epochNanoseconds", func(x *tInstant) V { return value.FromBigInt(x.ns) })
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tInstant, a []V) (V, error) {
			d, err := iso.toDuration(ctx, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			if neg {
				d = d.Negate()
			}
			n, err := d.AddToInstant(x.ns)
			return c.result(&tInstant{n}, err)
		})
	}
	add("add", false)
	add("subtract", true)
	until := func(name string, since bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tInstant, a []V) (V, error) {
			y, err := iso.toInstant(ctx, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			o, err := iso.difference(ctx, arg(a, 1), temporal.Hour, temporal.Nanosecond, temporal.Nanosecond, temporal.Second, since)
			if err != nil {
				return V{}, err
			}
			d, err := temporal.UntilInstant(x.ns, y, o)
			return t.durationOf(d, err, since)
		})
	}
	until("until", false)
	until("since", true)
	tMethod(c, "round", 1, func(ctx Ctx, x *tInstant, a []V) (V, error) {
		inc, u, m, err := iso.rounding(ctx, arg(a, 0), temporal.Hour)
		if err != nil {
			return V{}, err
		}
		if err := temporal.CheckIncrement(inc, int(temporal.Day.Nanos()/u.Nanos()), true); err != nil {
			return V{}, err
		}
		return c.make(&tInstant{temporal.RoundInstant(x.ns, u.Nanos()*int64(inc), m)}), nil
	})
	tMethod(c, "equals", 1, func(ctx Ctx, x *tInstant, a []V) (V, error) {
		y, err := iso.toInstant(ctx, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return boolv(x.ns.Cmp(y) == 0), nil
	})
	tMethod(c, "toString", 0, func(ctx Ctx, x *tInstant, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		n, m, u, tz := o.digits(), o.mode("trunc"), o.unit("smallestUnit", false), o.raw("timeZone")
		o.timeUnit(u)
		if o.err != nil {
			return V{}, o.err
		}
		var z *temporal.Zone
		if tz.Kind() != kindUndef {
			if z, err = iso.toZone(tz); err != nil {
				return V{}, err
			}
		}
		return str(instantText(x.ns, z, precision(n, u), m)), nil
	})
	tMethod(c, "toZonedDateTimeISO", 1, func(_ Ctx, x *tInstant, a []V) (V, error) {
		z, err := iso.toZone(arg(a, 0))
		return t.zoned.result(&tZoned{x.ns, z, temporal.ISO}, err)
	})
	tLocale[tInstant](c, "any", "all")
	tJSON[tInstant](c)
}

func (iso *Isolate) installZoned(t *temporalClasses, class tClassMaker) {
	c := class("ZonedDateTime", 2, func(ctx Ctx, a []V) (any, error) {
		n, err := ignition.ToBig(ctx, iso, arg(a, 0))
		if err != nil {
			return nil, err
		}
		if err := temporal.CheckInstant(n); err != nil {
			return nil, err
		}
		if arg(a, 1).Kind() != value.KindString {
			return nil, iso.typeError("Time zone must be a string")
		}
		z, err := temporal.ZoneByID(a[1].Str())
		if err != nil {
			return nil, err
		}
		cal, err := iso.calendarArg(arg(a, 2))
		return &tZoned{n, z, cal}, err
	})
	t.zoned = c
	tStatics(c, func(ctx Ctx, v, opts V) (V, error) {
		x, err := iso.toZoned(ctx, v, opts)
		return c.result(x, err)
	}, 1, func(ctx Ctx, a, b, _ V) (int, error) {
		x, err := iso.toZoned(ctx, a, V{})
		if err != nil {
			return 0, err
		}
		y, err := iso.toZoned(ctx, b, V{})
		if err != nil {
			return 0, err
		}
		return x.ns.Cmp(y.ns), nil
	}, 2)
	tDateGetters(c, tAllDate, func(x *tZoned) (temporal.Date, *temporal.Calendar) { return x.local().Date, x.cal })
	tTimeGetters(c, func(x *tZoned) temporal.Time { return x.local().Time })
	tGetter(c, "timeZoneId", func(x *tZoned) V { return str(x.zone.ID) })
	tGetter(c, "epochMilliseconds", func(x *tZoned) V { return num(nsToMs(x.ns)) })
	tGetter(c, "epochNanoseconds", func(x *tZoned) V { return value.FromBigInt(x.ns) })
	tGetter(c, "offset", func(x *tZoned) V { return str(temporal.FormatOffset(x.zone.Offset(x.ns))) })
	tGetter(c, "offsetNanoseconds", func(x *tZoned) V { return num(float64(x.zone.Offset(x.ns))) })
	day := func(x *tZoned) (d temporal.Date, from, to *big.Int, err error) {
		d = x.local().Date
		if from, err = x.zone.StartOfDay(d); err == nil {
			to, err = x.zone.StartOfDay(d.AddDays(1))
		}
		return
	}
	iso.getter(c.proto, "hoursInDay", "hoursInDay", func(_ Ctx, this V, _ []V) (V, error) {
		x, err := tSelf[tZoned](c, "hoursInDay", this)
		if err != nil {
			return V{}, err
		}
		_, from, to, err := day(x)
		if err != nil {
			return V{}, iso.temporalErr(err)
		}
		return num(float64(to.Sub(to, from).Int64()) / 3.6e12), nil
	})
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tZoned, a []V) (V, error) {
			d, con, err := iso.addArgs(ctx, a, neg)
			if err != nil {
				return V{}, err
			}
			n, err := d.AddToZoned(x.ns, x.zone, x.cal, con)
			return c.result(&tZoned{n, x.zone, x.cal}, err)
		})
	}
	add("add", false)
	add("subtract", true)
	tMethod(c, "with", 1, func(ctx Ctx, x *tZoned, a []V) (V, error) {
		f, err := iso.partial(ctx, arg(a, 0), x.cal, fOffset)
		if err != nil {
			return V{}, err
		}
		o, err := iso.zonedOptions(ctx, arg(a, 1), "prefer")
		if err != nil {
			return V{}, err
		}
		dt := x.local()
		d, err := x.cal.DateFrom(f.over(dt.Date, x.cal, true, true), o.constrain)
		if err != nil {
			return V{}, err
		}
		r, err := f.clock(dt.Time, o.constrain)
		if err != nil {
			return V{}, err
		}
		off := temporal.Offsets{Has: true, Ns: x.zone.Offset(x.ns)}
		if f.offset != nil {
			off = *f.offset
			off.Minutes = false
		}
		n, err := x.zone.Resolve(d, &r, off, o.how, o.use)
		return c.result(&tZoned{n, x.zone, x.cal}, err)
	})
	tMethod(c, "withPlainTime", 0, func(ctx Ctx, x *tZoned, a []V) (V, error) {
		d := x.local().Date
		if v := arg(a, 0); v.Kind() != kindUndef {
			y, err := iso.toTime(ctx, v, V{})
			if err != nil {
				return V{}, err
			}
			n, err := x.zone.Instant(temporal.DateTime{Date: d, Time: y.t}, "compatible")
			return c.result(&tZoned{n, x.zone, x.cal}, err)
		}
		n, err := x.zone.StartOfDay(d)
		return c.result(&tZoned{n, x.zone, x.cal}, err)
	})
	tMethod(c, "withTimeZone", 1, func(_ Ctx, x *tZoned, a []V) (V, error) {
		z, err := iso.toZone(arg(a, 0))
		return c.result(&tZoned{x.ns, z, x.cal}, err)
	})
	tMethod(c, "withCalendar", 1, func(_ Ctx, x *tZoned, a []V) (V, error) {
		cal, err := iso.toCalendar(arg(a, 0))
		return c.result(&tZoned{x.ns, x.zone, cal}, err)
	})
	until := func(name string, since bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tZoned, a []V) (V, error) {
			y, err := iso.toZoned(ctx, arg(a, 0), V{})
			if err != nil {
				return V{}, err
			}
			if err := sameCalendar(x.cal, y.cal); err != nil {
				return V{}, err
			}
			o, err := iso.difference(ctx, arg(a, 1), temporal.Year, temporal.Nanosecond, temporal.Nanosecond, temporal.Hour, since)
			if err != nil {
				return V{}, err
			}
			var d temporal.Duration
			if o.Largest.Date() {
				if !x.zone.Equal(y.zone) {
					return V{}, iso.throw("RangeError", "Time zones %s and %s are not the same", x.zone.ID, y.zone.ID)
				}
				d, err = temporal.UntilZoned(x.ns, y.ns, x.zone, x.cal, o)
			} else {
				d, err = temporal.UntilInstant(x.ns, y.ns, o)
			}
			return t.durationOf(d, err, since)
		})
	}
	until("until", false)
	until("since", true)
	tMethod(c, "round", 1, func(ctx Ctx, x *tZoned, a []V) (V, error) {
		inc, u, m, err := iso.rounding(ctx, arg(a, 0), temporal.Day)
		if err != nil {
			return V{}, err
		}
		if err := dayIncrement(inc, u); err != nil {
			return V{}, err
		}
		if u == temporal.Day {
			_, from, to, err := day(x)
			if err != nil {
				return V{}, err
			}
			gone, length := new(big.Int).Sub(x.ns, from), to.Sub(to, from)
			if gone.Cmp(length) >= 0 { // the clocks went back over midnight
				gone.Sub(length, big.NewInt(1))
			}
			n := temporal.Round(gone, length, m)
			n.Add(n, from)
			return c.result(&tZoned{n, x.zone, x.cal}, temporal.CheckInstant(n))
		}
		dt := x.local()
		r, days := temporal.RoundTime(dt.Time, inc, u, m)
		n, err := x.zone.Resolve(dt.Date.AddDays(days), &r, temporal.Offsets{Has: true, Ns: x.zone.Offset(x.ns)}, "compatible", "prefer")
		return c.result(&tZoned{n, x.zone, x.cal}, err)
	})
	tMethod(c, "equals", 1, func(ctx Ctx, x *tZoned, a []V) (V, error) {
		y, err := iso.toZoned(ctx, arg(a, 0), V{})
		if err != nil {
			return V{}, err
		}
		return boolv(x.ns.Cmp(y.ns) == 0 && x.zone.Equal(y.zone) && x.cal == y.cal), nil
	})
	tMethod(c, "startOfDay", 0, func(_ Ctx, x *tZoned, _ []V) (V, error) {
		n, err := x.zone.StartOfDay(x.local().Date)
		return c.result(&tZoned{n, x.zone, x.cal}, err)
	})
	tMethod(c, "getTimeZoneTransition", 1, func(ctx Ctx, x *tZoned, a []V) (V, error) {
		v := arg(a, 0)
		if v.Kind() == kindUndef {
			return V{}, iso.typeError("direction is required")
		}
		if v.Kind() == value.KindString {
			o := iso.newObj(nil)
			o.Set("direction", v)
			v = value.FromObject(o)
		}
		o, err := iso.getOptions(ctx, v, false)
		if err != nil {
			return V{}, err
		}
		dir := o.str("direction", "", "next", "previous")
		if dir == "" {
			o.fail("direction is required")
		}
		if o.err != nil {
			return V{}, o.err
		}
		n := x.zone.Transition(x.ns, dir == "next")
		if n == nil {
			return value.Null(), nil
		}
		return c.make(&tZoned{n, x.zone, x.cal}), nil
	})
	tMethod(c, "toInstant", 0, func(_ Ctx, x *tZoned, _ []V) (V, error) { return t.instant.make(&tInstant{x.ns}), nil })
	tMethod(c, "toPlainDate", 0, func(_ Ctx, x *tZoned, _ []V) (V, error) { return t.date.make(&tDate{x.local().Date, x.cal}), nil })
	tMethod(c, "toPlainTime", 0, func(_ Ctx, x *tZoned, _ []V) (V, error) { return t.time.make(&tTime{x.local().Time}), nil })
	tMethod(c, "toPlainDateTime", 0, func(_ Ctx, x *tZoned, _ []V) (V, error) {
		return t.dateTime.make(&tDateTime{x.local(), x.cal}), nil
	})
	tMethod(c, "toString", 0, func(ctx Ctx, x *tZoned, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		show, n := o.calendarName(), o.digits()
		off := o.str("offset", "auto", "auto", "never")
		m, u := o.mode("trunc"), o.unit("smallestUnit", false)
		zone := o.str("timeZoneName", "auto", "auto", "never", "critical")
		o.timeUnit(u)
		if o.err != nil {
			return V{}, o.err
		}
		return str(x.text(precision(n, u), m, show, off, zone)), nil
	})
	tLocale[tZoned](c, "any", "all")
	tJSON[tZoned](c)
}

func (iso *Isolate) installMonths(t *temporalClasses, class tClassMaker) {
	c := class("PlainYearMonth", 2, func(ctx Ctx, a []V) (any, error) {
		n, err := iso.wholes(ctx, a, -1, -1)
		if err != nil {
			return nil, err
		}
		cal, err := iso.calendarArg(arg(a, 2))
		if err != nil {
			return nil, err
		}
		day, err := iso.wholes(ctx, a[min(len(a), 3):], 1)
		if err != nil {
			return nil, err
		}
		d := temporal.Date{Year: n[0], Month: n[1], Day: day[0]}
		if n[1] < 1 || n[1] > 12 || day[0] < 1 || max(n[0], -n[0]) > 1e6 || day[0] > temporal.DaysInMonth(n[0], n[1]) {
			return nil, iso.throw("RangeError", "Invalid time value")
		}
		return &tMonth{d, cal}, d.CheckMonth()
	})
	t.month = c
	tStatics(c, func(ctx Ctx, v, opts V) (V, error) {
		x, err := iso.toMonth(ctx, v, opts)
		return c.result(x, err)
	}, 1, func(ctx Ctx, a, b, _ V) (int, error) {
		x, err := iso.toMonth(ctx, a, V{})
		if err != nil {
			return 0, err
		}
		y, err := iso.toMonth(ctx, b, V{})
		if err != nil {
			return 0, err
		}
		return x.d.Compare(y.d), nil
	}, 2)
	tDateGetters(c, "era eraYear year month monthCode daysInYear daysInMonth monthsInYear inLeapYear", func(x *tMonth) (temporal.Date, *temporal.Calendar) { return x.d, x.cal })
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tMonth, a []V) (V, error) {
			d, con, err := iso.addArgs(ctx, a, neg)
			if err != nil {
				return V{}, err
			}
			r, err := d.AddToMonth(x.d, x.cal, con)
			return c.result(&tMonth{r, x.cal}, err)
		})
	}
	add("add", false)
	add("subtract", true)
	tMethod(c, "with", 1, func(ctx Ctx, x *tMonth, a []V) (V, error) {
		f, err := iso.partial(ctx, arg(a, 0), x.cal, fMonth)
		if err != nil {
			return V{}, err
		}
		con, err := iso.overflow(ctx, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		d, err := x.cal.YearMonthFrom(f.over(x.d, x.cal, false, true), con)
		return c.result(&tMonth{d, x.cal}, err)
	})
	until := func(name string, since bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tMonth, a []V) (V, error) {
			y, err := iso.toMonth(ctx, arg(a, 0), V{})
			if err != nil {
				return V{}, err
			}
			if err := sameCalendar(x.cal, y.cal); err != nil {
				return V{}, err
			}
			o, err := iso.difference(ctx, arg(a, 1), temporal.Year, temporal.Month, temporal.Month, temporal.Year, since)
			if err != nil {
				return V{}, err
			}
			d, err := temporal.UntilMonth(x.d, y.d, x.cal, o)
			return t.durationOf(d, err, since)
		})
	}
	until("until", false)
	until("since", true)
	tMethod(c, "equals", 1, func(ctx Ctx, x *tMonth, a []V) (V, error) {
		y, err := iso.toMonth(ctx, arg(a, 0), V{})
		if err != nil {
			return V{}, err
		}
		return boolv(x.d == y.d && x.cal == y.cal), nil
	})
	tMethod(c, "toPlainDate", 1, func(ctx Ctx, x *tMonth, a []V) (V, error) {
		if !arg(a, 0).IsObject() {
			return V{}, iso.typeError("Expected an object with a day")
		}
		f, err := iso.fields(ctx, a[0], x.cal, "day")
		if err != nil {
			return V{}, err
		}
		d, err := x.cal.DateFrom(f.over(x.d, x.cal, false, true), true)
		return t.date.result(&tDate{d, x.cal}, err)
	})
	tMethod(c, "toString", 0, func(ctx Ctx, x *tMonth, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		return str(monthText(x, o.calendarName())), o.err
	})
	tLocale[tMonth](c, "year-month", "year-month")
	tJSON[tMonth](c)

	md := class("PlainMonthDay", 2, func(ctx Ctx, a []V) (any, error) {
		n, err := iso.wholes(ctx, a, -1, -1)
		if err != nil {
			return nil, err
		}
		cal, err := iso.calendarArg(arg(a, 2))
		if err != nil {
			return nil, err
		}
		year, err := iso.wholes(ctx, a[min(len(a), 3):], 1972)
		if err != nil {
			return nil, err
		}
		d, err := temporal.NewDate(year[0], n[0], n[1], false)
		return &tMonthDay{d, cal}, err
	})
	t.monthDay = md
	tStatics(md, func(ctx Ctx, v, opts V) (V, error) {
		x, err := iso.toMonthDay(ctx, v, opts)
		return md.result(x, err)
	}, 1, nil, 0)
	tDateGetters(md, "monthCode day", func(x *tMonthDay) (temporal.Date, *temporal.Calendar) { return x.d, x.cal })
	tMethod(md, "with", 1, func(ctx Ctx, x *tMonthDay, a []V) (V, error) {
		f, err := iso.partial(ctx, arg(a, 0), x.cal, fMonthDay)
		if err != nil {
			return V{}, err
		}
		con, err := iso.overflow(ctx, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		d, err := x.cal.MonthDayFrom(f.over(x.d, x.cal, true, false), con)
		return md.result(&tMonthDay{d, x.cal}, err)
	})
	tMethod(md, "equals", 1, func(ctx Ctx, x *tMonthDay, a []V) (V, error) {
		y, err := iso.toMonthDay(ctx, arg(a, 0), V{})
		if err != nil {
			return V{}, err
		}
		return boolv(x.d == y.d && x.cal == y.cal), nil
	})
	tMethod(md, "toPlainDate", 1, func(ctx Ctx, x *tMonthDay, a []V) (V, error) {
		if !arg(a, 0).IsObject() {
			return V{}, iso.typeError("Expected an object with a year")
		}
		f, err := iso.fields(ctx, a[0], x.cal, "era eraYear year")
		if err != nil {
			return V{}, err
		}
		d, err := x.cal.DateFrom(f.over(x.d, x.cal, true, false), true)
		return t.date.result(&tDate{d, x.cal}, err)
	})
	tMethod(md, "toString", 0, func(ctx Ctx, x *tMonthDay, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		return str(monthDayText(x, o.calendarName())), o.err
	})
	tLocale[tMonthDay](md, "month-day", "month-day")
	tJSON[tMonthDay](md)
}

func (iso *Isolate) installDuration(t *temporalClasses, class tClassMaker) {
	c := class("Duration", 0, func(ctx Ctx, a []V) (any, error) {
		var d temporal.Duration
		for i := range d {
			if v := arg(a, i); v.Kind() != kindUndef {
				var err error
				if d[i], err = iso.integral(ctx, v); err != nil {
					return nil, err
				}
			}
		}
		d, err := d.Check()
		return &tDuration{d}, err
	})
	t.duration = c
	tStatics(c, func(ctx Ctx, v, _ V) (V, error) {
		d, err := iso.toDuration(ctx, v)
		return c.result(&tDuration{d}, err)
	}, 1, func(ctx Ctx, a, b, opts V) (int, error) {
		x, err := iso.toDuration(ctx, a)
		if err != nil {
			return 0, err
		}
		y, err := iso.toDuration(ctx, b)
		if err != nil {
			return 0, err
		}
		o, err := iso.getOptions(ctx, opts, false)
		if err != nil {
			return 0, err
		}
		v := o.raw("relativeTo")
		if o.err != nil {
			return 0, o.err
		}
		rel, err := iso.relative(ctx, v)
		if err != nil {
			return 0, err
		}
		return x.Compare(y, rel)
	}, 2)
	for i, name := range tDurationFields {
		tGetter(c, name, func(x *tDuration) V { return num(x.d[i]) })
	}
	tGetter(c, "sign", func(x *tDuration) V { return intv(x.d.Sign()) })
	tGetter(c, "blank", func(x *tDuration) V { return boolv(x.d.Sign() == 0) })
	tMethod(c, "with", 1, func(ctx Ctx, x *tDuration, a []V) (V, error) {
		if !arg(a, 0).IsObject() {
			return V{}, iso.typeError("Expected an object with duration fields")
		}
		d, err := iso.durationFields(ctx, a[0], x.d)
		return c.result(&tDuration{d}, err)
	})
	tMethod(c, "negated", 0, func(_ Ctx, x *tDuration, _ []V) (V, error) { return c.make(&tDuration{x.d.Negate()}), nil })
	tMethod(c, "abs", 0, func(_ Ctx, x *tDuration, _ []V) (V, error) { return c.make(&tDuration{x.d.Abs()}), nil })
	add := func(name string, neg bool) {
		tMethod(c, name, 1, func(ctx Ctx, x *tDuration, a []V) (V, error) {
			d, err := iso.toDuration(ctx, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			if neg {
				d = d.Negate()
			}
			d, err = x.d.Add(d)
			return c.result(&tDuration{d}, err)
		})
	}
	add("add", false)
	add("subtract", true)
	tMethod(c, "round", 1, func(ctx Ctx, x *tDuration, a []V) (V, error) {
		o, err := iso.roundTo(ctx, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		large, relV := o.unit("largestUnit", true), o.raw("relativeTo")
		if o.err != nil {
			return V{}, o.err
		}
		rel, err := iso.relative(ctx, relV)
		if err != nil {
			return V{}, err
		}
		r := temporal.Rounding{Largest: large, Increment: o.increment(), Mode: o.mode("halfExpand"), Smallest: o.unit("smallestUnit", false)}
		if o.err != nil {
			return V{}, o.err
		}
		if large == temporal.NoUnit && r.Smallest == temporal.NoUnit {
			return V{}, iso.throw("RangeError", "smallestUnit or largestUnit is required")
		}
		if r.Smallest == temporal.NoUnit {
			r.Smallest = temporal.Nanosecond
		}
		if large == temporal.NoUnit || large == temporal.Auto {
			r.Largest = temporal.Larger(x.d.Largest(), r.Smallest)
		}
		if r.Largest > r.Smallest {
			return V{}, iso.throw("RangeError", "smallestUnit must be smaller than largestUnit.")
		}
		if n := r.Smallest.MaxIncrement(); n > 0 {
			if err := temporal.CheckIncrement(r.Increment, n, false); err != nil {
				return V{}, err
			}
		}
		if r.Increment > 1 && r.Smallest.Date() && r.Largest != r.Smallest {
			return V{}, iso.throw("RangeError", "roundingIncrement value is out of range.")
		}
		d, err := x.d.Round(r, rel)
		return c.result(&tDuration{d}, err)
	})
	tMethod(c, "total", 1, func(ctx Ctx, x *tDuration, a []V) (V, error) {
		v := arg(a, 0)
		if v.Kind() == value.KindString {
			o := iso.newObj(nil)
			o.Set("unit", v)
			v = value.FromObject(o)
		} else if v.Kind() == kindUndef {
			return V{}, iso.typeError("Options must be an object or a unit")
		}
		o, err := iso.getOptions(ctx, v, false)
		if err != nil {
			return V{}, err
		}
		relV := o.raw("relativeTo")
		if o.err != nil {
			return V{}, o.err
		}
		rel, err := iso.relative(ctx, relV)
		if err != nil {
			return V{}, err
		}
		u := o.unit("unit", false)
		if u == temporal.NoUnit {
			o.fail("unit is required")
		}
		if o.err != nil {
			return V{}, o.err
		}
		f, err := x.d.Total(u, rel)
		return num(f), err
	})
	tMethod(c, "toString", 0, func(ctx Ctx, x *tDuration, a []V) (V, error) {
		o, err := iso.getOptions(ctx, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		n, m, u := o.digits(), o.mode("trunc"), o.unit("smallestUnit", false)
		if o.timeUnit(u); u == temporal.Minute {
			o.fail("smallestUnit value is out of range.")
		}
		if o.err != nil {
			return V{}, o.err
		}
		s, err := x.d.FormatRounded(precision(n, u), m)
		return str(s), err
	})
	tMethod(c, "toLocaleString", 0, func(ctx Ctx, x *tDuration, a []V) (V, error) {
		iso.intlWho = "Temporal.Duration.prototype.toLocaleString"
		f, err := iso.newDurationFormat(ctx, arg(a, 0), arg(a, 1))
		if err != nil {
			return V{}, err
		}
		l, _ := f.parts(x.d)
		return str(joinPartList(l)), nil
	})
	tJSON[tDuration](c)
}

func (iso *Isolate) installNow(t *temporalClasses, ns *value.Object) {
	now := iso.newObj(iso.objProto)
	ns.Define("Now", value.FromObject(now), value.HiddenFlags)
	iso.tag(now, "Temporal.Now")
	clock := func() *big.Int { return msToNs(float64(time.Now().UnixMilli())) }
	iso.method(now, "timeZoneId", 0, func(Ctx, V, []V) (V, error) { return str(iso.zoneName()), nil })
	iso.method(now, "instant", 0, func(Ctx, V, []V) (V, error) { return t.instant.make(&tInstant{clock()}), nil })
	local := func(name string, mk func(z *tZoned) V) {
		iso.method(now, name, 0, func(_ Ctx, _ V, a []V) (V, error) {
			v := arg(a, 0)
			if v.Kind() == kindUndef {
				v = str(iso.zoneName())
			}
			z, err := iso.toZone(v)
			if err != nil {
				return V{}, iso.temporalErr(err)
			}
			return mk(&tZoned{clock(), z, temporal.ISO}), nil
		})
	}
	local("plainDateTimeISO", func(z *tZoned) V { return t.dateTime.make(&tDateTime{z.local(), z.cal}) })
	local("zonedDateTimeISO", func(z *tZoned) V { return t.zoned.make(z) })
	local("plainDateISO", func(z *tZoned) V { return t.date.make(&tDate{z.local().Date, z.cal}) })
	local("plainTimeISO", func(z *tZoned) V { return t.time.make(&tTime{z.local().Time}) })
}

// --- Intl.DateTimeFormat ---

// temporalLocale implements the toLocaleString methods.
func (iso *Isolate) temporalLocale(ctx Ctx, x any, locales, opts V, need, def string) (V, error) {
	required, defaults := "any", "all"
	switch need {
	case "date", "time":
		required, defaults = need, need
	}
	z, zoned := x.(*tZoned)
	if zoned && opts.IsObject() {
		tz, err := ignition.GetV(ctx, iso, opts, "timeZone")
		if err != nil {
			return V{}, err
		}
		if tz.Kind() != kindUndef {
			return V{}, iso.typeError("Invalid option : timeZone")
		}
	}
	f, err := iso.newDateFormat(ctx, locales, opts, required, defaults)
	if err != nil {
		return V{}, err
	}
	if (need == "year-month" || need == "month-day") && f.timeStyle != "" {
		return V{}, iso.typeError("Invalid option : timeStyle")
	}
	if zoned {
		if z.cal != temporal.ISO && z.cal.ID != f.ca {
			return V{}, iso.throw("RangeError", "Calendar %s does not match %s", z.cal.ID, f.ca)
		}
		g := *f
		g.pat, g.ranges = "", nil
		g.tz, g.zone = z.zone.ID, time.FixedZone("", int(z.zone.Offset(z.ns)/1e9))
		if l, err := time.LoadLocation(z.zone.ID); err == nil {
			g.zone = l
		}
		if f.plain && g.dateStyle+g.timeStyle == "" {
			g.tzName = cmp.Or(g.tzName, "short")
		}
		return str(joinPartList(g.parts(nsToMs(z.ns)))), nil
	}
	g, ms, err := iso.temporalFormat(f, x)
	if err != nil {
		return V{}, err
	}
	return str(joinPartList(g.parts(ms))), nil
}

// temporalFormat makes the format with which f shows x: only the parts that x
// has, or its usual parts if f was made without any.
func (iso *Isolate) temporalFormat(f *dateFormat, x any) (*dateFormat, float64, error) {
	g := *f
	g.pat = ""
	g.bound = V{}
	var cal *temporal.Calendar
	var dt temporal.DateTime
	var date, year, day, clock, strict bool
	switch x := x.(type) {
	case *tInstant:
		if f.plain {
			g.year, g.month, g.day, g.hour, g.minute, g.second = "numeric", "numeric", "numeric", "numeric", "numeric", "numeric"
		}
		return &g, nsToMs(x.ns), nil
	case *tDate:
		cal, dt.Date, date, year, day = x.cal, x.d, true, true, true
	case *tDateTime:
		cal, dt, date, year, day, clock = x.cal, x.dt, true, true, true, true
	case *tTime:
		dt, clock = temporal.DateTime{Date: temporal.Date{Year: 1970, Month: 1, Day: 1}, Time: x.t}, true
	case *tMonth:
		cal, dt.Date, date, year, strict = x.cal, x.d, true, true, true
	case *tMonthDay:
		cal, dt.Date, date, day, strict = x.cal, x.d, true, true, true
	default:
		return nil, 0, iso.typeError("%s cannot be formatted by Intl.DateTimeFormat", "Temporal.ZonedDateTime")
	}
	if cal != nil && cal.ID != f.ca && (strict || cal != temporal.ISO) {
		return nil, 0, iso.throw("RangeError", "Calendar %s does not match %s", cal.ID, f.ca)
	}
	g.zone, g.tzName = time.UTC, ""
	if f.plain {
		g.year, g.month, g.day, g.hour, g.minute, g.second = "", "", "", "", "", ""
		if date {
			g.month = "numeric"
		}
		if year {
			g.year = "numeric"
		}
		if day {
			g.day = "numeric"
		}
		if clock {
			g.hour, g.minute, g.second = "numeric", "numeric", "numeric"
		}
		if !year {
			g.era = ""
		}
		return &g, nsToMs(dt.UTC()), nil
	}
	if !date {
		g.dateStyle, g.weekday, g.era, g.year, g.month, g.day = "", "", "", "", "", ""
	}
	if !clock {
		g.timeStyle, g.dayPeriod, g.hour, g.minute, g.second, g.frac = "", "", "", "", "", 0
	} else if g.timeStyle == "full" || g.timeStyle == "long" {
		g.timeStyle = "medium"
	}
	if strict {
		g.month = map[string]string{"full": "long", "long": "long", "medium": "short", "short": "numeric", "": g.month}[g.dateStyle]
		if g.dateStyle != "" {
			g.year, g.day = "numeric", "numeric"
			if g.dateStyle == "short" {
				g.year = "2-digit"
			}
		}
		g.dateStyle, g.weekday = "", ""
		if !year {
			g.year, g.era = "", ""
		}
		if !day {
			g.day = ""
		}
	}
	if g.dateStyle+g.timeStyle+g.weekday+g.year+g.month+g.day+g.dayPeriod+g.hour+g.minute+g.second == "" && g.frac == 0 {
		return nil, 0, iso.typeError("The format has none of the fields of the value")
	}
	return &g, nsToMs(dt.UTC()), nil
}
