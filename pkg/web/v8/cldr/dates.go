package cldr

import (
	"math/bits"
	"slices"
	"strings"
)

// This file finds the date pattern of a locale for a set of fields, as ICU's
// DateTimePatternGenerator (dtptngen.cpp) does, because which pattern is
// closest is decided by its distances.

const (
	fEra = iota
	fYear
	fQuarter
	fMonth
	fWeek
	fWeekOfMonth
	fWeekday
	fDayOfYear
	fWeekdayInMonth
	fDay
	fDayPeriod
	fHour
	fMinute
	fSecond
	fFrac
	fZone
	nFields
)

const (
	narrow  = -0x101
	shorter = -0x102
	short   = -0x103
	long    = -0x104
	numeric = 0x100
	delta   = 0x10

	extraField   = 0x10000
	missingField = 0x1000
	dateMask     = 1<<fDayPeriod - 1
	timeMask     = 1<<nFields - 1 - dateMask
)

type fieldType struct {
	ch         byte
	field, typ int
	min        int
}

var fieldTypes = []fieldType{
	{'G', fEra, short, 1}, {'G', fEra, long, 4}, {'G', fEra, narrow, 5},
	{'y', fYear, numeric, 1}, {'Y', fYear, numeric + delta, 1}, {'u', fYear, numeric + 2*delta, 1}, {'r', fYear, numeric + 3*delta, 1},
	{'U', fYear, short, 1}, {'U', fYear, long, 4}, {'U', fYear, narrow, 5},
	{'Q', fQuarter, numeric, 1}, {'Q', fQuarter, short, 3}, {'Q', fQuarter, long, 4}, {'Q', fQuarter, narrow, 5},
	{'q', fQuarter, numeric + delta, 1}, {'q', fQuarter, short - delta, 3}, {'q', fQuarter, long - delta, 4}, {'q', fQuarter, narrow - delta, 5},
	{'M', fMonth, numeric, 1}, {'M', fMonth, short, 3}, {'M', fMonth, long, 4}, {'M', fMonth, narrow, 5},
	{'L', fMonth, numeric + delta, 1}, {'L', fMonth, short - delta, 3}, {'L', fMonth, long - delta, 4}, {'L', fMonth, narrow - delta, 5},
	{'w', fWeek, numeric, 1}, {'W', fWeekOfMonth, numeric, 1},
	{'E', fWeekday, short, 1}, {'E', fWeekday, long, 4}, {'E', fWeekday, narrow, 5}, {'E', fWeekday, shorter, 6},
	{'c', fWeekday, numeric + 2*delta, 1}, {'c', fWeekday, short - 2*delta, 3}, {'c', fWeekday, long - 2*delta, 4}, {'c', fWeekday, narrow - 2*delta, 5}, {'c', fWeekday, shorter - 2*delta, 6},
	{'e', fWeekday, numeric + delta, 1}, {'e', fWeekday, short - delta, 3}, {'e', fWeekday, long - delta, 4}, {'e', fWeekday, narrow - delta, 5}, {'e', fWeekday, shorter - delta, 6},
	{'d', fDay, numeric, 1}, {'D', fDayOfYear, numeric, 1}, {'F', fWeekdayInMonth, numeric, 1},
	{'a', fDayPeriod, short, 1}, {'a', fDayPeriod, long, 4}, {'a', fDayPeriod, narrow, 5},
	{'b', fDayPeriod, short - delta, 1}, {'b', fDayPeriod, long - delta, 4}, {'b', fDayPeriod, narrow - delta, 5},
	{'B', fDayPeriod, short - 3*delta, 1}, {'B', fDayPeriod, long - 3*delta, 4}, {'B', fDayPeriod, narrow - 3*delta, 5},
	{'H', fHour, numeric + 10*delta, 1}, {'k', fHour, numeric + 11*delta, 1}, {'h', fHour, numeric, 1}, {'K', fHour, numeric + delta, 1},
	{'m', fMinute, numeric, 1}, {'s', fSecond, numeric, 1}, {'A', fSecond, numeric + delta, 1}, {'S', fFrac, numeric, 1},
	{'v', fZone, short - 2*delta, 1}, {'v', fZone, long - 2*delta, 4}, {'z', fZone, short, 1}, {'z', fZone, long, 4},
	{'O', fZone, short - delta, 1}, {'O', fZone, long - delta, 4},
}

// row returns the type of a field, such as MMM.
func row(s string) *fieldType {
	var r *fieldType
	for i := range fieldTypes {
		if t := &fieldTypes[i]; t.ch == s[0] && (r == nil || t.min <= len(s)) {
			r = t
		}
	}
	return r
}

// Item is a piece of a date pattern: a field such as MMM or, with Text set,
// text without its quotes.
type Item struct {
	S    string
	Text bool
}

// Split takes a date pattern apart.
func Split(p string) []Item {
	var l []Item
	text := func(s string) {
		if n := len(l); n > 0 && l[n-1].Text {
			l[n-1].S += s
		} else {
			l = append(l, Item{s, true})
		}
	}
	quoted := false
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == '\'':
			if i+1 < len(p) && p[i+1] == '\'' {
				text("'")
				i += 2
				continue
			}
			quoted = !quoted
			i++
		case !quoted && (c|0x20 >= 'a' && c|0x20 <= 'z'):
			j := i
			for j < len(p) && p[j] == c {
				j++
			}
			l = append(l, Item{p[i:j], false})
			i = j
		default:
			text(p[i : i+1])
			i++
		}
	}
	return l
}

// Join makes a pattern of its items.
func Join(l []Item) string {
	var b strings.Builder
	for _, it := range l {
		if !it.Text {
			b.WriteString(it.S)
			continue
		}
		quote := strings.ContainsFunc(it.S, func(r rune) bool { return r|0x20 >= 'a' && r|0x20 <= 'z' })
		s := strings.ReplaceAll(it.S, "'", "''")
		if quote {
			s = "'" + s + "'"
		}
		b.WriteString(s)
	}
	return b.String()
}

type width struct {
	ch byte
	n  int
}

type skeleton struct {
	typ        [nFields]int
	orig, base [nFields]width
}

func parseSkeleton(p string) *skeleton {
	s := &skeleton{}
	for _, it := range Split(p) {
		if it.Text {
			continue
		}
		r := row(it.S)
		if r == nil {
			continue
		}
		s.orig[r.field] = width{it.S[0], len(it.S)}
		s.base[r.field] = width{r.ch, r.min}
		s.typ[r.field] = r.typ
		if r.typ > 0 {
			s.typ[r.field] += len(it.S)
		}
	}
	add := func(f int, ch byte, typ int) {
		s.orig[f], s.base[f], s.typ[f] = width{ch, 1}, width{ch, 1}, typ
	}
	if s.typ[fMinute] != 0 && s.typ[fFrac] != 0 && s.typ[fSecond] == 0 {
		add(fSecond, 's', numeric+1)
	}
	if h := s.orig[fHour].ch; h == 'h' || h == 'K' {
		if s.typ[fDayPeriod] == 0 {
			add(fDayPeriod, 'a', short)
		}
	} else if h != 0 {
		s.orig[fDayPeriod], s.base[fDayPeriod], s.typ[fDayPeriod] = width{}, width{}, 0
	}
	return s
}

func (s *skeleton) mask() (m int) {
	for i, t := range s.typ {
		if t != 0 {
			m |= 1 << i
		}
	}
	return m
}

func (s *skeleton) first() byte {
	for _, w := range s.base {
		if w.n > 0 {
			return w.ch
		}
	}
	return 0
}

type entry struct {
	skel      *skeleton
	pattern   string
	specified bool // its skeleton was given
}

type generator struct {
	list []*entry // in the order of ICU's map
	glue []string // full, long, medium, short
	app  [nFields]string
	name [nFields]string
}

func (g *generator) add(pattern, skel string, override bool) {
	given := skel != ""
	if !given {
		skel = pattern
	}
	s := parseSkeleton(skel)
	first := s.first()
	if first == 0 {
		return
	}
	for _, e := range g.list {
		if e.skel.base == s.base {
			if (!e.specified || given && !override) && !override {
				return
			}
			break
		}
	}
	for _, e := range g.list {
		if e.skel.orig == s.orig {
			if !override || given && e.specified {
				return
			}
			break
		}
	}
	for _, e := range g.list {
		if e.skel.base == s.base && e.skel.typ == s.typ {
			e.pattern, e.specified = pattern, given
			return
		}
	}
	// Patterns are kept by first letter, capitals first.
	i := 0
	for i < len(g.list) && g.list[i].skel.first() <= first {
		i++
	}
	g.list = slices.Insert(g.list, i, &entry{s, pattern, given})
}

func (l *Locale) generator() *generator {
	l.dates.Do(func() {
		g := &generator{}
		for _, c := range "GyQMwWEDFdaHmsSv" {
			g.add(string(c), "", false)
		}
		for _, p := range l.List(Core, "c/DateTimePatterns")[:8] {
			g.add(p, "", false)
		}
		seen := map[string]bool{}
		for x := l; x != nil; x = x.up {
			var keys []string
			for k, v := range x.chunk(Core) {
				if k, ok := strings.CutPrefix(k, "c/availableFormats/"); ok && v != "" && !seen[k] {
					keys = append(keys, k)
					seen[k] = true
				}
			}
			slices.Sort(keys)
			for _, k := range keys {
				g.add(l.Get(Core, "c/availableFormats/"+k), k, true)
			}
		}
		if g.glue = l.List(Core, "c/DateTimePatterns%atTime"); len(g.glue) < 4 {
			g.glue = l.List(Core, "c/DateTimePatterns")[9:]
		}
		for i, k := range []string{"Era", "Year", "Quarter", "Month", "Week", "", "Day-Of-Week", "", "", "Day", "", "Hour", "Minute", "Second", "", "Timezone"} {
			if k != "" {
				g.app[i] = l.Get(Core, "c/appendItems/"+k)
			}
		}
		for i, k := range []string{"era", "year", "quarter", "month", "week", "", "weekday", "", "", "day", "dayperiod", "hour", "minute", "second", "", "zone"} {
			if k != "" {
				g.name[i] = l.Get(Core, "f/"+k+"/dn")
			}
		}
		l.gen = g
	})
	return l.gen
}

func (g *generator) raw(s *skeleton, include int) (best *entry, missing, extra int) {
	dist := 1<<31 - 1
	missing = -1
	for _, e := range g.list {
		d, miss, ex := 0, 0, 0
		for i, o := range e.skel.typ {
			my := s.typ[i]
			if include&(1<<i) == 0 {
				my = 0
			}
			switch {
			case my == o:
			case my == 0:
				d += extraField
				ex |= 1 << i
			case o == 0:
				d += missingField
				miss |= 1 << i
			default:
				d += max(my-o, o-my)
			}
		}
		if d < dist || d == dist && missing < miss {
			best, dist, missing, extra = e, d, miss, ex
			if d == 0 {
				break
			}
		}
	}
	return best, missing, extra
}

// adjust gives the fields of a pattern the widths that were asked for.
func adjust(pattern string, spec *skeleton, s *skeleton, frac string, hour byte) string {
	l := Split(pattern)
	for i, it := range l {
		if it.Text {
			continue
		}
		r := row(it.S)
		if r == nil {
			continue
		}
		f := r.field
		if frac != "" && f == fSecond {
			l[i].S += "\x00" + frac // the caller puts the decimal sign there
			continue
		}
		if s.typ[f] == 0 {
			continue
		}
		req, n := s.orig[f].ch, s.orig[f].n
		if req == 'E' && n < 3 {
			n = 3
		}
		size := n
		if f == fMinute || f == fSecond {
			size = len(it.S)
		} else if spec != nil && req != 'c' && req != 'e' {
			if num := r.typ > 0; spec.orig[f].n == n || num != (s.typ[f] > 0) {
				size = len(it.S)
			}
		}
		c := req
		if f == fHour || f == fMonth || f == fWeekday || f == fYear && req != 'Y' {
			c = it.S[0]
		}
		if c == 'E' && size < 3 {
			c = 'e'
		}
		if f == fHour {
			switch {
			case req == hour:
				c = hour
			case req == 'h' && hour == 'K', req == 'H' && hour == 'k', req == 'k' && hour == 'H', req == 'K' && hour == 'h':
				c = hour
			}
		}
		l[i].S = strings.Repeat(string(c), size)
	}
	return Join(l)
}

func fill(p string, args ...string) string {
	for i, a := range args {
		p = strings.ReplaceAll(p, "{"+string(rune('0'+i))+"}", "\x02"+string(rune('0'+i)))
		_ = a
	}
	for i, a := range args {
		p = strings.ReplaceAll(p, "\x02"+string(rune('0'+i)), a)
	}
	return p
}

// Pattern returns the pattern for a skeleton such as yMMMd. hour is the
// letter of the hours that the locale prefers, decimal its decimal sign.
func (l *Locale) Pattern(skel string, hour byte, decimal string) string {
	g := l.generator()
	s := parseSkeleton(skel)
	best, missing, extra := g.raw(s, -1)
	specOf := func(e *entry) *skeleton {
		if e.specified {
			return e.skel
		}
		return nil
	}
	if missing == 0 && extra == 0 {
		return adjust(best.pattern, specOf(best), s, "", hour)
	}
	some := func(fields int) string {
		if fields == 0 {
			return ""
		}
		const both = 1<<fSecond | 1<<fFrac
		e, missing, _ := g.raw(s, fields)
		r := adjust(e.pattern, specOf(e), s, "", hour)
		last := 0
		for missing != 0 && missing != last {
			if missing&both == 1<<fFrac && fields&both == both {
				w := s.orig[fFrac]
				r = strings.Replace(adjust(r, specOf(e), s, strings.Repeat("S", w.n), hour), "\x00", decimal, 1)
				missing &^= 1 << fFrac
				continue
			}
			start := missing
			var more string
			e, missing, _ = g.raw(s, start)
			more = adjust(e.pattern, specOf(e), s, "", hour)
			if top := bits.Len(uint(start&^missing)) - 1; top >= 0 && g.app[top] != "" {
				r = fill(g.app[top], r, more, "'"+g.name[top]+"'")
			}
			last = start
			if missing == start {
				break
			}
			last = 0
		}
		return r
	}
	need := s.mask()
	date, clock := some(need&dateMask), some(need&timeMask)
	if date == "" || clock == "" {
		return date + clock
	}
	style := 3
	switch s.base[fMonth].n {
	case 4:
		if style = 1; s.base[fWeekday].n > 0 {
			style = 0
		}
	case 3:
		style = 2
	}
	return fill(g.glue[style], clock, date)
}

// StylePattern returns the pattern of dateStyle and timeStyle, which are 0
// (full) to 3 (short), or -1.
func (l *Locale) StylePattern(date, clock int) string {
	p := l.List(Core, "c/DateTimePatterns")
	switch {
	case clock < 0:
		return p[4+date]
	case date < 0:
		return p[clock]
	}
	return fill(l.generator().glue[date], p[clock], p[4+date])
}

// Skeleton returns the fields of a pattern.
func Skeleton(p string) string {
	var b strings.Builder
	for _, w := range parseSkeleton(p).orig {
		b.WriteString(strings.Repeat(string(rune(w.ch)), w.n))
	}
	return b.String()
}
