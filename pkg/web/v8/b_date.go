package v8

import (
	"fmt"
	"math"
	"strings"
	"time"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

const (
	msDay   = 86400000
	maxDate = 8.64e15
)

// daysFrom returns the days from 1970-01-01 to the given proleptic Gregorian
// date; m counts from 0 and may be out of range.
func daysFrom(y, m float64) float64 {
	y += math.Floor(m / 12)
	m = math.Mod(m, 12)
	if m < 0 {
		m += 12
	}
	mi := int(m)
	yy := y
	if mi < 2 {
		yy--
	}
	era := math.Floor(yy / 400)
	yoe := yy - era*400
	doy := float64((153*((mi+10)%12) + 2) / 5)
	return era*146097 + yoe*365 + math.Floor(yoe/4) - math.Floor(yoe/100) + doy - 719468
}

func makeTime(h, m, s, ms float64) float64 {
	if !finiteAll(h, m, s, ms) {
		return math.NaN()
	}
	return math.Trunc(h)*3600000 + math.Trunc(m)*60000 + math.Trunc(s)*1000 + math.Trunc(ms)
}

func finiteAll(l ...float64) bool {
	for _, f := range l {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
	}
	return true
}

func makeDay(y, m, d float64) float64 {
	if !finiteAll(y, m, d) {
		return math.NaN()
	}
	y, m, d = math.Trunc(y), math.Trunc(m), math.Trunc(d)
	if math.Abs(y) > 1e6 || math.Abs(m) > 1e7 {
		return math.NaN()
	}
	return daysFrom(y, m) + d - 1
}

func timeClip(t float64) float64 {
	if !finiteAll(t) || math.Abs(t) > maxDate {
		return math.NaN()
	}
	return math.Trunc(t) + 0
}

// zoneAt returns the offset in ms of loc at a UTC time.
func zoneAt(loc *time.Location, utc float64) float64 {
	_, off := time.UnixMilli(int64(utc)).In(loc).Zone()
	return float64(off) * 1000
}

// toUTC converts a local time. A time skipped or repeated by a clock change
// is read with the offset from before the change.
func toUTC(loc *time.Location, t float64) float64 {
	if !finiteAll(t) || math.Abs(t) > maxDate+msDay {
		return math.NaN()
	}
	before, after := zoneAt(loc, t-msDay), zoneAt(loc, t+msDay)
	if zoneAt(loc, t-before) == before || before == after {
		return t - before
	}
	if zoneAt(loc, t-after) == after {
		return t - after
	}
	return t - before
}

type dateFields struct {
	y, mon, d, h, min, s, ms, wd int
}

func splitDate(t float64) (f dateFields) {
	day := math.Floor(t / msDay)
	r := int(t - day*msDay)
	f.h, f.min, f.s, f.ms = r/3600000, r/60000%60, r/1000%60, r%1000
	f.wd = int(math.Mod(math.Mod(day+4, 7)+7, 7))
	z := int(day) + 719468
	era := z / 146097
	if z < 0 {
		era = (z - 146096) / 146097
	}
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	f.d = doy - (153*mp+2)/5 + 1
	f.mon = (mp + 2) % 12
	f.y = yoe + era*400
	if f.mon < 2 {
		f.y++
	}
	return f
}

func (f dateFields) join() float64 {
	return makeDay(float64(f.y), float64(f.mon), float64(f.d))*msDay + makeTime(float64(f.h), float64(f.min), float64(f.s), float64(f.ms))
}

var (
	dayNames   = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	monthNames = [...]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
)

func yearString(y int) string {
	if y < 0 {
		return fmt.Sprintf("-%04d", -y)
	}
	return fmt.Sprintf("%04d", y)
}

func isoYear(y int) string {
	if y < 0 {
		return fmt.Sprintf("-%06d", -y)
	}
	if y > 9999 {
		return fmt.Sprintf("+%06d", y)
	}
	return fmt.Sprintf("%04d", y)
}

// zoneNames has the long names of common abbreviations, by offset in hours
// where one abbreviation is used for several zones.
var zoneNames = map[string]string{
	"UTC": "Coordinated Universal Time", "GMT": "Greenwich Mean Time", "BST": "British Summer Time", "WET": "Western European Standard Time",
	"WEST": "Western European Summer Time", "CET": "Central European Standard Time", "CEST": "Central European Summer Time",
	"EET": "Eastern European Standard Time", "EEST": "Eastern European Summer Time", "MSK": "Moscow Standard Time",
	"EST": "Eastern Standard Time", "EDT": "Eastern Daylight Time", "CST": "Central Standard Time", "CDT": "Central Daylight Time",
	"MST": "Mountain Standard Time", "MDT": "Mountain Daylight Time", "PST": "Pacific Standard Time", "PDT": "Pacific Daylight Time",
	"AKST": "Alaska Standard Time", "AKDT": "Alaska Daylight Time", "HST": "Hawaii-Aleutian Standard Time", "HDT": "Hawaii-Aleutian Daylight Time",
	"AST": "Atlantic Standard Time", "ADT": "Atlantic Daylight Time", "NST": "Newfoundland Standard Time", "NDT": "Newfoundland Daylight Time",
	"JST": "Japan Standard Time", "KST": "Korean Standard Time", "IST": "India Standard Time", "HKT": "Hong Kong Standard Time",
	"SAST": "South Africa Standard Time", "WAT": "West Africa Standard Time", "EAT": "East Africa Time", "CAT": "Central Africa Time",
	"AEST": "Australian Eastern Standard Time", "AEDT": "Australian Eastern Daylight Time", "ACST": "Australian Central Standard Time",
	"ACDT": "Australian Central Daylight Time", "AWST": "Australian Western Standard Time", "NZST": "New Zealand Standard Time", "NZDT": "New Zealand Daylight Time",
}

func zoneLongName(loc *time.Location, utc float64) string {
	ab, off := time.UnixMilli(int64(utc)).In(loc).Zone()
	switch {
	case ab == "CST" && off == 8*3600:
		return "China Standard Time"
	case ab == "IST" && off == 3600:
		return "Irish Standard Time"
	case ab == "IST" && off == 2*3600:
		return "Israel Standard Time"
	}
	if n := zoneNames[ab]; n != "" {
		return n
	}
	if strings.ContainsAny(ab, "+-0123456789") || ab == "" {
		return "GMT" + offsetString(off/60, ":")
	}
	return ab
}

func offsetString(min int, sep string) string {
	s := "+"
	if min < 0 {
		s, min = "-", -min
	}
	return fmt.Sprintf("%s%02d%s%02d", s, min/60, sep, min%60)
}

func dateString(f dateFields) string {
	return fmt.Sprintf("%s %s %02d %s", dayNames[f.wd][:3], monthNames[f.mon][:3], f.d, yearString(f.y))
}

func timeString(loc *time.Location, f dateFields, utc float64) string {
	return fmt.Sprintf("%02d:%02d:%02d GMT%s (%s)", f.h, f.min, f.s, offsetString(int(zoneAt(loc, utc))/60000, ""), zoneLongName(loc, utc))
}

func isoString(ms float64) string {
	f := splitDate(ms)
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ", isoYear(f.y), f.mon+1, f.d, f.h, f.min, f.s, f.ms)
}

// parseISODate reads the ECMAScript date time format.
func parseISODate(loc *time.Location, s string) (float64, bool) {
	i := 0
	digits := func(n int) (int, bool) {
		if i+n > len(s) {
			return 0, false
		}
		v := 0
		for _, c := range []byte(s[i : i+n]) {
			if c < '0' || c > '9' {
				return 0, false
			}
			v = v*10 + int(c-'0')
		}
		i += n
		return v, true
	}
	eat := func(c byte) bool {
		if i < len(s) && s[i] == c {
			i++
			return true
		}
		return false
	}
	f := dateFields{mon: 0, d: 1}
	var ok bool
	switch {
	case eat('+'):
		f.y, ok = digits(6)
	case eat('-'):
		if f.y, ok = digits(6); f.y == 0 {
			return 0, false
		}
		f.y = -f.y
	default:
		f.y, ok = digits(4)
	}
	if !ok {
		return 0, false
	}
	if eat('-') {
		m, ok := digits(2)
		if !ok || m < 1 || m > 12 {
			return 0, false
		}
		f.mon = m - 1
		if eat('-') {
			if f.d, ok = digits(2); !ok || f.d < 1 || f.d > 31 {
				return 0, false
			}
		}
	}
	if i == len(s) {
		return f.join(), true
	}
	// Date-only forms may carry a trailing Z: 1970Z, 1970-01Z, 1970-01-01Z.
	if eat('Z') {
		if i == len(s) {
			return f.join(), true
		}
		return 0, false
	}
	if !eat('T') {
		return 0, false
	}
	if f.h, ok = digits(2); !ok || !eat(':') {
		return 0, false
	}
	if f.min, ok = digits(2); !ok {
		return 0, false
	}
	if eat(':') {
		if f.s, ok = digits(2); !ok {
			return 0, false
		}
		if eat('.') {
			n := 0
			for scale := 100; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
				f.ms += int(s[i]-'0') * scale
				scale /= 10
				n++
			}
			if n == 0 {
				return 0, false
			}
		}
	}
	if f.min > 59 || f.s > 59 || f.h > 24 || f.h == 24 && f.min+f.s+f.ms > 0 {
		return 0, false
	}
	t := f.join()
	if i == len(s) {
		return toUTC(loc, t), true
	}
	if eat('Z') {
		return t, i == len(s)
	}
	sign := 1
	if eat('-') {
		sign = -1
	} else if !eat('+') {
		return 0, false
	}
	h, ok := digits(2)
	if !ok {
		return 0, false
	}
	eat(':')
	m, ok := digits(2)
	if !ok || i != len(s) || h > 23 || m > 59 {
		return 0, false
	}
	return t - float64(sign*(h*60+m)*60000), true
}

var dateZones = map[string]int{"ut": 0, "utc": 0, "gmt": 0, "z": 0, "cdt": -5, "cst": -6, "edt": -4, "est": -5, "mdt": -6, "mst": -7, "pdt": -7, "pst": -8}

// parseLegacyDate reads the free formats that browsers accept: words before
// the first number and text in parentheses are ignored.
func parseLegacyDate(loc *time.Location, s string) (float64, bool) {
	var day []int
	var clock []int
	month, ampm := 0, -1
	zone, zh, zm := 0, -1, -1 // sign, hours and minutes
	timeDone, seen := false, false
	i := 0
	number := func() (n, l int) {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			if n < 1e9 {
				n = n*10 + int(s[i]-'0')
			}
			i++
			l++
		}
		return n, l
	}
	digit := func() bool { return i < len(s) && s[i] >= '0' && s[i] <= '9' }
	eat := func(c byte) bool {
		if i < len(s) && s[i] == c {
			i++
			return true
		}
		return false
	}
	expecting := func(n int) bool {
		return !timeDone && (len(clock) == 1 && n < 60 || len(clock) == 2 && n < 60 || len(clock) == 3 && n < 1000)
	}
	for i < len(s) {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			n, _ := number()
			seen = true
			switch {
			case eat(':'):
				if eat(':') {
					if len(clock) > 0 {
						return 0, false
					}
					clock = append(clock, n, 0)
				} else {
					if len(clock) >= 4 || timeDone {
						return 0, false
					}
					clock = append(clock, n)
					eat('.')
				}
			case i < len(s) && s[i] == '.' && expecting(n):
				i++
				clock = append(clock, n)
				if !digit() {
					return 0, false
				}
				ms, scale := 0, 100
				for ; digit(); i++ {
					ms += int(s[i]-'0') * scale
					scale /= 10
				}
				for len(clock) < 3 {
					clock = append(clock, 0)
				}
				clock = append(clock[:3], ms)
				timeDone = true
			case zone != 0 && zh >= 0 && zm < 0:
				zm = n
			case expecting(n):
				clock = append(clock, n)
				timeDone = true
				if i < len(s) && !strings.ContainsRune(" \t\n\r\v\f+-zZ\u00a0", rune(s[i])) && s[i] < 0x80 {
					return 0, false
				}
			default:
				eat('.')
				if len(day) >= 3 {
					return 0, false
				}
				day = append(day, n)
				eat('-')
			}
		case c|32 >= 'a' && c|32 <= 'z':
			j := i
			for i < len(s) && (s[i]|32 >= 'a' && s[i]|32 <= 'z' || s[i] >= 0x80 && !strings.HasPrefix(s[i:], "\u00a0") && !strings.HasPrefix(s[i:], "\u202f")) {
				i++
			}
			w := strings.ToLower(s[j:i])
			mi := 0
			if len(w) >= 3 {
				for k, m := range monthNames {
					if strings.ToLower(m[:3]) == w[:3] {
						mi = k + 1
					}
				}
			}
			tz, isZone := dateZones[w]
			switch {
			case (w == "am" || w == "pm") && len(clock) > 0:
				ampm = 0
				if w == "pm" {
					ampm = 12
				}
			case mi > 0:
				month = mi
				eat('-')
			case isZone && seen:
				zone, zh, zm = 1, tz, 0
				if tz < 0 {
					zone, zh = -1, -tz
				}
			default:
				if seen || digit() {
					return 0, false
				}
			}
		case (c == '+' || c == '-') && (zone != 0 && zh == 0 && zm == 0 || len(clock) > 0):
			i++
			zone = 1
			if c == '-' {
				zone = -1
			}
			n, l := 0, 0
			if digit() {
				n, l = number()
			}
			seen = true
			switch {
			case i < len(s) && s[i] == ':':
				zh, zm = n, -1
			case l == 1 || l == 2:
				zh, zm = n, 0
			case l == 3 || l == 4:
				zh, zm = n/100, n%100
			default:
				return 0, false
			}
		case (c == '+' || c == '-' || c == ')') && seen:
			return 0, false
		case c == '_':
			// Underscore is not a date separator: "x_2" and "Jan_01_2000" are invalid.
			return 0, false
		case c == '(':
			depth := 0
			for i < len(s) {
				if s[i] == '(' {
					depth++
				} else if s[i] == ')' {
					depth--
				}
				i++
				if depth == 0 {
					break
				}
			}
		default:
			i++
		}
	}
	if len(day) < 1 {
		return 0, false
	}
	n := len(day)
	for len(day) < 3 {
		day = append(day, 1)
	}
	isDay := func(n int) bool { return n >= 1 && n <= 31 }
	y, m, d := 0, 0, 0
	switch {
	case month == 0 && n == 3 && !isDay(day[0]):
		y, m, d = day[0], day[1], day[2]
	case month == 0:
		m, d = day[0], day[1]
		if n == 3 {
			y = day[2]
		}
	case n == 1:
		m, d = month, day[0]
	case !isDay(day[0]):
		y, m, d = day[0], month, day[1]
	default:
		y, m, d = day[1], month, day[0]
	}
	if month > 0 && n == 1 {
		y = 0
	}
	if y < 50 {
		y += 2000
	} else if y < 100 {
		y += 1900
	}
	if m < 1 || m > 12 || !isDay(d) {
		return 0, false
	}
	for len(clock) < 4 {
		clock = append(clock, 0)
	}
	h := clock[0]
	if ampm >= 0 {
		if h > 12 {
			return 0, false
		}
		h = h%12 + ampm
	}
	if h > 23 || clock[1] > 59 || clock[2] > 59 || clock[3] > 999 {
		if h != 24 || clock[1]+clock[2]+clock[3] != 0 {
			return 0, false
		}
	}
	t := dateFields{y: y, mon: m - 1, d: d, h: h, min: clock[1], s: clock[2], ms: clock[3]}.join()
	if zone == 0 {
		return toUTC(loc, t), true
	}
	return t - float64(zone)*float64(max(zh, 0)*60+max(zm, 0))*60000, true
}

func parseDate(loc *time.Location, s string) float64 {
	if t, ok := parseISODate(loc, s); ok {
		return timeClip(t)
	}
	if t, ok := parseLegacyDate(loc, s); ok {
		return timeClip(t)
	}
	return math.NaN()
}

func (iso *Isolate) thisDate(this V, name string) (*value.JSDate, error) {
	if this.Kind() == value.KindObject && this.Obj().DateData() != nil {
		return this.Obj().DateData(), nil
	}
	return nil, iso.incompatible("Date.prototype."+name, this)
}

func (iso *Isolate) installDate() {
	p := iso.dateProto
	loc := time.Local
	now := func() float64 { return float64(time.Now().UnixMilli()) }
	show := func(t float64) string {
		if math.IsNaN(t) {
			return "Invalid Date"
		}
		f := splitDate(t + zoneAt(loc, t))
		return dateString(f) + " " + timeString(loc, f, t)
	}
	// fields converts year, month and so on, as the constructor and UTC do.
	fields := func(ctx Ctx, a []V) (float64, error) {
		v := [7]float64{math.NaN(), 0, 1}
		for i := 0; i < len(a) && i < 7; i++ {
			f, err := ignition.ToNumber(ctx, iso, a[i])
			if err != nil {
				return 0, err
			}
			v[i] = f
		}
		if y := math.Trunc(v[0]); y >= 0 && y <= 99 {
			v[0] = 1900 + y
		}
		return makeDay(v[0], v[1], v[2])*msDay + makeTime(v[3], v[4], v[5], v[6]), nil
	}
	c := iso.ctor("Date", 7, p, func(Ctx, V, []V) (V, error) { return str(show(now())), nil }, func(ctx Ctx, nt V, a []V) (V, error) {
		var t float64
		switch len(a) {
		case 0:
			t = now()
		case 1:
			v := a[0]
			if v.Kind() == value.KindObject && v.Obj().DateData() != nil {
				t = v.Obj().DateData().Ms
				break
			}
			v, err := ignition.ToPrimitive(ctx, iso, v, "default")
			if err != nil {
				return V{}, err
			}
			if v.Kind() == value.KindString {
				t = parseDate(loc, v.Str())
			} else if t, err = ignition.ToNumber(ctx, iso, v); err != nil {
				return V{}, err
			}
			t = timeClip(t)
		default:
			f, err := fields(ctx, a)
			if err != nil {
				return V{}, err
			}
			t = timeClip(toUTC(loc, f))
		}
		o, err := iso.newFrom(ctx, nt, p)
		if err != nil {
			return V{}, err
		}
		o.Data = &value.JSDate{Ms: t}
		return value.FromObject(o), nil
	}).Own(iso.shapes)
	iso.method(c, "now", 0, func(Ctx, V, []V) (V, error) { return num(now()), nil })
	iso.method(c, "parse", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		return num(parseDate(loc, s)), err
	})
	iso.method(c, "UTC", 7, func(ctx Ctx, _ V, a []V) (V, error) {
		f, err := fields(ctx, a)
		return num(timeClip(f)), err
	})

	text := func(name string, f func(t float64) string) V {
		return iso.method(p, name, 0, func(_ Ctx, this V, _ []V) (V, error) {
			d, err := iso.thisDate(this, name)
			if err != nil {
				return V{}, err
			}
			if math.IsNaN(d.Ms) {
				return str("Invalid Date"), nil
			}
			return str(f(d.Ms)), nil
		})
	}
	local := func(t float64) dateFields { return splitDate(t + zoneAt(loc, t)) }
	text("toString", show)
	text("toDateString", func(t float64) string { return dateString(local(t)) })
	text("toTimeString", func(t float64) string { return timeString(loc, local(t), t) })
	iso.method(p, "toISOString", 0, func(_ Ctx, this V, _ []V) (V, error) {
		d, err := iso.thisDate(this, "toISOString")
		if err != nil {
			return V{}, err
		}
		if math.IsNaN(d.Ms) {
			return V{}, iso.throw("RangeError", "Invalid time value")
		}
		return str(isoString(d.Ms)), nil
	})
	utc := text("toUTCString", func(t float64) string {
		f := splitDate(t)
		return fmt.Sprintf("%s, %02d %s %s %02d:%02d:%02d GMT", dayNames[f.wd][:3], f.d, monthNames[f.mon][:3], yearString(f.y), f.h, f.min, f.s)
	})
	get := func(name string, f func(t float64) float64) {
		iso.method(p, name, 0, func(_ Ctx, this V, _ []V) (V, error) {
			d, err := iso.thisDate(this, name)
			if err != nil {
				return V{}, err
			}
			if math.IsNaN(d.Ms) {
				return num(d.Ms), nil
			}
			return num(f(d.Ms)), nil
		})
	}
	parts := []struct {
		name string
		get  func(f dateFields) int
	}{
		{"Date", func(f dateFields) int { return f.d }}, {"Day", func(f dateFields) int { return f.wd }},
		{"FullYear", func(f dateFields) int { return f.y }}, {"Hours", func(f dateFields) int { return f.h }},
		{"Milliseconds", func(f dateFields) int { return f.ms }}, {"Minutes", func(f dateFields) int { return f.min }},
		{"Month", func(f dateFields) int { return f.mon }}, {"Seconds", func(f dateFields) int { return f.s }},
	}
	for _, x := range parts {
		get("get"+x.name, func(t float64) float64 { return float64(x.get(local(t))) })
		get("getUTC"+x.name, func(t float64) float64 { return float64(x.get(splitDate(t))) })
	}
	get("getTime", func(t float64) float64 { return t })
	get("valueOf", func(t float64) float64 { return t })
	get("getTimezoneOffset", func(t float64) float64 { return -zoneAt(loc, t)/60000 + 0 })
	get("getYear", func(t float64) float64 { return float64(local(t).y - 1900) })
	iso.method(p, "setTime", 1, func(ctx Ctx, this V, a []V) (V, error) {
		d, err := iso.thisDate(this, "setTime")
		if err != nil {
			return V{}, err
		}
		f, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		d.Ms = timeClip(f)
		return num(d.Ms), nil
	})
	// A setter replaces fields [first, first+len(args)) of
	// year, month, day, hours, minutes, seconds, ms.
	set := func(name string, first, n int) {
		for _, isUTC := range []bool{false, true} {
			full := "set" + name
			if isUTC {
				full = "setUTC" + name
			}
			iso.method(p, full, n, func(ctx Ctx, this V, a []V) (V, error) {
				d, err := iso.thisDate(this, full)
				if err != nil {
					return V{}, err
				}
				t := d.Ms
				var in [4]float64
				in[0] = math.NaN()
				k := min(len(a), n)
				for i := 0; i < k; i++ {
					if in[i], err = ignition.ToNumber(ctx, iso, a[i]); err != nil {
						return V{}, err
					}
				}
				if math.IsNaN(t) {
					if name != "FullYear" {
						return num(t), nil
					}
					t = 0
				} else if !isUTC {
					t += zoneAt(loc, t)
				}
				f := splitDate(t)
				v := [7]float64{float64(f.y), float64(f.mon), float64(f.d), float64(f.h), float64(f.min), float64(f.s), float64(f.ms)}
				for i := 0; i < max(k, 1); i++ {
					v[first+i] = in[i]
				}
				r := makeDay(v[0], v[1], v[2])*msDay + makeTime(v[3], v[4], v[5], v[6])
				if !isUTC {
					r = toUTC(loc, r)
				}
				d.Ms = timeClip(r)
				return num(d.Ms), nil
			})
		}
	}
	set("Date", 2, 1)
	set("FullYear", 0, 3)
	set("Hours", 3, 4)
	set("Milliseconds", 6, 1)
	set("Minutes", 4, 3)
	set("Month", 1, 2)
	set("Seconds", 5, 2)
	iso.method(p, "setYear", 1, func(ctx Ctx, this V, a []V) (V, error) {
		d, err := iso.thisDate(this, "setYear")
		if err != nil {
			return V{}, err
		}
		y, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if math.IsNaN(y) {
			d.Ms = y
			return num(y), nil
		}
		if y = math.Trunc(y); y >= 0 && y <= 99 {
			y += 1900
		}
		t := 0.0
		if !math.IsNaN(d.Ms) {
			t = d.Ms + zoneAt(loc, d.Ms)
		}
		f := splitDate(t)
		d.Ms = timeClip(toUTC(loc, makeDay(y, float64(f.mon), float64(f.d))*msDay+t-math.Floor(t/msDay)*msDay))
		return num(d.Ms), nil
	})
	p.Define("toGMTString", utc, value.HiddenFlags)
	iso.method(p, "toJSON", 1, func(ctx Ctx, this V, _ []V) (V, error) {
		o, err := ignition.ToObj(iso, this)
		if err != nil {
			return V{}, err
		}
		v, err := ignition.ToPrimitive(ctx, iso, o, "number")
		if err != nil {
			return V{}, err
		}
		if v.IsNumeric() && !finiteAll(v.ToNumber()) {
			return value.Null(), nil
		}
		f, err := ignition.GetV(ctx, iso, o, "toISOString")
		if err != nil {
			return V{}, err
		}
		if !f.IsCallable() {
			return V{}, iso.typeError("toISOString is not a function")
		}
		return iso.Call(ctx, f, o, nil)
	})
	for _, x := range []struct{ name, need string }{{"toLocaleString", "any"}, {"toLocaleDateString", "date"}, {"toLocaleTimeString", "time"}} {
		iso.method(p, x.name, 0, func(ctx Ctx, this V, a []V) (V, error) {
			d, err := iso.thisDate(this, x.name)
			if err != nil {
				return V{}, err
			}
			iso.intlWho = "Date.prototype." + x.name
			return iso.formatDate(ctx, d.Ms, arg(a, 0), arg(a, 1), x.need)
		})
	}
	p.Define(value.SymToPrimitive.Key, iso.fn("[Symbol.toPrimitive]", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.incompatible("Date.prototype [ @@toPrimitive ]", this)
		}
		h := arg(a, 0)
		order := []string{"toString", "valueOf"}
		switch {
		case h.Kind() == value.KindString && h.Str() == "number":
			order = []string{"valueOf", "toString"}
		case h.Kind() == value.KindString && (h.Str() == "string" || h.Str() == "default"):
		default:
			return V{}, iso.typeError("Invalid hint: %s", ignition.Describe2(h))
		}
		for _, k := range order {
			f, err := ignition.GetV(ctx, iso, this, k)
			if err != nil {
				return V{}, err
			}
			if f.IsCallable() {
				if v, err := iso.Call(ctx, f, this, nil); err != nil || !v.IsObject() {
					return v, err
				}
			}
		}
		return V{}, iso.typeError("Cannot convert object to primitive value")
	}), value.Configurable)
}
