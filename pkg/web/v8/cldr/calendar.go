package cldr

import (
	"slices"
	"strconv"
	"strings"
	"sync"
)

// ICU's names of calendars, where they are not those of Unicode's locales.
var oldCalendars = map[string]string{"gregory": "gregorian", "ethioaa": "ethiopic-amete-alem"}

// Calendars returns the calendars that a region uses, the usual one first.
// Those of Islam by sight are left out, as Chrome does.
func Calendars(region string) []string {
	s := load().prefer[region]
	if s == "" {
		s = load().prefer["001"]
	}
	l := slices.DeleteFunc(strings.Split(s, ","), func(c string) bool { return c == "islamic" || c == "islamic-rgsa" })
	for i, c := range l {
		for k, v := range oldCalendars {
			if c == v {
				l[i] = k
			}
		}
	}
	return l
}

// calendarLike says where the "~" of a calendar's data leads.
func calendarLike(c string) string {
	switch {
	case strings.HasPrefix(c, "islamic-"):
		return "islamic"
	case c == "dangi":
		return "chinese"
	case c == "ethiopic-amete-alem":
		return "ethiopic"
	}
	return "buddhist"
}

// Calendar returns the locale as it writes the dates of a calendar: what Core
// has in c/ is then about that calendar.
func (l *Locale) Calendar(id string) *Locale {
	if id == "gregory" {
		return l
	}
	if x, ok := l.cals.Load(id); ok {
		return x.(*Locale)
	}
	c := id
	if s := oldCalendars[id]; s != "" {
		c = s
	}
	core, dates := map[string]string{}, map[string]string{}
	l.Each(Core, "", func(k, v string) { core[k] = v })
	l.Each(Dates, "", func(k, v string) { dates[k] = v })
	m := map[string]string{}
	for k, v := range core {
		if k, ok := strings.CutPrefix(k, "c/"); ok {
			k, _, _ = strings.Cut(k, "/")
			if slices.Contains([]string{"availableFormats", "appendItems", "intervalFormats", "eras"}, k) {
				continue
			}
		}
		m[k] = v
	}
	for k, v := range dates {
		k, ok := strings.CutPrefix(k, c+"/")
		if !ok {
			continue
		}
		for from := c; v == "~"; {
			from = calendarLike(from)
			v = dates[from+"/"+k]
		}
		if v == "=" {
			v = core["c/"+k]
		}
		m["c/"+k] = v
	}
	x := &Locale{Name: l.Name}
	for i := range x.once {
		x.once[i].Do(func() {})
	}
	x.m[Core] = m
	y, _ := l.cals.LoadOrStore(id, x)
	return y.(*Locale)
}

type japaneseEra struct{ index, y, m, d int }

var japaneseEras = sync.OnceValue(func() []japaneseEra {
	var l []japaneseEra
	for k, v := range load().eras {
		var n [4]int
		for i, s := range append([]string{k}, strings.Split(v, ",")...) {
			n[i], _ = strconv.Atoi(s)
		}
		l = append(l, japaneseEra{n[0], n[1], n[2], n[3]})
	}
	slices.SortFunc(l, func(a, b japaneseEra) int { return b.index - a.index })
	return l
})

// JapaneseEra returns the number of the era of a day and the year in it. What
// is before the first era counts as part of it, as in ICU.
func JapaneseEra(y, m, d int) (era, year int) {
	for _, e := range japaneseEras() {
		if y > e.y || y == e.y && (m > e.m || m == e.m && d >= e.d) {
			return e.index, y - e.y + 1
		}
		era, year = e.index, y-e.y+1
	}
	return era, year
}
