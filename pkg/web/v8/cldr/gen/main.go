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
	"time"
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
	if n.kids == nil && len(n.arr) == 1 && n.arr[0].arr == nil && !strings.Contains(typ, "array") {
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

var pluralKinds = map[string]string{"p/": "locales", "o/": "locales_ordinals"}

// pluralRule returns a rule without its samples.
func pluralRule(r *node) string {
	if len(r.arr) > 0 {
		return ""
	}
	rule, _, _ := strings.Cut(r.str, "@")
	return strings.TrimSpace(rule)
}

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
	// Of the other numbering systems, what is not as in latn.
	for nu, x := range ne.kids {
		if x.kids == nil || slices.Contains([]string{"latn", def, nat}, nu) {
			continue
		}
		o := map[string]string{}
		flat(o, "n/"+nu, x, keep)
		for k, v := range o {
			if l, ok := m["n/latn"+strings.TrimPrefix(k, "n/"+nu)]; !ok || l != v {
				m[k] = v
			}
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
	for key, k := range pluralKinds {
		set := lang(loc, pl.kids[k])
		if set == nil {
			continue
		}
		for c, r := range pl.at("rules/" + set.str).kids {
			m[key+c] = pluralRule(r) + " "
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

const chunks = 6

// What Chrome leaves out of the names of time zones.
var (
	zoneLangs []string
	noZone    = map[string]bool{}
)

// calendars has the dates of the other calendars, as CALENDAR/PATH. "=" stands
// for what the Gregorian calendar has there, "~" for what the calendar in
// alike has.
func calendars(loc string) map[string]string {
	greg := calendar(loc, "gregorian")
	all, m := map[string]map[string]string{}, map[string]string{}
	get := func(c string) map[string]string {
		if all[c] == nil {
			all[c] = calendar(loc, c)
		}
		return all[c]
	}
	for c := range file("locales", "root").kids["calendar"].kids {
		if c == "gregorian" || c == "generic" || c == "islamic-rgsa" || c == "default" {
			continue
		}
		like := map[string]string{"islamic-civil": "islamic", "islamic-tbla": "islamic", "islamic-umalqura": "islamic", "dangi": "chinese", "ethiopic-amete-alem": "ethiopic"}[c]
		if like == "" && c != "buddhist" {
			like = "buddhist"
		}
		for k, v := range get(c) {
			if w, ok := greg[k]; ok && w == v {
				v = "="
			} else if like != "" && get(like)[k] == v {
				v = "~"
			}
			m[c+k] = v
		}
	}
	return m
}

func calendar(loc, name string) map[string]string {
	m := map[string]string{}
	g := resolve("locales", loc, "calendar/"+name)
	for _, k := range []string{"AmPmMarkers", "AmPmMarkersAbbr", "AmPmMarkersNarrow", "DateTimePatterns", "DateTimePatterns%atTime", "appendItems", "availableFormats", "dayNames", "monthNames", "dayPeriod", "eras", "intervalFormats", "monthPatterns"} {
		if x := g.kids[k]; x != nil {
			flat(m, "/"+k, x, func(k string) bool {
				return keep(k) && !strings.Contains(k, "/other") && !strings.Contains(k, "/one") && (!strings.HasPrefix(k, "/intervalFormats") || !strings.Contains(k, "Q"))
			})
		}
	}
	if x := g.at("cyclicNameSets/years/format/abbreviated"); x != nil {
		flat(m, "/years", x, keep)
	}
	digits, has := "", false
	if x := g.kids["DateTimePatterns"]; x != nil {
		for _, e := range x.arr[4:8] {
			if len(e.arr) > 1 {
				digits, has = digits+e.arr[1].str, true
			}
			digits += "\x01"
		}
	}
	if has {
		m["/digits"] = digits
	}
	return m
}

func zoneData(loc string) map[string]string {
	if l, _, _ := strings.Cut(loc, "_"); !slices.Contains(zoneLangs, l) {
		loc = "root"
	}
	m := map[string]string{}
	flat(m, "", resolve("zone", loc, "zoneStrings"), func(k string) bool {
		zone, _, _ := strings.Cut(k[1:], "/")
		return !noZone[zone] && !noZone[k[1:]]
	})
	return m
}

// metazones writes the names that zones share, and where zones are.
func metazones(line func(string, map[string]string)) {
	t := file("misc", "metaZones")
	uses := map[string]string{}
	for zone, n := range t.kids["metazoneInfo"].kids {
		var l []string
		if n.str != "" { // always the same
			l = append(l, n.str)
		}
		for _, e := range n.arr {
			s := e.arr[0].str
			for _, at := range e.arr[1:] {
				d, err := time.Parse("2006-01-02 15:04", at.str)
				if err != nil {
					log.Fatal(err)
				}
				s += "," + strconv.FormatInt(d.Unix()/60, 10)
			}
			l = append(l, s)
		}
		uses[strings.ReplaceAll(zone, ":", "/")] = strings.Join(l, ";")
	}
	line("metazones", uses)
	golden := map[string]string{}
	for meta, n := range t.kids["mapTimezones"].kids {
		for region, z := range n.kids {
			golden[meta+"/"+region] = z.str
		}
	}
	line("golden", golden)
	primary := map[string]string{}
	for region, z := range t.kids["primaryZones"].kids {
		primary[region] = z.str
	}
	info := file("misc", "zoneinfo64")
	regions, known := map[string]string{}, file("misc", "timezoneTypes").at("typeMap/timezone").kids
	count, only := map[string]int{}, map[string]string{}
	for i, z := range info.kids["Names"].arr {
		if r := info.kids["Regions"].arr[i].str; known[strings.ReplaceAll(z.str, "/", ":")] != nil && len(r) == 2 {
			regions[z.str], only[r] = r, z.str
			count[r]++
		}
	}
	for r, n := range count {
		if n == 1 {
			primary[r] = only[r]
		}
	}
	line("primary", primary)
	line("regions", regions)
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
		FeatureFilters struct {
			ZoneTree struct {
				Includelist []string `json:"includelist"`
			} `json:"zone_tree"`
		} `json:"featureFilters"`
		ResourceFilters []struct {
			Categories []string `json:"categories"`
			Rules      []string `json:"rules"`
		} `json:"resourceFilters"`
	}
	b, err := os.ReadFile(filepath.Join(*icu, "filters/common.json"))
	if err != nil {
		log.Fatal(err)
	}
	b = regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAll(b, nil)
	if err := json.Unmarshal(b, &filter); err != nil {
		log.Fatal(err)
	}
	zoneLangs = filter.FeatureFilters.ZoneTree.Includelist
	for _, r := range filter.ResourceFilters {
		if slices.Contains(r.Categories, "zone_tree") {
			for _, k := range r.Rules {
				if k, ok := strings.CutPrefix(k, "-/zoneStrings/"); ok {
					noZone[k] = true
				}
			}
		}
	}
	if len(zoneLangs) < 20 || len(noZone) < 100 {
		log.Fatal("no filters for time zones in common.json")
	}
	list, _ := filepath.Glob(filepath.Join(*icu, "source/data/locales/*.txt"))
	var index, data bytes.Buffer
	made := map[string][chunks]map[string]string{"": {}}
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
	var size [chunks]int
	for _, loc := range locs {
		if a := file("locales", loc).kids["%%ALIAS"]; a != nil {
			fmt.Fprintf(&index, "%s\t=%s\n", loc, a.str)
			continue
		}
		up := ""
		if loc != "root" {
			up = parent(loc)
		}
		m := [chunks]map[string]string{core(loc), money(loc), unitData(loc), names(loc), zoneData(loc), calendars(loc)}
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
	// Languages have plural rules without other data: p/gv=set36 and
	// set36/one=RULE, with _ for a space.
	plurals := map[string]string{}
	pl := file("misc", "plurals")
	for key, k := range pluralKinds {
		for l, set := range pl.kids[k].kids {
			plurals[key+l] = set.str
		}
	}
	for set, n := range pl.kids["rules"].kids {
		for c, r := range n.kids {
			plurals[set+"/"+c] = strings.ReplaceAll(pluralRule(r), " ", "_")
		}
	}
	line("plurals", plurals)
	prefer := map[string]string{}
	for r, n := range sup.kids["calendarPreferenceData"].kids {
		if n.str != "" {
			prefer[r] = n.str
		}
		for i, c := range n.arr {
			if i > 0 {
				prefer[r] += ","
			}
			prefer[r] += c.str
		}
	}
	line("calendars", prefer)
	eras := map[string]string{}
	for k, n := range sup.at("calendarData/japanese/eras").kids {
		if s := n.kids["start"]; s != nil {
			eras[k] = s.arr[0].str + "," + s.arr[1].str + "," + s.arr[2].str
		}
	}
	line("japanese", eras)
	locales(line)
	zones(line)
	metazones(line)
}

// trie is a BytesTrie of ICU (common/bytestrie.cpp), read only to list what
// it has.
type trie []byte

func (t trie) value(p int) (v, next int) {
	b := func(i int) int { return int(t[p+i]) }
	switch l := b(0) >> 1; {
	case l < 0x51:
		return l - 0x10, p + 1
	case l < 0x6c:
		return (l-0x51)<<8 | b(1), p + 2
	case l < 0x7e:
		return (l-0x6c)<<16 | b(1)<<8 | b(2), p + 3
	case l == 0x7e:
		return b(1)<<16 | b(2)<<8 | b(3), p + 4
	}
	return b(1)<<24 | b(2)<<16 | b(3)<<8 | b(4), p + 5
}

func (t trie) delta(p int) (v, next int) {
	b := func(i int) int { return int(t[p+i]) }
	switch l := b(0); {
	case l < 0xc0:
		return l, p + 1
	case l < 0xf0:
		return (l-0xc0)<<8 | b(1), p + 2
	case l < 0xfe:
		return (l-0xf0)<<16 | b(1)<<8 | b(2), p + 3
	case l == 0xfe:
		return b(1)<<16 | b(2)<<8 | b(3), p + 4
	}
	return b(1)<<24 | b(2)<<16 | b(3)<<8 | b(4), p + 5
}

// walk calls f for each key that has a value.
func (t trie) walk(p int, key string, f func(key string, v int)) {
	n := int(t[p])
	switch {
	case n >= 0x20:
		v, next := t.value(p)
		f(key, v)
		if n&1 == 0 {
			t.walk(next, key, f)
		}
	case n >= 0x10:
		n -= 0xf
		t.walk(p+1+n, key+string(t[p+1:p+1+n]), f)
	default:
		p++
		if n == 0 {
			n = int(t[p])
			p++
		}
		t.branch(p, n+1, key, f)
	}
}

func (t trie) branch(p, n int, key string, f func(key string, v int)) {
	for n > 5 {
		d, next := t.delta(p + 1)
		t.branch(next+d, n>>1, key, f)
		n -= n >> 1
		p = next
	}
	for ; n > 1; n-- {
		v, next := t.value(p + 1)
		if k := key + string(t[p:p+1]); t[p+1]&1 != 0 {
			f(k, v)
		} else {
			t.walk(next+v, k, f)
		}
		p = next
	}
	t.walk(p+1, key+string(t[p:p+1]), f)
}

// locales writes the aliases of language tags and the likely subtags.
func locales(line func(string, map[string]string)) {
	al := file("misc", "metadata").kids["alias"]
	for _, k := range []string{"language", "script", "territory", "variant", "subdivision"} {
		m := map[string]string{}
		for from, n := range al.kids[k].kids {
			m[from] = strings.ReplaceAll(n.kids["replacement"].str, " ", ",")
		}
		line("alias-"+k, m)
	}
	b, err := os.ReadFile(filepath.Join(*icu, "source/common/unicode/uscript.h"))
	if err != nil {
		log.Fatal(err)
	}
	scripts := map[int]string{}
	for _, m := range regexp.MustCompile(`USCRIPT_\w+\s*=\s*(\d+),\s*/\*\s*(\w{4})\s*\*/`).FindAllStringSubmatch(string(b), -1) {
		n, _ := strconv.Atoi(m[1])
		scripts[n] = m[2]
	}
	l := file("misc", "langInfo").kids["likely"]
	var lsr []string
	for _, x := range l.kids["lsrnum"].arr {
		n, _ := strconv.Atoi(x.str)
		if n < 2 { // none, and "the script does not matter"
			lsr = append(lsr, x.str)
			continue
		}
		c := n & 0xffffff
		lang, reg := c%(27*27*27), c/(27*27*27)%(27*27)
		s := string(rune('a'+lang%27-1)) + string(rune('a'+lang/27%27-1))
		if lang >= 27*27 {
			s += string(rune('a' + lang/(27*27) - 1))
		}
		r := ""
		if reg < 27 {
			r = l.kids["m49"].arr[reg].str
		} else {
			r = string(rune('A'+reg%27-1)) + string(rune('A'+reg/27-1))
		}
		sc := scripts[n>>24]
		if sc == "" {
			log.Fatalf("no script %d", n>>24)
		}
		lsr = append(lsr, s+"-"+sc+"-"+r)
	}
	t := l.kids["trie"]
	hex := t.str
	for _, x := range t.arr {
		hex += x.str
	}
	raw := make(trie, len(hex)/2)
	if _, err := fmt.Sscanf(hex, "%x", (*[]byte)(&raw)); err != nil {
		log.Fatal(err)
	}
	m := map[string]string{}
	raw.walk(0, "", func(k string, v int) {
		// The last character of a subtag has its top bit set.
		var p []string
		s := ""
		for _, c := range []byte(k) {
			if s += string(rune(c & 0x7f)); c >= 0x80 || c == '*' {
				p = append(p, s)
				s = ""
			}
		}
		if s != "" {
			log.Fatalf("likely: %q", k)
		}
		m[strings.Join(p, "-")] = lsr[v]
	})
	line("likely", m)
}

// zones writes the names of time zones, each with the one that ICU calls it
// by if that is another.
func zones(line func(string, map[string]string)) {
	t := file("misc", "timezoneTypes")
	m := map[string]string{}
	for k := range t.at("typeMap/timezone").kids {
		if k != "Etc:Unknown" {
			m[strings.ReplaceAll(k, ":", "/")] = ""
		}
	}
	for k, n := range t.at("typeAlias/timezone").kids {
		if k = strings.ReplaceAll(k, ":", "/"); k != "US/Pacific-New" && k != "Canada/East-Saskatchewan" {
			m[k] = n.str
		}
	}
	line("zones", m)
	types(line)
}

// types writes the canonical names of the types of Unicode extension keywords,
// by KEY:NAME, where they differ from the name.
func types(line func(string, map[string]string)) {
	t, z := file("misc", "keyTypeData"), file("misc", "timezoneTypes")
	m := map[string]string{}
	put := func(key, name, to string) {
		if name = strings.ToLower(name); to != "" && name != to && !strings.ContainsAny(name, ":/+") {
			m[key+":"+name] = to
		}
	}
	bcp := t.at("keyMap").kids
	id := func(k string) string {
		if n := bcp[k]; n != nil && n.str != "" {
			return n.str
		}
		return k
	}
	for k, n := range t.at("typeMap").kids {
		for name, to := range n.kids {
			put(id(k), name, to.str)
		}
	}
	zone := z.at("typeMap/timezone").kids
	for name, to := range zone {
		put("tz", name, to.str)
	}
	for name, to := range z.at("typeAlias/timezone").kids {
		if n := zone[strings.ReplaceAll(to.str, "/", ":")]; n != nil {
			put("tz", name, n.str)
		}
	}
	for name, to := range z.at("bcpTypeAlias/tz").kids {
		put("tz", name, to.str)
	}
	for k, n := range t.at("bcpTypeAlias").kids {
		for name, to := range n.kids {
			put(k, name, to.str)
		}
	}
	line("types", m)
}
