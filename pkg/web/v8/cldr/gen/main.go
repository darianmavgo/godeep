// Command gen makes ../data.bin, the language data of Intl, from the sources
// of ICU's data (the source/data folder of Chromium's third_party/icu):
//
//	go run ./pkg/web/v8/cldr/gen -icu .../third_party/icu
//
// A locale has several chunks (see cldr.go), each compressed on its own and
// holding only what differs from the parent locale.
package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// node is a resource: a string, an array or a table.
type node struct {
	str   string
	arr   []*node
	kids  map[string]*node
	alias string
}

type parser struct {
	s    string
	i    int
	file string
}

func (p *parser) space() {
	for p.i < len(p.s) {
		switch {
		case strings.HasPrefix(p.s[p.i:], "//"):
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		case strings.HasPrefix(p.s[p.i:], "/*"):
			p.i += strings.Index(p.s[p.i:], "*/") + 2
		case strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0:
			p.i++
		default:
			return
		}
	}
}

func (p *parser) fail(why string) { log.Fatalf("%s: %s at %d: %.60q", p.file, why, p.i, p.s[p.i:]) }

// text reads quoted strings, which join, or a bare word.
func (p *parser) text() (s string, quoted bool) {
	for p.i < len(p.s) && p.s[p.i] == '"' {
		quoted = true
		p.i++
		for p.s[p.i] != '"' {
			if p.s[p.i] != '\\' {
				s += p.s[p.i : p.i+1]
				p.i++
				continue
			}
			c := p.s[p.i+1]
			p.i += 2
			switch c {
			case 'u':
				n, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32)
				if err != nil {
					p.fail("bad escape")
				}
				s += string(rune(n))
				p.i += 4
			case 'n':
				s += "\n"
			default:
				s += string(c)
			}
		}
		p.i++
		p.space()
	}
	if quoted {
		return s, true
	}
	start := p.i
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n{},:", p.s[p.i]) < 0 {
		p.i++
	}
	s = p.s[start:p.i]
	p.space()
	return s, false
}

// body reads what stands between braces.
func (p *parser) body(typ string) *node {
	p.i++
	p.space()
	n := &node{}
	for p.s[p.i] != '}' {
		if p.s[p.i] == '{' { // an array of arrays or tables
			n.arr = append(n.arr, p.body(""))
			p.comma()
			continue
		}
		s, _ := p.text()
		kind := ""
		if p.s[p.i] == ':' {
			p.i++
			kind, _ = p.text()
			if p.s[p.i] == '(' {
				p.fail("unexpected (")
			}
		}
		if p.s[p.i] == '{' {
			if n.kids == nil {
				n.kids = map[string]*node{}
			}
			n.kids[s] = p.body(strings.TrimSuffix(kind, "(nofallback)"))
			p.comma()
			continue
		}
		n.arr = append(n.arr, &node{str: s})
		p.comma()
		if s == "" && p.s[p.i] != '}' && p.s[p.i] != '"' {
			p.fail("stuck")
		}
	}
	p.i++
	p.space()
	if typ == "alias" {
		n.alias = n.arr[0].str
	}
	if n.kids == nil && len(n.arr) == 1 && !strings.Contains(typ, "array") {
		return &node{str: n.arr[0].str, alias: n.alias}
	}
	return n
}

func (p *parser) comma() {
	if p.s[p.i] == ',' {
		p.i++
		p.space()
	}
}

func parse(file string) *node {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	p := &parser{s: strings.TrimPrefix(string(b), "\ufeff"), file: file}
	p.space()
	p.text()
	if p.s[p.i] == ':' {
		p.i++
		p.text()
	}
	return p.body("table")
}

var (
	icu   = flag.String("icu", "", "the third_party/icu folder of Chromium")
	out   = flag.String("o", "pkg/web/v8/cldr/data.bin", "where the result goes")
	files = map[string]*node{}
)

func file(dir, loc string) *node {
	k := dir + "/" + loc
	n, ok := files[k]
	if !ok {
		n = parse(filepath.Join(*icu, "source/data", dir, loc+".txt"))
		files[k] = n
	}
	return n
}

func (n *node) at(path string) *node {
	for _, k := range strings.Split(path, "/") {
		if n == nil || n.kids == nil {
			return nil
		}
		n = n.kids[k]
	}
	return n
}

// parent returns the locale that loc falls back to.
func parent(loc string) string {
	if n := file("locales", loc); n != nil {
		if p := n.kids["%%Parent"]; p != nil {
			return p.str
		}
	}
	if i := strings.LastIndexByte(loc, '_'); i > 0 {
		return loc[:i]
	}
	return "root"
}

func chain(loc string) []string {
	l := []string{loc}
	for loc != "root" {
		loc = parent(loc)
		l = append(l, loc)
	}
	slices.Reverse(l)
	return l
}

// resolve returns a resource as loc sees it: with all it inherits.
func resolve(dir, loc, path string) *node {
	r := &node{}
	for _, l := range chain(loc) {
		n := file(dir, l).at(path)
		if n == nil {
			continue
		}
		if n.alias != "" {
			r = resolve(dir, loc, strings.TrimPrefix(n.alias, "/LOCALE/"))
			continue
		}
		if n.kids == nil {
			r = n
			continue
		}
		if r.kids == nil {
			r = &node{kids: map[string]*node{}}
		} else {
			c := &node{kids: map[string]*node{}}
			for k, v := range r.kids {
				c.kids[k] = v
			}
			r = c
		}
		for k, v := range n.kids {
			if v.kids != nil || v.alias != "" {
				if x := resolve(dir, loc, path+"/"+k); r.kids[k] == nil || x.kids == nil {
					r.kids[k] = x
				} else {
					r.kids[k] = merge(r.kids[k], x)
				}
			} else {
				r.kids[k] = v
			}
		}
	}
	return r
}

func merge(a, b *node) *node {
	if a.kids == nil || b.kids == nil {
		return b
	}
	r := &node{kids: map[string]*node{}}
	for k, v := range a.kids {
		r.kids[k] = v
	}
	for k, v := range b.kids {
		if o := r.kids[k]; o != nil {
			v = merge(o, v)
		}
		r.kids[k] = v
	}
	return r
}

// flat adds the strings of n to m. The strings of an array are joined with
// \x01.
func flat(m map[string]string, key string, n *node, keep func(string) bool) {
	if n.kids == nil {
		if !keep(key) || n.str == "" && n.arr == nil {
			return
		}
		s := n.str
		for i, e := range n.arr {
			if i > 0 {
				s += "\x01"
			}
			if e.arr != nil {
				e = e.arr[0]
			}
			s += e.str
		}
		m[key] = s
		return
	}
	for k, v := range n.kids {
		flat(m, key+"/"+k, v, keep)
	}
}

func all(string) bool { return true }

var dropped = regexp.MustCompile(`%variant|/case/|/gender$|/dnam$|/miscPatterns/a|dayOfYear|dayperiod-|weekOfMonth|weekdayOfMonth|/(sun|mon|tue|wed|thu|fri|sat)(-|/)|^c/(cyclic|leap)`)

func keep(k string) bool { return !dropped.MatchString(k) }

// core has numbers, dates, relative times, lists and plurals.
func core(loc string) map[string]string {
	m := map[string]string{}
	ne := resolve("locales", loc, "NumberElements")
	def, nat := ne.kids["default"].str, ne.kids["native"].str
	m["n/default"], m["n/native"] = def, nat
	m["n/mingroup"] = ne.kids["minimumGroupingDigits"].str
	for _, nu := range []string{"latn", def, nat} {
		if x := ne.kids[nu]; x != nil {
			flat(m, "n/"+nu, x, keep)
		}
	}
	g := resolve("locales", loc, "calendar/gregorian")
	for _, k := range []string{"AmPmMarkers", "AmPmMarkersAbbr", "AmPmMarkersNarrow", "DateTimePatterns", "DateTimePatterns%atTime", "appendItems", "availableFormats", "dayNames", "monthNames", "dayPeriod", "eras", "intervalFormats"} {
		if x := g.kids[k]; x != nil {
			flat(m, "c/"+k, x, func(k string) bool {
				return keep(k) && !strings.Contains(k, "/other") && !strings.Contains(k, "/one") && (!strings.HasPrefix(k, "c/intervalFormats") || !strings.Contains(k, "Q"))
			})
		}
	}
	flat(m, "f", resolve("locales", loc, "fields"), keep)
	flat(m, "l", resolve("locales", loc, "listPattern"), keep)
	pl := file("misc", "plurals")
	for _, k := range []string{"locales", "locales_ordinals"} {
		set := lang(loc, pl.kids[k])
		if set == nil {
			continue
		}
		for c, r := range pl.at("rules/" + set.str).kids {
			rule, _, _ := strings.Cut(r.str, "@")
			key := "p/"
			if k == "locales_ordinals" {
				key = "o/"
			}
			if len(r.arr) > 0 {
				rule = ""
			}
			m[key+c] = strings.TrimSpace(rule) + " "
		}
	}
	dp := file("misc", "dayPeriods")
	if set := lang(loc, dp.kids["locales"]); set != nil {
		for k, r := range dp.at("rules/" + set.str).kids {
			if a := r.kids["at"]; a != nil {
				m["d/"+k] = a.str[:2]
			} else {
				m["d/"+k] = r.kids["from"].str[:2] + r.kids["before"].str[:2]
			}
		}
	}
	return m
}

func lang(loc string, n *node) *node {
	for {
		if x := n.kids[loc]; x != nil {
			return x
		}
		i := strings.LastIndexByte(loc, '_')
		if i < 0 {
			return nil
		}
		loc = loc[:i]
	}
}

func money(loc string) map[string]string {
	m := map[string]string{}
	for _, k := range [][2]string{{"Currencies", "s"}, {"Currencies%narrow", "w"}, {"CurrencyPlurals", "p"}, {"CurrencyUnitPatterns", "u"}} {
		flat(m, k[1], resolve("curr", loc, k[0]), all)
	}
	for k, v := range m { // a symbol that is the code says nothing
		if x, name, ok := strings.Cut(v, "\x01"); ok && k[:2] == "s/" && x == k[2:] {
			m[k] = "\x01" + name
		}
	}
	return m
}

var units = strings.Fields("acre bit byte celsius centimeter day degree fahrenheit fluid-ounce foot gallon gigabit gigabyte gram hectare hour inch kilobit kilobyte kilogram kilometer liter megabit megabyte meter microsecond mile mile-scandinavian milliliter millimeter millisecond minute month nanosecond ounce percent petabyte pound second stone terabit terabyte week yard year " +
	"kilometer-per-hour mile-per-hour meter-per-second mile-per-gallon liter-per-kilometer")

func unitData(loc string) map[string]string {
	m := map[string]string{}
	for _, k := range [][2]string{{"units", "l"}, {"unitsShort", "s"}, {"unitsNarrow", "n"}} {
		n := resolve("unit", loc, k[0])
		for typ, t := range n.kids {
			for u, x := range t.kids {
				if slices.Contains(units, u) || typ == "compound" && u == "per" {
					flat(m, k[1]+"/"+u, x, keep)
				}
			}
		}
	}
	return m
}

func names(loc string) map[string]string {
	m := map[string]string{}
	for _, k := range [][3]string{{"lang", "Languages", "l"}, {"lang", "Languages%short", "ls"}, {"lang", "Languages%menu", "x"}, {"lang", "Scripts", "s"}, {"lang", "Scripts%stand-alone", "sa"}, {"lang", "Scripts%short", "ss"}, {"region", "Countries", "r"}, {"region", "Countries%short", "rs"}} {
		if k[2] != "x" {
			flat(m, k[2], resolve(k[0], loc, k[1]), all)
		}
	}
	flat(m, "t", resolve("lang", loc, "Types/calendar"), all)
	flat(m, "p", resolve("lang", loc, "localeDisplayPattern"), all)
	return m
}

func write(m, up map[string]string) []byte {
	var keys []string
	for k, v := range m {
		if o, ok := up[k]; !ok || o != v {
			keys = append(keys, k)
		}
	}
	for k := range up {
		if _, ok := m[k]; !ok {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	var b bytes.Buffer
	w, _ := flate.NewWriter(&b, 9)
	last := ""
	for _, k := range keys {
		// A key gives what it shares with the one before as a character.
		n := 0
		for n < len(k) && n < len(last) && k[n] == last[n] && n < 90 {
			n++
		}
		if strings.ContainsAny(m[k], "\n\x02") {
			log.Fatalf("%q has a separator", m[k])
		}
		fmt.Fprintf(w, "%c%s\x02%s\n", ' '+n, k[n:], m[k])
		last = k
	}
	w.Close()
	return b.Bytes()
}

func main() {
	flag.Parse()
	var filter struct {
		LocaleFilter struct {
			Includelist []string `json:"includelist"`
		} `json:"localeFilter"`
	}
	b, err := os.ReadFile(filepath.Join(*icu, "filters/common.json"))
	if err != nil {
		log.Fatal(err)
	}
	b = regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAll(b, nil)
	if err := json.Unmarshal(b, &filter); err != nil {
		log.Fatal(err)
	}
	list, _ := filepath.Glob(filepath.Join(*icu, "source/data/locales/*.txt"))
	var index, data bytes.Buffer
	made := map[string][4]map[string]string{"": {}}
	var locs []string
	for _, f := range list {
		loc := strings.TrimSuffix(filepath.Base(f), ".txt")
		l, _, _ := strings.Cut(loc, "_")
		if slices.Contains(filter.LocaleFilter.Includelist, l) && !strings.HasSuffix(loc, "POSIX") {
			locs = append(locs, loc)
		}
	}
	sort.Slice(locs, func(i, j int) bool { // parents first
		a, b := chainLen(locs[i]), chainLen(locs[j])
		return a < b || a == b && locs[i] < locs[j]
	})
	var size [4]int
	for _, loc := range locs {
		if a := file("locales", loc).kids["%%ALIAS"]; a != nil {
			fmt.Fprintf(&index, "%s\t=%s\n", loc, a.str)
			continue
		}
		up := ""
		if loc != "root" {
			up = parent(loc)
		}
		m := [4]map[string]string{core(loc), money(loc), unitData(loc), names(loc)}
		made[loc] = m
		fmt.Fprintf(&index, "%s\t%s", loc, up)
		for i := range m {
			c := write(m[i], made[up][i])
			fmt.Fprintf(&index, "\t%d", len(c))
			data.Write(c)
			size[i] += len(c)
		}
		index.WriteByte('\n')
	}
	index.WriteByte('\n')
	common(&index)
	var z bytes.Buffer
	w, _ := flate.NewWriter(&z, 9)
	w.Write(index.Bytes())
	w.Close()
	r := binary.LittleEndian.AppendUint32(nil, uint32(z.Len()))
	r = append(append(r, z.Bytes()...), data.Bytes()...)
	if err := os.WriteFile(*out, r, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(locs), "locales,", len(r), "bytes: index", z.Len(), "chunks", size)
}

func chainLen(loc string) int {
	if a := file("locales", loc).kids["%%ALIAS"]; a != nil {
		return 99
	}
	return len(chain(loc))
}

// common writes what is not of one language.
func common(w *bytes.Buffer) {
	line := func(k string, m map[string]string) {
		var l []string
		for a, b := range m {
			l = append(l, a+"="+b)
		}
		sort.Strings(l)
		fmt.Fprintf(w, "%s\t%s\n", k, strings.Join(l, " "))
	}
	digits := map[string]string{}
	for k, n := range file("misc", "numberingSystems").kids["numberingSystems"].kids {
		if n.kids["algorithmic"].str == "0" {
			digits[k] = n.kids["desc"].str
		}
	}
	line("digits", digits)
	sup := file("misc", "supplementalData")
	hours := map[string]string{}
	for k, n := range sup.kids["timeData"].kids {
		hours[k] = n.kids["preferred"].str
	}
	line("hours", hours)
	cur := map[string]string{}
	for k, n := range file("curr", "supplementalData").kids["CurrencyMeta"].kids {
		cur[k] = n.arr[0].str
	}
	line("currency", cur)
	week := map[string]string{}
	for k, n := range sup.kids["weekData"].kids {
		week[k] = n.arr[0].str + "," + n.arr[2].str + "," + n.arr[4].str
	}
	line("week", week)
	ranges := map[string]string{}
	pr := file("misc", "pluralRanges")
	for k, n := range pr.kids["locales"].kids {
		var l []string
		for _, r := range pr.kids["rules"].kids[n.str].arr {
			l = append(l, r.arr[0].str+"."+r.arr[1].str+"."+r.arr[2].str)
		}
		ranges[k] = strings.Join(l, ",")
	}
	line("ranges", ranges)
}
