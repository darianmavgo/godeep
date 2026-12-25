package forms

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

// DateKinds is what the parts of a date or time field are, in their order:
// Year, Month, Day, hour, minute, p for AM or PM, N for a month by its name,
// Week.
func DateKinds(typ string) string {
	switch typ {
	case "date":
		return "YMD"
	case "time":
		return "hmp"
	case "datetime-local":
		return "YMDhmp"
	case "month":
		return "NY"
	case "week":
		return "WY"
	}
	return ""
}

// Dates are from the year 1 to the last day that scripts can name.
const (
	dayLong   = int64(864e5)
	lastYear  = 275760
	firstDate = -62135596800000
	lastDate  = 8640000000000000
)

// digits is the number that s begins with, of n digits or for 0 of all there
// are, and what follows.
func digits(s string, n int) (v int, rest string, ok bool) {
	i := 0
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9' && (n == 0 || i < n); i++ {
		if v = v*10 + int(s[i]-'0'); v > 1e9 {
			return 0, "", false
		}
	}
	return v, s[i:], i > 0 && (n == 0 || i == n)
}

// parseDate is the time that the value v of a field of type typ stands for: the
// first day of a week or month, and a time on the first day of 1970.
func parseDate(typ, v string) (t time.Time, ok bool) {
	y, m, d, ms := 1970, 1, 1, 0
	if typ != "time" {
		var rest string
		y, rest, ok = digits(v, 0)
		if !ok || len(v)-len(rest) < 4 || y < 1 || y > lastYear || rest == "" || rest[0] != '-' {
			return t, false
		}
		v = rest[1:]
		if typ == "week" {
			if v == "" || v[0] != 'W' {
				return t, false
			}
			w, rest, ok := digits(v[1:], 2)
			if !ok || rest != "" || w < 1 || w > weeksOf(y) {
				return t, false
			}
			t = weekStart(y).AddDate(0, 0, 7*(w-1))
			return t, t.UnixMilli() <= lastDate
		}
		if m, v, ok = digits(v, 2); !ok || m < 1 || m > 12 {
			return t, false
		}
		if typ == "month" {
			t = time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
			return t, v == "" && t.UnixMilli() <= lastDate
		}
		if v == "" || v[0] != '-' {
			return t, false
		}
		if d, v, ok = digits(v[1:], 2); !ok || d < 1 || d > time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
			return t, false
		}
		if typ == "datetime-local" {
			if v == "" || v[0] != 'T' && v[0] != ' ' {
				return t, false
			}
			v = v[1:]
		}
	}
	if typ != "date" {
		if ms, v, ok = clock(v); !ok {
			return t, false
		}
	}
	t = time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).Add(time.Duration(ms) * time.Millisecond)
	return t, v == "" && t.UnixMilli() <= lastDate
}

// clock is the time of day that s begins with, in milliseconds.
func clock(s string) (ms int, rest string, ok bool) {
	h, s, ok := digits(s, 2)
	if !ok || h > 23 || s == "" || s[0] != ':' {
		return 0, "", false
	}
	m, s, ok := digits(s[1:], 2)
	if !ok || m > 59 {
		return 0, "", false
	}
	ms = (h*60 + m) * 60000
	if s == "" || s[0] != ':' {
		return ms, s, true
	}
	sec, s, ok := digits(s[1:], 2)
	if !ok || sec > 59 {
		return 0, "", false
	}
	ms += sec * 1000
	if s == "" || s[0] != '.' {
		return ms, s, true
	}
	part, rest, ok := digits(s[1:], 0)
	n := len(s) - 1 - len(rest)
	if !ok || n > 3 {
		return 0, "", false
	}
	for ; n < 3; n++ {
		part *= 10
	}
	return ms + part, rest, true
}

// dateText is the value of a field of type typ for a time in milliseconds
// since 1970, or for a month in months: "" if it is out of what there is. Of
// the clock at least the parts in the layout short are told.
func dateText(typ string, x *big.Int, short string) string {
	if !x.IsInt64() {
		return ""
	}
	v := x.Int64()
	t := time.UnixMilli(v).UTC()
	switch typ {
	case "time":
		v = ((v % dayLong) + dayLong) % dayLong
		t = time.UnixMilli(v).UTC()
	case "month":
		if v < (1-1970)*12 || v > (lastYear-1970)*12+8 {
			return ""
		}
		t = time.Date(1970, time.Month(1+v), 1, 0, 0, 0, 0, time.UTC)
	default:
		if v < firstDate || v > lastDate {
			return ""
		}
	}
	if long := t.Nanosecond() != 0; long {
		short = "15:04:05.000"
	} else if t.Second() != 0 && len(short) < 8 {
		short = "15:04:05"
	}
	day := fmt.Sprintf("%04d-%02d-%02d", t.Year(), t.Month(), t.Day())
	switch typ {
	case "time":
		return t.Format(short)
	case "date":
		return day
	case "month":
		return day[:len(day)-3]
	case "week":
		y, w := t.ISOWeek()
		if y < 1 {
			return ""
		}
		return fmt.Sprintf("%04d-W%02d", y, w)
	}
	return day + "T" + t.Format(short)
}

// DateValues is the parts of a value, -1 for each if it is none.
func DateValues(typ, val string) []int {
	kinds := DateKinds(typ)
	out := make([]int, len(kinds))
	t, ok := parseDate(typ, val)
	year, week := t.ISOWeek()
	if typ != "week" {
		year = t.Year()
	}
	for i, k := range kinds {
		out[i] = -1
		if !ok {
			continue
		}
		switch k {
		case 'Y':
			out[i] = year
		case 'M', 'N':
			out[i] = int(t.Month())
		case 'D':
			out[i] = t.Day()
		case 'W':
			out[i] = week
		case 'h':
			out[i] = (t.Hour()+11)%12 + 1
		case 'm':
			out[i] = t.Minute()
		case 'p':
			out[i] = t.Hour() / 12
		}
	}
	return out
}

func weekStart(year int) time.Time {
	t := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
	return t.AddDate(0, 0, -(int(t.Weekday())+6)%7)
}

func weeksOf(year int) int {
	_, w := time.Date(year, 12, 28, 0, 0, 0, 0, time.UTC).ISOWeek()
	return w
}

// DateValue is the value that parts make, "" if one is missing or there is no
// such day.
func DateValue(typ string, parts []int) string {
	v := map[rune]int{}
	for i, k := range DateKinds(typ) {
		if i >= len(parts) || parts[i] < 0 {
			return ""
		}
		v[k] = parts[i]
	}
	day := fmt.Sprintf("%04d-%02d-%02d", v['Y'], v['M'], v['D'])
	clock := fmt.Sprintf("%02d:%02d", v['h']%12+12*v['p'], v['m'])
	s := ""
	switch typ {
	case "date":
		s = day
	case "time":
		s = clock
	case "datetime-local":
		s = day + "T" + clock
	case "month":
		s = fmt.Sprintf("%04d-%02d", v['Y'], v['N'])
	case "week":
		s = fmt.Sprintf("%04d-W%02d", v['Y'], v['W'])
	}
	if _, ok := parseDate(typ, s); !ok {
		return ""
	}
	return s
}

// cleanDate is the value v if it is one for a field of type typ, else "".
func cleanDate(typ, v string) string {
	t, ok := parseDate(typ, v)
	if !ok {
		return ""
	}
	if typ != "datetime-local" {
		return v
	}
	s := dateText(typ, big.NewInt(t.UnixMilli()), "15:04")
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
	}
	return s
}
