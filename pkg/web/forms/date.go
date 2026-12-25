package forms

import (
	"fmt"
	"strconv"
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

// DateValues is the parts of a value, -1 for each if it is none.
func DateValues(typ, val string) []int {
	kinds := DateKinds(typ)
	out := make([]int, len(kinds))
	for i := range out {
		out[i] = -1
	}
	val = strings.TrimSpace(val)
	if typ == "week" {
		year, week, ok := strings.Cut(strings.ToUpper(val), "-W")
		w, err := strconv.Atoi(week)
		y, yerr := strconv.Atoi(year)
		if ok && err == nil && yerr == nil && len(year) >= 4 && len(week) == 2 && w >= 1 && w <= weeksOf(y) {
			out[0], out[1] = w, y
		}
		return out
	}
	layouts := map[string][]string{
		"date": {"2006-01-02"}, "month": {"2006-01"}, "time": {"15:04", "15:04:05", "15:04:05.999"},
		"datetime-local": {"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04:05.999"},
	}
	for _, l := range layouts[typ] {
		t, err := time.Parse(l, val)
		if err != nil {
			continue
		}
		for i, k := range kinds {
			switch k {
			case 'Y':
				out[i] = t.Year()
			case 'M', 'N':
				out[i] = int(t.Month())
			case 'D':
				out[i] = t.Day()
			case 'h':
				out[i] = (t.Hour()+11)%12 + 1
			case 'm':
				out[i] = t.Minute()
			case 'p':
				out[i] = t.Hour() / 12
			}
		}
		break
	}
	return out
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
	day := func() string {
		if v['Y'] < 1 || time.Date(v['Y'], time.Month(v['M']), v['D'], 0, 0, 0, 0, time.UTC).Day() != v['D'] {
			return ""
		}
		return fmt.Sprintf("%04d-%02d-%02d", v['Y'], v['M'], v['D'])
	}
	clock := fmt.Sprintf("%02d:%02d", v['h']%12+12*v['p'], v['m'])
	switch typ {
	case "date":
		return day()
	case "time":
		return clock
	case "datetime-local":
		if d := day(); d != "" {
			return d + "T" + clock
		}
	case "month":
		if v['Y'] >= 1 {
			return fmt.Sprintf("%04d-%02d", v['Y'], v['N'])
		}
	case "week":
		if v['Y'] >= 1 && v['W'] <= weeksOf(v['Y']) {
			return fmt.Sprintf("%04d-W%02d", v['Y'], v['W'])
		}
	}
	return ""
}
