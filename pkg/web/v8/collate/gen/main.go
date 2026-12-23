// Command gen packs ICU's root collation and the rules of the languages that
// Chromium has into data.bin of package collate:
//
//	go run ./pkg/web/v8/collate/gen -icu <third_party/icu>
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
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// scripts are those that rules name in [reorder].
var scripts = map[string]*unicode.RangeTable{
	"Latn": unicode.Latin, "Grek": unicode.Greek, "Cyrl": unicode.Cyrillic, "Geor": unicode.Georgian, "Armn": unicode.Armenian,
	"Hebr": unicode.Hebrew, "Arab": unicode.Arabic, "Ethi": unicode.Ethiopic, "Deva": unicode.Devanagari, "Beng": unicode.Bengali,
	"Guru": unicode.Gurmukhi, "Gujr": unicode.Gujarati, "Orya": unicode.Oriya, "Taml": unicode.Tamil, "Telu": unicode.Telugu,
	"Knda": unicode.Kannada, "Mlym": unicode.Malayalam, "Sinh": unicode.Sinhala, "Thai": unicode.Thai, "Laoo": unicode.Lao,
	"Tibt": unicode.Tibetan, "Mymr": unicode.Myanmar, "Khmr": unicode.Khmer, "Mong": unicode.Mongolian, "Cher": unicode.Cherokee,
	"Hang": unicode.Hangul, "Kana": unicode.Hiragana, "Bopo": unicode.Bopomofo, "Hani": unicode.Han, "Syrc": unicode.Syriac,
	"Thaa": unicode.Thaana, "Nkoo": unicode.Nko, "Tfng": unicode.Tifinagh, "Copt": unicode.Coptic, "Adlm": unicode.Adlam,
}

type ce struct {
	p    uint64
	s, t uint64
}

type mapping struct {
	prefix, key []rune
	ces         []ce
}

type writer struct{ bytes.Buffer }

func (w *writer) num(v uint64)  { w.Write(binary.AppendUvarint(nil, v)) }
func (w *writer) delta(v int64) { w.Write(binary.AppendVarint(nil, v)) }
func (w *writer) str(s string)  { w.num(uint64(len(s))); w.WriteString(s) }

func runes(s string) (l []rune) {
	for _, f := range strings.Fields(s) {
		n, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			log.Fatal(err)
		}
		l = append(l, rune(n))
	}
	return l
}

// weight reads bytes in hex into the top of a number of n bytes.
func weight(s string, n int) (v uint64) {
	f := strings.Fields(s)
	for i := range n {
		v <<= 8
		if i < len(f) {
			b, err := strconv.ParseUint(f[i], 16, 8)
			if err != nil {
				log.Fatal(err)
			}
			v |= b
		}
	}
	return v
}

func main() {
	icu := flag.String("icu", "", "third_party/icu")
	out := flag.String("o", "pkg/web/v8/collate/data.bin", "output")
	flag.Parse()
	var w writer
	root(&w, filepath.Join(*icu, "source/data/unidata/FractionalUCA.txt"))
	rules(&w, *icu)
	var z bytes.Buffer
	f, _ := flate.NewWriter(&z, flate.BestCompression)
	f.Write(w.Bytes())
	f.Close()
	if err := os.WriteFile(*out, z.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println(w.Len(), "bytes, packed", z.Len())
}

func root(w *writer, file string) {
	b, err := os.ReadFile(file)
	if err != nil {
		log.Fatal(err)
	}
	type group struct {
		name  string
		first uint64
	}
	var groups []group
	var han []uint64
	var maps []mapping
	ceRE := regexp.MustCompile(`\[([^\]]*)\]`)
	for line := range strings.Lines(string(b)) {
		line, comment, _ := strings.Cut(strings.TrimSpace(line), "#")
		if r, ok := strings.CutPrefix(line, "[Unified_Ideograph "); ok {
			for _, f := range strings.Fields(strings.Trim(r, "] ")) {
				a, z, two := strings.Cut(f, "..")
				if !two {
					z = a
				}
				han = append(han, uint64(runes(a)[0]), uint64(runes(z)[0]))
			}
		}
		key, val, ok := strings.Cut(line, ";")
		if !ok || strings.HasPrefix(line, "[") {
			continue
		}
		m := mapping{}
		pre, k, has := strings.Cut(key, "|")
		if !has {
			pre, k = "", key
		}
		m.prefix, m.key = runes(pre), runes(k)
		for _, c := range ceRE.FindAllStringSubmatch(val, -1) {
			f := strings.Split(c[1], ",")
			if u, ok := strings.CutPrefix(f[0], "U+"); ok { // the place of a Han character
				at, r := uint64(0), uint64(runes(u)[0])
				for i := 0; r > han[i+1]; i += 2 {
					at += han[i+1] - han[i] + 1
				}
				for i := 0; i < len(han); i += 2 {
					if r >= han[i] && r <= han[i+1] {
						at += r - han[i]
					}
				}
				x := ce{0x81030000 + at<<8, 0x0500, 0x0500}
				if len(f) > 1 {
					x.t = weight(f[len(f)-1], 2)
				}
				if len(f) > 2 {
					x.s = weight(f[1], 2)
				}
				m.ces = append(m.ces, x)
				continue
			}
			if len(f) != 3 {
				log.Fatal(line)
			}
			m.ces = append(m.ces, ce{weight(f[0], 4), weight(f[1], 2), weight(f[2], 2)})
		}
		if m.key[0] == 0xFDD1 || m.key[0] == 0xFDD0 {
			if !strings.Contains(comment, "first primary") {
				continue
			}
			name, _, _ := strings.Cut(strings.TrimSpace(comment), " first primary")
			for code, t := range scripts {
				if m.key[0] == 0xFDD1 && unicode.Is(t, m.key[1]) {
					name = code
				}
			}
			groups = append(groups, group{name, m.ces[0].p})
			maps = append(maps, m) // rules name them
			continue
		}
		if len(m.prefix) == 0 && len(m.key) == 1 && (unicode.Is(unicode.Unified_Ideograph, m.key[0])) {
			continue
		}
		s := string(m.key)
		if len(m.ces) == 0 {
			continue
		}
		if norm.NFD.String(s) != s { // text is decomposed before it is compared
			continue
		}
		maps = append(maps, m)
	}
	slices.SortStableFunc(maps, func(a, b mapping) int { return slices.Compare(a.key, b.key) })
	slices.SortFunc(groups, func(a, b group) int { return int(int64(a.first) - int64(b.first)) })
	for i := range groups {
		if groups[i].name == "KATAKANA" {
			groups[i].name = "Kana"
		}
	}
	groups = slices.Compact(groups)
	w.num(uint64(len(groups)))
	for _, g := range groups {
		w.str(g.name)
		w.num(g.first)
	}
	w.num(uint64(len(han)))
	for _, h := range han {
		w.num(h)
	}
	w.num(uint64(len(maps)))
	last, lastP := rune(0), int64(0)
	for _, m := range maps {
		w.num(uint64(len(m.key) - 1))
		w.num(uint64(len(m.prefix)))
		w.delta(int64(m.key[0] - last))
		last = m.key[0]
		for _, r := range append(slices.Clone(m.key[1:]), m.prefix...) {
			w.num(uint64(r))
		}
		w.num(uint64(len(m.ces)))
		for _, c := range m.ces {
			w.delta(int64(c.p) - lastP)
			lastP = int64(c.p)
			w.num(c.s)
			w.num(c.t)
		}
	}
	fmt.Println(len(groups), "groups,", len(maps), "mappings")
}

// --- Rules ---

type table struct {
	text string
	kids map[string]*table
}

// parse reads ICU's text format for resources.
func parse(s string) *table {
	var tok []string // strings start with a quote
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case strings.HasPrefix(s[i:], "//"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case strings.HasPrefix(s[i:], "/*"):
			i += strings.Index(s[i:], "*/") + 2
		case c == '{' || c == '}':
			tok = append(tok, string(c))
			i++
		case c == '"':
			j := i + 1
			var b strings.Builder
			for s[j] != '"' {
				if s[j] != '\\' {
					b.WriteByte(s[j])
					j++
					continue
				}
				n := map[byte]int{'u': 4, 'U': 8}[s[j+1]]
				if n == 0 {
					b.WriteString(s[j : j+2]) // for the rule parser
					j += 2
					continue
				}
				v, err := strconv.ParseUint(s[j+2:j+2+n], 16, 32)
				if err != nil {
					log.Fatal(err)
				}
				b.WriteRune(rune(v))
				j += 2 + n
			}
			tok = append(tok, `"`+b.String())
			i = j + 1
		case c <= ' ' || c == ',':
			i++
		case strings.HasPrefix(s[i:], "\ufeff"):
			i += 3
		default:
			j := i
			for j < len(s) && s[j] > ' ' && !strings.ContainsRune(`{}",`, rune(s[j])) {
				j++
			}
			tok = append(tok, s[i:j])
			i = j
		}
	}
	at := 0
	var body func() *table
	body = func() *table {
		t := &table{kids: map[string]*table{}}
		for at < len(tok) && tok[at] != "}" {
			if at+1 < len(tok) && tok[at+1] == "{" {
				name := strings.TrimPrefix(tok[at], `"`)
				at += 2
				t.kids[name] = body()
				at++
				continue
			}
			t.text += strings.TrimPrefix(tok[at], `"`)
			at++
		}
		return t
	}
	return body()
}

func rules(w *writer, icu string) {
	// The languages that Chromium keeps.
	b, err := os.ReadFile(filepath.Join(icu, "filters/common.json"))
	if err != nil {
		log.Fatal(err)
	}
	var clean strings.Builder
	for line := range strings.Lines(string(b)) {
		if !strings.HasPrefix(strings.TrimSpace(line), "//") {
			clean.WriteString(line)
		}
	}
	var filter struct {
		FeatureFilters map[string]json.RawMessage `json:"featureFilters"`
	}
	if err := json.Unmarshal([]byte(clean.String()), &filter); err != nil {
		log.Fatal(err)
	}
	var tree struct {
		UnionOf []struct{ Includelist []string }
	}
	if err := json.Unmarshal(filter.FeatureFilters["coll_tree"], &tree); err != nil {
		log.Fatal(err)
	}
	keep := map[string]bool{}
	for _, u := range tree.UnionOf {
		for _, l := range u.Includelist {
			keep[l] = true
		}
	}
	files, _ := filepath.Glob(filepath.Join(icu, "source/data/coll/*.txt"))
	entries := map[string]string{}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		lang, _, _ := strings.Cut(name, "_")
		if !keep[name] && (!keep[lang] || lang == "en") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		t := parse(string(b)).kids[name]
		if t == nil {
			log.Fatal("no table in ", f)
		}
		if a := t.kids["%%ALIAS"]; a != nil {
			entries[name+"/alias"] = a.text
		}
		if a := t.kids["%%Parent"]; a != nil {
			entries[name+"/parent"] = a.text
		}
		if c := t.kids["collations"]; c != nil {
			for typ, x := range c.kids {
				switch {
				case typ == "default":
					entries[name+"/default"] = x.text
				case name == "zh" && (typ == "unihan" || typ == "big5han" || typ == "gb2312han"):
				case x.kids["Sequence"] != nil:
					entries[name+"/"+typ] = x.kids["Sequence"].text
				default:
					entries[name+"/"+typ] = ""
				}
			}
		}
	}
	names := []string{}
	for n := range entries {
		names = append(names, n)
	}
	slices.Sort(names)
	w.num(uint64(len(names)))
	for _, n := range names {
		w.str(n)
		w.str(entries[n])
	}
	fmt.Println(len(names), "rules")
}
