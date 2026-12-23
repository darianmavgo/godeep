package v8

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/cldr"
)

// This file writes dates the way a language does: the options make a
// skeleton of fields, cldr finds the pattern of the language for it, and the
// pattern is filled in. V8 and ICU do the same.

var hourLetters = map[string]byte{"h11": 'K', "h12": 'h', "h23": 'H', "h24": 'k'}

var styleNames = []string{"full", "long", "medium", "short"}

// hourLetter returns the letter of the hours a locale prefers.
func (t localeTag) hourLetter() byte {
	r := t.region
	if r == "" {
		r = cldr.Home(t.lang)
	}
	if h := cldr.HourCycle(t.lang + "_" + r); h != 0 {
		return h
	}
	if h := cldr.HourCycle(r); h != 0 {
		return h
	}
	return 'H'
}

// hourCycle picks the hour cycle from the options hour12 and hourCycle and
// the locale.
func (t localeTag) hourCycle(hc string, h12, hasH12 bool) string {
	def := map[byte]string{'h': "h12", 'K': "h11", 'k': "h24"}[t.hourLetter()]
	if def == "" {
		def = "h23"
	}
	twelve := def == "h11" || def == "h12"
	switch {
	case hasH12 && h12 && twelve, hasH12 && !h12 && !twelve:
		return def
	case hasH12 && h12:
		if t.region == "JP" || t.region == "" && t.lang == "ja" {
			return "h11"
		}
		return "h12"
	case hasH12:
		return "h23"
	case hc != "":
		return hc
	}
	if hc, ok := t.get("hc"); ok && hourLetters[hc] != 0 {
		return hc
	}
	return def
}

// skeleton writes the options as the fields of a pattern.
func (f *dateFormat) skeleton() string {
	var b strings.Builder
	add := func(v string, m map[string]string) { b.WriteString(m[v]) }
	add(f.weekday, map[string]string{"narrow": "EEEEE", "long": "EEEE", "short": "EEE"})
	add(f.era, map[string]string{"narrow": "GGGGG", "long": "GGGG", "short": "GGG"})
	add(f.year, map[string]string{"2-digit": "yy", "numeric": "y"})
	add(f.month, map[string]string{"narrow": "MMMMM", "long": "MMMM", "short": "MMM", "2-digit": "MM", "numeric": "M"})
	add(f.day, map[string]string{"2-digit": "dd", "numeric": "d"})
	add(f.dayPeriod, map[string]string{"narrow": "BBBBB", "long": "BBBB", "short": "B"})
	h := string(rune(hourLetters[f.hc]))
	add(f.hour, map[string]string{"2-digit": h + h, "numeric": h})
	add(f.minute, map[string]string{"2-digit": "mm", "numeric": "m"})
	add(f.second, map[string]string{"2-digit": "ss", "numeric": "s"})
	b.WriteString(strings.Repeat("S", f.frac))
	add(f.tzName, map[string]string{"long": "zzzz", "short": "z", "longOffset": "OOOO", "shortOffset": "O", "longGeneric": "vvvv", "shortGeneric": "v"})
	return b.String()
}

// pattern returns the date pattern of the format.
func (f *dateFormat) pattern() string {
	if f.pat != "" {
		return f.pat
	}
	d := f.loc.data()
	skel := ""
	if f.dateStyle+f.timeStyle != "" {
		p := d.StylePattern(slices.Index(styleNames, f.dateStyle), slices.Index(styleNames, f.timeStyle))
		hour := byte(0)
		for _, it := range cldr.Split(p) {
			if !it.Text && strings.Contains("hHkK", it.S[:1]) {
				hour = it.S[0]
			}
		}
		if hour == 0 || hour == hourLetters[f.hc] {
			f.pat = p
			return p
		}
		skel = strings.Map(func(r rune) rune {
			switch r {
			case 'a', 'b', 'B':
				return -1
			case 'h', 'H', 'k', 'K':
				return rune(hourLetters[f.hc])
			}
			return r
		}, cldr.Skeleton(p))
	} else {
		skel = f.skeleton()
	}
	l := cldr.Split(d.Pattern(skel, f.loc.hourLetter(), (&numFormat{loc: f.loc, nu: f.nu}).symbol("decimal")))
	f.pat = cldr.Join(f.setHours(l))
	return f.pat
}

// setHours gives the hours of a pattern the hour cycle of the format.
func (f *dateFormat) setHours(l []cldr.Item) []cldr.Item {
	for i := range l {
		if it := &l[i]; !it.Text && strings.Contains("hHkK", it.S[:1]) {
			it.S = strings.Repeat(string(rune(hourLetters[f.hc])), len(it.S))
			if i > 0 && l[i-1].S[0] == 'd' && !l[i-1].Text {
				it.S = "\x00" + it.S
			}
		}
	}
	for i := range l {
		if strings.HasPrefix(l[i].S, "\x00") {
			l[i].S = l[i].S[1:]
			l = slices.Insert(l, i, cldr.Item{S: " ", Text: true})
			break
		}
	}
	return l
}

var fieldParts = map[byte]string{'E': "weekday", 'c': "weekday", 'e': "weekday", 'G': "era", 'y': "year", 'M': "month", 'L': "month", 'd': "day",
	'a': "dayPeriod", 'b': "dayPeriod", 'B': "dayPeriod", 'h': "hour", 'H': "hour", 'K': "hour", 'k': "hour", 'm': "minute", 's': "second",
	'S': "fractionalSecond", 'z': "timeZoneName", 'O': "timeZoneName", 'v': "timeZoneName"}

func (f *dateFormat) parts(ms float64) []part { return f.fill(f.pattern(), ms) }

// fill writes a time with a pattern.
func (f *dateFormat) fill(pattern string, ms float64) []part {
	items := cldr.Split(pattern)
	d := splitDate(ms + zoneAt(f.zone, ms))
	loc := f.loc.data()
	has := func(c string) bool {
		return slices.ContainsFunc(items, func(it cldr.Item) bool { return !it.Text && it.S[:1] == c })
	}
	pick := func(key string, i int) string {
		if l := loc.List(cldr.Core, key); i < len(l) {
			return l[i]
		}
		return ""
	}
	text := func(kind, form string, n, i int) string {
		w := "abbreviated"
		switch n {
		case 4:
			w = "wide"
		case 5:
			w = "narrow"
		case 6:
			w = "short"
		}
		if s := pick("c/"+kind+"/"+form+"/"+w, i); s != "" {
			return s
		}
		return pick("c/"+kind+"/format/"+w, i)
	}
	ampm := func(n int) string {
		return pick("c/AmPmMarkers"+map[int]string{4: "", 5: "Narrow"}[n]+map[bool]string{true: "Abbr"}[n < 4], b2i(d.h >= 12))
	}
	period := func(n int, name string) string {
		w := map[int]string{4: "wide", 5: "narrow"}[n]
		if w == "" {
			w = "abbreviated"
		}
		return loc.Get(cldr.Core, "c/dayPeriod/format/"+w+"/"+name)
	}
	field := func(s string) string {
		n := len(s)
		num := func(v int) string { return localDigits(fmt.Sprintf("%0*d", n, v), f.nu) }
		switch s[0] {
		case 'G':
			w := map[int]string{4: "wide", 5: "narrow"}[n]
			if w == "" {
				w = "abbreviated"
			}
			return loc.Get(cldr.Core, "c/eras/"+w+"/"+strconv.Itoa(b2i(d.y > 0)))
		case 'y':
			y := d.y
			if y <= 0 {
				y = 1 - y
			}
			if n == 2 {
				y %= 100
			}
			return num(y)
		case 'M', 'L':
			if n < 3 {
				return num(d.mon + 1)
			}
			return text("monthNames", map[byte]string{'M': "format", 'L': "stand-alone"}[s[0]], n, d.mon)
		case 'd':
			return num(d.d)
		case 'E':
			return text("dayNames", "format", n, d.wd)
		case 'c', 'e':
			if n < 3 {
				return num(d.wd + 1)
			}
			return text("dayNames", map[byte]string{'e': "format", 'c': "stand-alone"}[s[0]], n, d.wd)
		case 'a':
			return ampm(n)
		case 'b', 'B':
			sharp := (!has("m") || d.min == 0) && (!has("s") || d.s == 0)
			if d.h == 12 && sharp && (s[0] == 'b' || loc.Get(cldr.Core, "d/noon") != "") {
				if p := period(n, "noon"); p != "" {
					return p
				}
			}
			name := ""
			if s[0] == 'B' {
				loc.Each(cldr.Core, "d/", func(k, v string) {
					if len(v) < 4 {
						return
					}
					from, _ := strconv.Atoi(v[:2])
					to, _ := strconv.Atoi(v[2:])
					if from < to && d.h >= from && d.h < to || from > to && (d.h >= from || d.h < to) {
						name = k
					}
				})
			}
			if name != "" {
				if p := period(n, name); p != "" {
					return p
				}
			}
			return ampm(n)
		case 'h':
			return num((d.h+11)%12 + 1)
		case 'H':
			return num(d.h)
		case 'K':
			return num(d.h % 12)
		case 'k':
			return num((d.h+23)%24 + 1)
		case 'm':
			return num(d.min)
		case 's':
			return num(d.s)
		case 'S':
			return localDigits(fmt.Sprintf("%03d", d.ms)[:min(n, 3)], f.nu)
		case 'z':
			return f.zoneText(ms, map[bool]string{true: "long", false: "short"}[n == 4])
		case 'O':
			return f.zoneText(ms, map[bool]string{true: "longOffset", false: "shortOffset"}[n == 4])
		case 'v':
			return f.zoneText(ms, map[bool]string{true: "longGeneric", false: "shortGeneric"}[n == 4])
		}
		return s
	}
	var l []part
	for _, it := range items {
		typ, s := "literal", it.S
		if !it.Text {
			if typ = fieldParts[s[0]]; typ == "" {
				typ = "literal"
			}
			s = field(s)
		}
		// V8 keeps the plain spaces that pages expect.
		s = strings.NewReplacer("\u202f", " ", "\u2009", " ").Replace(s)
		if n := len(l); typ == "literal" && n > 0 && l[n-1].typ == typ {
			l[n-1].val += s
		} else if s != "" {
			l = append(l, part{typ, s})
		}
	}
	return l
}

// resolvedParts lists the options that a pattern stands for, as V8 finds
// them.
func (f *dateFormat) resolvedParts() (kv []any) {
	p := f.pattern()
	for _, it := range []struct {
		name  string
		pairs []string
	}{
		{"weekday", []string{"EEEEE", "narrow", "EEEE", "long", "EEE", "short", "ccccc", "narrow", "cccc", "long", "ccc", "short"}},
		{"era", []string{"GGGGG", "narrow", "GGGG", "long", "GGG", "short"}},
		{"year", []string{"yy", "2-digit", "y", "numeric"}},
		{"month", []string{"MMMMM", "narrow", "MMMM", "long", "MMM", "short", "MM", "2-digit", "M", "numeric", "LLLLL", "narrow", "LLLL", "long", "LLL", "short", "LL", "2-digit", "L", "numeric"}},
		{"day", []string{"dd", "2-digit", "d", "numeric"}},
		{"dayPeriod", []string{"BBBBB", "narrow", "bbbbb", "narrow", "BBBB", "long", "bbbb", "long", "B", "short", "b", "short"}},
		{"hour", []string{"HH", "2-digit", "H", "numeric", "hh", "2-digit", "h", "numeric", "kk", "2-digit", "k", "numeric", "KK", "2-digit", "K", "numeric"}},
		{"minute", []string{"mm", "2-digit", "m", "numeric"}},
		{"second", []string{"ss", "2-digit", "s", "numeric"}},
		{"timeZoneName", []string{"zzzz", "long", "z", "short", "OOOO", "longOffset", "O", "shortOffset", "vvvv", "longGeneric", "v", "shortGeneric"}},
	} {
		if it.name == "timeZoneName" {
			if n := strings.Count(p, "S"); n > 0 {
				kv = append(kv, "fractionalSecondDigits", n)
			}
		}
		for i := 0; i < len(it.pairs); i += 2 {
			if strings.Contains(p, it.pairs[i]) {
				kv = append(kv, it.name, it.pairs[i+1])
				break
			}
		}
	}
	return kv
}
