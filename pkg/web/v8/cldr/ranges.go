package cldr

import (
	"slices"
	"strings"
)

// This file finds how a language writes two dates as one range, such as
// "Jan 3 – 5, 2019", as ICU's DateIntervalFormat does. The patterns differ by
// the largest field in which the two dates differ.

// The fields that dates of a range can differ in, largest first.
const (
	DiffEra = iota
	DiffYear
	DiffMonth
	DiffDay
	DiffAMPM
	DiffHour
	DiffMinute
	DiffSecond
	DiffMilli
	nDiffs
)

const diffLetters = "GyMdahmsS"

// RangePattern is the pattern for one of them. First is for the first date and
// Second for the other. If First is empty the whole of each date is written,
// with the pattern Second if there is one.
type RangePattern struct {
	First, Second string
	LaterFirst    bool
}

// Ranges are the patterns for ranges of one skeleton.
type Ranges struct {
	By [nDiffs]RangePattern
	// Date, Clock and Glue, if the skeleton has both parts, are for times on
	// the same day when By has nothing for them.
	Date, Clock, Glue string
	Fallback          string // joins two whole dates
}

// diffLevel returns how small the unit of a pattern letter is, in terms of the
// constants above.
func diffLevel(c byte) int {
	switch c {
	case 'y', 'u', 'Y':
		return DiffYear
	case 'M', 'L', 'Q', 'q', 'w':
		return DiffMonth
	case 'd', 'E', 'e', 'c', 'D', 'F', 'W':
		return DiffDay
	case 'a', 'b', 'B':
		return DiffAMPM
	case 'h', 'H', 'k', 'K':
		return DiffHour
	case 'm':
		return DiffMinute
	case 's':
		return DiffSecond
	case 'S':
		return DiffMilli
	}
	return DiffEra
}

// Ignores reports whether all the units of a pattern are larger than diff, so
// that dates that differ only there look the same.
func Ignores(pattern string, diff int) bool {
	for _, it := range Split(pattern) {
		if !it.Text && diff <= diffLevel(it.S[0]) {
			return false
		}
	}
	return true
}

func widths(skel string) (w [128]int) {
	for i := 0; i < len(skel); i++ {
		w[skel[i]&127]++
	}
	return w
}

// rangeSkeleton finds the skeleton nearest to skel that has patterns. how is 0
// if they are the same, 1 if widths differ, 2 if a letter stands for another
// and -1 if the fields differ.
func (l *Locale) rangeSkeleton(all []string, skel string) (best string, how int) {
	plain := strings.NewReplacer("z", "v", "k", "H", "K", "h", "a", "", "b", "").Replace(skel)
	in := widths(plain)
	least := 1 << 30
	for _, s := range all {
		w := widths(s)
		dist, diff := 0, 1
		for c, a := range in {
			b := w[c]
			switch {
			case a == b:
			case a == 0 || b == 0:
				diff = -1
				dist += 0x1000
			case c == 'M' && (a <= 2) != (b <= 2):
				dist += 0x100
			default:
				dist += max(a-b, b-a)
			}
		}
		if dist < least {
			best, least, how = s, dist, diff
		}
		if dist == 0 {
			how = 0
			break
		}
	}
	if plain != skel && how != -1 {
		how = 2
	}
	return best, how
}

// adjustRange gives the fields of a pattern for the skeleton best the letters
// and widths of skel.
func adjustRange(pattern, skel, best string, how int) string {
	items := Split(pattern)
	in, w := widths(skel), widths(best)
	for i, it := range items {
		if it.Text {
			continue
		}
		c := it.S[0]
		if how == 2 {
			for _, r := range []string{"vz", "hK", "Hk", "ab"} {
				if c == r[0] && strings.IndexByte(skel, r[1]) >= 0 {
					c = r[1]
				}
			}
		}
		k, n := c, len(it.S)
		if k == 'L' {
			k = 'M'
		}
		have := w[k]
		if (k == 'a' || k == 'b') && have == 0 {
			have = 1
		}
		if have == n && in[k] > n {
			n = in[k]
		}
		items[i].S = strings.Repeat(string(c), n)
	}
	return Join(items)
}

// splitRange cuts a pattern where a field comes for the second time.
func splitRange(pattern string, later bool) RangePattern {
	if p, ok := strings.CutPrefix(pattern, "latestFirst:"); ok {
		pattern, later = p, true
	} else if p, ok := strings.CutPrefix(pattern, "earliestFirst:"); ok {
		pattern, later = p, false
	}
	items := Split(pattern)
	seen := ""
	for i, it := range items {
		if it.Text {
			continue
		}
		if strings.Contains(seen, it.S[:1]) {
			return RangePattern{Join(items[:i]), Join(items[i:]), later}
		}
		seen += it.S[:1]
	}
	return RangePattern{pattern, "", later}
}

// Ranges returns the patterns for ranges of dates with the fields of skel. hour
// and decimal are as for Pattern.
func (l *Locale) Ranges(skel string, hour byte, decimal string) *Ranges {
	const pre = "c/intervalFormats/"
	r := &Ranges{Fallback: l.Get(Core, pre+"fallback")}
	if r.Fallback == "" {
		r.Fallback = "{0} – {1}"
	}
	var all []string
	l.Each(Core, pre, func(k, _ string) {
		if s, _, ok := strings.Cut(k, "/"); ok && !slices.Contains(all, s) {
			all = append(all, s)
		}
	})
	slices.Sort(all)
	pattern := func(s string, diff int) string {
		letters := diffLetters[diff : diff+1]
		switch diff {
		case DiffAMPM:
			letters = "aB"
		case DiffHour:
			letters = "hHkK"
		}
		for _, c := range letters {
			if p := l.Get(Core, pre+s+"/"+string(c)); p != "" {
				return p
			}
		}
		return ""
	}
	whole := func(s string) string { return l.Pattern(s, hour, decimal) }

	// Take the skeleton apart into date and clock, with one letter for a
	// field that has numbers.
	var date, clock, period strings.Builder
	w := widths(skel)
	var hourLetter byte
	for i := 0; i < len(skel); i++ {
		switch c := skel[i]; {
		case strings.IndexByte("hHkK", c) >= 0:
			if hourLetter == 0 {
				hourLetter = c
			}
			clock.WriteByte(c)
		case strings.IndexByte("abB", c) >= 0:
			period.WriteByte(c)
		case strings.IndexByte("mszvVZOSA", c) >= 0:
			clock.WriteByte(c)
		default:
			date.WriteByte(c)
		}
	}
	run := func(c byte, n int) string { return strings.Repeat(string(c), n) }
	nDate, nClock := "", ""
	for i := 0; i < date.Len(); i++ {
		if c := date.String()[i]; strings.IndexByte("yMEd", c) < 0 {
			nDate += string(c)
		}
	}
	nDate += run('y', w['y'])
	if n := w['M']; n >= 3 {
		nDate += run('M', min(n, 5))
	} else if n > 0 {
		nDate += "M"
	}
	if n := w['E']; n > 3 {
		nDate += run('E', min(n, 5))
	} else if n > 0 {
		nDate += "E"
	}
	if w['d'] > 0 {
		nDate += "d"
	}
	ap := period.String()
	if hourLetter == 'h' || hourLetter == 'K' {
		c := "a"
		if ap != "" {
			c = ap[:1]
		}
		for _, it := range Split(whole(string(hourLetter))) {
			if !it.Text && (it.S[0] == 'b' || it.S[0] == 'B') {
				c = it.S[:1]
			}
		}
		n := 1
		if most := max(len(ap), w[hourLetter]); most >= 5 {
			n = 5
		} else if most >= 3 {
			n = 3
		}
		ap = strings.Repeat(c, n)
	} else if hourLetter != 0 {
		ap = ""
	}
	clockSkel := clock.String() + ap
	for i := 0; i < clock.Len(); i++ {
		if c := clock.String()[i]; strings.IndexByte("hHkKmzv", c) < 0 {
			nClock += string(c)
		}
	}
	nClock += ap
	if hourLetter != 0 {
		nClock += string(hourLetter)
	}
	for _, c := range "mzv" {
		if w[c] > 0 {
			nClock += string(c)
		}
	}

	if date.Len() > 0 && clockSkel != "" {
		r.Glue = "{1} {0}"
		if g := l.List(Core, "c/DateTimePatterns"); len(g) > 8 {
			r.Glue = g[8]
		}
	}
	s := nDate
	if clockSkel != "" {
		s = nClock
	}
	best, how := l.rangeSkeleton(all, s)
	if best == "" {
		how = -1
	} else {
		if nDate != "" {
			r.Date = whole(nDate)
		}
		if nClock != "" {
			r.Clock = whole(nClock)
		}
	}
	if how >= 0 {
		if clockSkel == "" {
			extended := false
			for _, diff := range []int{DiffDay, DiffMonth, DiffYear, DiffEra} {
				p, from, to, longer := pattern(best, diff), s, best, false
				if p == "" {
					if Ignores(best, diff) {
						continue
					}
					c := diffLetters[diff : diff+1]
					from, to, longer = c+s, c+best, true
					if p = pattern(to, diff); p == "" && how == 0 {
						if b, h := l.rangeSkeleton(all, to); b != "" && h != -1 {
							p, to, how = pattern(b, diff), b, h
						}
					}
				}
				if p == "" {
					continue
				}
				if how != 0 {
					p = adjustRange(p, from, to, how)
				}
				r.By[diff] = splitRange(p, false)
				if diff == DiffMonth && longer && !extended {
					s, best, extended = from, to, true
				}
			}
		} else {
			for _, diff := range []int{DiffMinute, DiffHour, DiffAMPM} {
				p := pattern(best, diff)
				if p == "" {
					if Ignores(best, diff) || diff != DiffAMPM {
						continue
					}
					if p = pattern(best, DiffHour); p == "" {
						continue
					}
				}
				if how != 0 {
					p = adjustRange(p, s, best, how)
				}
				r.By[diff] = splitRange(p, false)
			}
		}
	}
	switch {
	case clockSkel == "":
	case date.Len() == 0:
		p := whole("yMd" + clockSkel)
		for _, diff := range []int{DiffDay, DiffMonth, DiffYear} {
			r.By[diff] = RangePattern{Second: p}
		}
		r.By[DiffEra] = RangePattern{Second: whole("GyMd" + clockSkel)}
	case how >= 0:
		full := skel
		for _, diff := range []int{DiffDay, DiffMonth, DiffYear, DiffEra} {
			if c := diffLetters[diff : diff+1]; !strings.Contains(date.String(), c) {
				full = c + full
				r.By[diff] = RangePattern{Second: whole(full)}
			}
		}
		p := whole(date.String())
		for _, diff := range []int{DiffAMPM, DiffHour, DiffMinute} {
			if t := r.By[diff]; t.First != "" {
				r.By[diff] = splitRange(fill(r.Glue, t.First+t.Second, p), t.LaterFirst)
			}
		}
	}
	return r
}
