package v8

import (
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/cldr"
	"godeep/pkg/web/v8/temporal"
)

// This file has the calendars of Intl.DateTimeFormat.

var calendarIDs = []string{"buddhist", "chinese", "coptic", "dangi", "ethioaa", "ethiopic", "gregory", "hebrew", "indian", "islamic-civil",
	"islamic-tbla", "islamic-umalqura", "iso8601", "japanese", "persian", "roc"}

// calendarID returns the calendar that a name in a locale or an option stands
// for, or "" if there is none.
func calendarID(s string) string {
	switch s {
	case "islamic":
		return "islamic-tbla"
	case "islamicc":
		return "islamic-civil"
	case "ethiopic-amete-alem":
		return "ethioaa"
	}
	if slices.Contains(calendarIDs, s) {
		return s
	}
	return ""
}

func (t localeTag) home() string {
	if t.region != "" {
		return t.region
	}
	return cldr.Home(t.lang)
}

// usedIn returns the region whose customs a locale follows (UTS 35, region
// priority): that of the keyword rg, its own, that of sd or the likely one.
func (t localeTag) usedIn() string {
	part := func(key string) string {
		v, _ := t.get(key)
		switch {
		case len(v) > 2 && isAlpha(v[:2]):
			return strings.ToUpper(v[:2])
		case len(v) > 3 && isDigits(v[:3]):
			return v[:3]
		}
		return ""
	}
	if r := part("rg"); r != "" {
		return r
	}
	if t.region != "" {
		return t.region
	}
	if r := part("sd"); r != "" {
		return r
	}
	return t.home()
}

// calendar picks the calendar from the option and the locale.
func (t localeTag) calendar(opt string) string {
	if c := calendarID(opt); c != "" {
		return c
	}
	if v, ok := t.get("ca"); ok {
		if c := calendarID(v); c != "" {
			return c
		}
	}
	return cldr.Calendars(t.home())[0]
}

// data returns the data of the locale for the calendar of the format.
func (f *dateFormat) data() *cldr.Locale { return f.loc.data().Calendar(f.ca) }

// calDate is a date in the calendar of a format, with ICU's numbers.
type calDate struct {
	era, year, month, day int
	name                  int // the place of the month in the list of names
	related               int // the Gregorian year in which the year starts
	leap                  bool
}

// cyclic reports whether years have the names of the cycle of 60.
func (f *dateFormat) cyclic() bool { return f.ca == "chinese" || f.ca == "dangi" }

func (f *dateFormat) calDate(d dateFields) calDate {
	r := calDate{era: b2i(d.y > 0), year: d.y, related: d.y, month: d.mon + 1, name: d.mon, day: d.d}
	switch f.ca {
	case "gregory", "iso8601":
		if d.y <= 0 {
			r.year = 1 - d.y
		}
		return r
	case "japanese":
		r.era, r.year = cldr.JapaneseEra(d.y, d.mon+1, d.d)
		return r
	case "buddhist":
		r.era, r.year = 0, d.y+543
		return r
	case "roc":
		if r.era, r.year = 1, d.y-1911; r.year <= 0 {
			r.era, r.year = 0, 1-r.year
		}
		return r
	}
	c, err := temporal.CalendarByID(f.ca)
	if err != nil {
		return r
	}
	x := c.Of(temporal.Date{Year: d.y, Month: d.mon + 1, Day: d.d})
	r.era, r.year, r.month, r.name, r.day = 0, x.Year, x.Month, x.Month-1, x.Day
	switch f.ca {
	case "coptic":
		if r.era = 1; x.Year <= 0 {
			r.era, r.year = 0, 1-x.Year
		}
	case "ethiopic":
		if r.era = 1; x.Year <= 0 {
			r.era, r.year = 0, x.Year+5500
		}
	case "hebrew":
		// The names are of the months of a leap year, and then the last
		// month again as the second of its name.
		if x.Leap {
			if x.Month == 7 {
				r.name = 13
			}
		} else if x.Month > 5 {
			r.name++
		}
	case "chinese", "dangi":
		n, leap, _ := temporal.ParseCode(x.Code)
		r.month, r.name, r.leap, r.related = n, n-1, leap, x.Year
		cycle := x.Year + 2636
		r.year = (cycle%60+60)%60 + 1
		r.era = (cycle-r.year+1)/60 + 1
	}
	return r
}

// overrides reads which fields have numbers of their own: d=hanidays.
func overrides(s string) map[byte]string {
	m := map[byte]string{}
	for _, x := range strings.Split(s, ";") {
		if k, v, ok := strings.Cut(x, "="); ok {
			m[k[0]] = v
		}
	}
	return m
}

// spellNumber writes a number in one of the systems that some calendars use
// for a field, or returns "".
func spellNumber(system string, n int) string {
	han := []rune("〇一二三四五六七八九十")
	switch system {
	case "jpanyear":
		if n == 1 {
			return "元"
		}
		return strconv.Itoa(n)
	case "hanidays":
		switch {
		case n < 1 || n > 31:
		case n <= 10:
			return "初" + string(han[n])
		case n < 20:
			return "十" + string(han[n-10])
		case n%10 == 0:
			return string(han[n/10]) + "十"
		case n < 30:
			return "廿" + string(han[n-20])
		default:
			return "丗" + string(han[n-30])
		}
	case "romanlow":
		s := ""
		for _, x := range []struct {
			n int
			s string
		}{{10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for ; n >= x.n; n -= x.n {
				s += x.s
			}
		}
		return s
	}
	return ""
}
