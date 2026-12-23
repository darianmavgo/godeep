// Package cldr has the language data of Intl: how numbers, dates, lists,
// relative times and names are written in each language. It is Unicode's CLDR
// as Chromium ships it (data.bin, made by gen from the ICU sources; Unicode
// License V3, see LICENSE).
package cldr

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"sync"
)

//go:embed data.bin
var data []byte

// Chunk is a part of the data of a locale, unpacked when first used.
type Chunk int

const (
	Core      Chunk = iota // n/ numbers, c/ dates, f/ fields, l/ lists, p/ o/ plurals, d/ day periods
	Money                  // s/ symbol and name, w/ narrow symbol, p/ plural names, u/ patterns
	Units                  // l/ long, s/ short, n/ narrow
	Names                  // l/ ls/ languages, s/ sa/ ss/ scripts, r/ rs/ regions, t/ calendars, p/ patterns
	ZoneNames              // ZONE/ and meta:ZONE/ ls ld lg ss sd sg names, ec city; patterns
	Dates                  // CALENDAR/ what Core has in c/ (see calendar.go)
	chunks
)

// Locale is a locale with data. Its methods are safe for concurrent use.
type Locale struct {
	Name  string // as ICU writes it: zh_Hant_TW
	up    *Locale
	raw   [chunks][]byte
	once  [chunks]sync.Once
	m     [chunks]map[string]string
	dates sync.Once
	gen   *generator
	cals  sync.Map // the views of Calendar
}

type tables struct {
	locales map[string]*Locale
	alias   map[string]string
	digits  map[string]string
	hours   map[string]string
	money   map[string]string
	week    map[string]string
	ranges  map[string]string
	likely  map[string]string
	zones   map[string]string            // by name in lower case: the name, or the name and the one it stands for
	uses    map[string]string            // the metazones of a zone: NAME,FROM,TO;... in minutes
	golden  map[string]string            // METAZONE/REGION: the zone that shows the time there
	primary map[string]string            // the zone a region is named by
	regions map[string]string            // where a zone is
	prefer  map[string]string            // the calendars used in a region
	types   map[string]string            // KEY:TYPE of Unicode extensions: the current name
	plurals map[string]string            // p/LANG or o/LANG: a set; SET/CATEGORY: a rule, with _ for a space
	eras    map[string]string            // the first days of the Japanese eras
	aliases map[string]map[string]string // language, script, territory, variant, subdivision
}

var load = sync.OnceValue(func() *tables {
	t := &tables{locales: map[string]*Locale{}, alias: map[string]string{}, aliases: map[string]map[string]string{}}
	n := binary.LittleEndian.Uint32(data)
	head, _ := io.ReadAll(flate.NewReader(bytes.NewReader(data[4 : 4+n])))
	rest := data[4+n:]
	index, common, _ := strings.Cut(string(head), "\n\n")
	for l := range strings.Lines(index) {
		f := strings.Split(strings.TrimSuffix(l, "\n"), "\t")
		if strings.HasPrefix(f[1], "=") {
			t.alias[f[0]] = f[1][1:]
			continue
		}
		x := &Locale{Name: f[0], up: t.locales[f[1]]}
		for i := range x.raw {
			n, _ := strconv.Atoi(f[2+i])
			x.raw[i], rest = rest[:n], rest[n:]
		}
		t.locales[f[0]] = x
	}
	for l := range strings.Lines(common) {
		k, v, _ := strings.Cut(strings.TrimSuffix(l, "\n"), "\t")
		m := map[string]string{}
		for _, e := range strings.Fields(v) {
			a, b, _ := strings.Cut(e, "=")
			m[a] = b
		}
		switch k {
		case "digits":
			t.digits = m
		case "hours":
			t.hours = m
		case "currency":
			t.money = m
		case "week":
			t.week = m
		case "ranges":
			t.ranges = m
		case "likely":
			t.likely = m
		case "calendars":
			t.prefer = m
		case "types":
			t.types = m
		case "plurals":
			t.plurals = m
		case "japanese":
			t.eras = m
		case "metazones":
			t.uses = m
		case "golden":
			t.golden = m
		case "primary":
			t.primary = m
		case "regions":
			t.regions = m
		case "zones":
			t.zones = map[string]string{}
			for k, v := range m {
				t.zones[strings.ToLower(k)] = strings.TrimSuffix(k+"="+v, "=")
			}
		default:
			t.aliases[strings.TrimPrefix(k, "alias-")] = m
		}
	}
	return t
})

// Find returns the locale that serves a language tag such as zh-TW, or nil.
func Find(tag string) *Locale {
	t := load()
	s := strings.ReplaceAll(tag, "-", "_")
	for s != "" && s != "root" {
		if a := t.alias[s]; a != "" {
			s = a
		}
		if l := t.locales[s]; l != nil {
			return l
		}
		s = s[:max(strings.LastIndexByte(s, '_'), 0)]
	}
	return nil
}

// Digits returns the ten digits of a numbering system, or "".
func Digits(nu string) string { return load().digits[nu] }

// NumberingSystems returns the numbering systems that have digits.
func NumberingSystems() []string {
	var l []string
	for k := range load().digits {
		l = append(l, k)
	}
	return l
}

// CurrencyDigits returns how many decimals a currency has.
func CurrencyDigits(code string) int {
	if n, err := strconv.Atoi(load().money[code]); err == nil {
		return n
	}
	return 2
}

func (l *Locale) chunk(c Chunk) map[string]string {
	l.once[c].Do(func() {
		if len(l.raw[c]) == 0 {
			return
		}
		b, _ := io.ReadAll(flate.NewReader(bytes.NewReader(l.raw[c])))
		m := map[string]string{}
		last := ""
		for s := range strings.Lines(string(b)) {
			k, v, _ := strings.Cut(s[1:len(s)-1], "\x02")
			last = last[:s[0]-' '] + k
			m[last] = v
		}
		l.m[c] = m
	})
	return l.m[c]
}

// Get returns a string, or "" if there is none.
func (l *Locale) Get(c Chunk, key string) string {
	for ; l != nil; l = l.up {
		if v, ok := l.chunk(c)[key]; ok {
			return v
		}
	}
	return ""
}

// List returns the element of an array.
func (l *Locale) List(c Chunk, key string) []string {
	if s := l.Get(c, key); s != "" {
		return strings.Split(s, "\x01")
	}
	return nil
}

// Each calls f for all strings whose key starts with prefix, in no order.
func (l *Locale) Each(c Chunk, prefix string, f func(key, val string)) {
	seen := map[string]bool{}
	for ; l != nil; l = l.up {
		for k, v := range l.chunk(c) {
			if strings.HasPrefix(k, prefix) && !seen[k] {
				seen[k] = true
				if v != "" {
					f(k[len(prefix):], v)
				}
			}
		}
	}
}

// HourCycle returns the preferred hour letter (h, H, K or k) of a region
// or, as in es_US, of a language there. It is 0 if there is none.
func HourCycle(region string) byte {
	if h := load().hours[region]; h != "" {
		return h[0]
	}
	return 0
}

// Week returns the first day of the week in a region and its weekend, where 1
// is Sunday.
func Week(region string) (first, from, to int) {
	s := load().week[region]
	if s == "" {
		s = load().week["001"]
	}
	l := strings.Split(s, ",")
	first, _ = strconv.Atoi(l[0])
	from, _ = strconv.Atoi(l[1])
	to, _ = strconv.Atoi(l[2])
	return first, from, to
}

// RangePlural returns the plural category of a range, from those of its ends.
func RangePlural(lang, a, b string) string {
	for r := range strings.SplitSeq(load().ranges[lang], ",") {
		if c, ok := strings.CutPrefix(r, a+"."+b+"."); ok {
			return c
		}
	}
	return b
}

// Supported reports whether a tag names a locale with data itself.
func Supported(tag string) bool {
	t := load()
	s := strings.ReplaceAll(tag, "-", "_")
	return s != "root" && (t.locales[s] != nil || t.alias[s] != "")
}

// Currencies returns the codes that have a name.
func Currencies() []string {
	var l []string
	Find("en").Each(Money, "s/", func(k, _ string) { l = append(l, k) })
	return l
}
