package regexp

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

//go:generate go run ./gen DIR

//go:embed unicode.dat
var unicodeData string

type propTables struct {
	once    sync.Once
	binary  map[string]string // name or alias to encoded ranges
	scripts map[string]string // Script_Extensions, encoded
	scLong  map[string]string // name or alias to Go's script name
	gc      map[string]string // name or alias to the short name
	strs    map[string]string // properties of strings
}

var props propTables

func (t *propTables) load() {
	t.once.Do(func() {
		t.binary, t.scripts, t.scLong = map[string]string{}, map[string]string{}, map[string]string{}
		t.gc, t.strs = map[string]string{}, map[string]string{}
		for _, line := range strings.Split(unicodeData, "\n") {
			p := strings.Split(line, "\t")
			switch p[0] {
			case "P":
				t.binary[p[1]], t.binary[p[2]] = p[3], p[3]
				if p[1] == "WSpace" {
					t.binary["space"] = p[3]
				}
			case "G":
				for _, n := range p[1:] {
					t.gc[n] = p[1]
				}
			case "S":
				l := strings.Fields(p[1])
				for _, n := range l {
					t.scripts[n], t.scLong[n] = p[2], l[1]
				}
			case "E":
				t.strs[p[1]] = p[2]
			}
		}
	})
}

func decodeRanges(s string) *Set {
	var r []rune
	last := int64(0)
	for _, f := range strings.Fields(s) {
		a, b, _ := strings.Cut(f, ",")
		lo, _ := strconv.ParseInt(a, 36, 32)
		n := int64(0)
		if b != "" {
			n, _ = strconv.ParseInt(b, 36, 32)
		}
		lo += last
		last = lo + n
		r = append(r, rune(lo), rune(last))
	}
	return newSet(r...)
}

func fromTable(t *unicode.RangeTable) *Set {
	var r []rune
	add := func(lo, hi, stride rune) {
		if stride == 1 {
			r = append(r, lo, hi)
			return
		}
		for c := lo; c <= hi; c += stride {
			r = append(r, c, c)
		}
	}
	for _, x := range t.R16 {
		add(rune(x.Lo), rune(x.Hi), rune(x.Stride))
	}
	for _, x := range t.R32 {
		add(rune(x.Lo), rune(x.Hi), rune(x.Stride))
	}
	return newSet(r...)
}

func category(name string) *Set {
	switch name {
	case "LC":
		return union(fromTable(unicode.Lu), fromTable(unicode.Ll), fromTable(unicode.Lt))
	case "Cn":
		return category("C").with(unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, false)
	case "C":
		var l []*Set
		for _, n := range []string{"L", "M", "N", "P", "S", "Z"} {
			l = append(l, fromTable(unicode.Categories[n]))
		}
		return union(l...).invert()
	}
	return fromTable(unicode.Categories[name])
}

// with adds the tables to s, or removes them.
func (s *Set) with(a, b, c, d *unicode.RangeTable, add bool) *Set {
	t := union(fromTable(a), fromTable(b), fromTable(c), fromTable(d))
	if add {
		return union(s, t)
	}
	return intersect(s, t.invert())
}

var (
	propMu    sync.Mutex
	propCache = map[string]*Set{}
)

// property returns the set of \p{name} or \p{name=val}, or nil.
func property(name, val string, hasVal bool) *Set {
	props.load()
	key := name + "=" + val
	propMu.Lock()
	defer propMu.Unlock()
	if s := propCache[key]; s != nil {
		return s
	}
	s := lookupProperty(name, val, hasVal)
	if s != nil {
		propCache[key] = s
	}
	return s
}

func lookupProperty(name, val string, hasVal bool) *Set {
	if hasVal {
		switch name {
		case "General_Category", "gc":
			if g := props.gc[val]; g != "" {
				return category(g)
			}
		case "Script", "sc":
			if n := props.scLong[val]; n != "" {
				if t := unicode.Scripts[n]; t != nil {
					return fromTable(t)
				}
			}
			if val == "Unknown" || val == "Zzzz" {
				return unknownScript()
			}
		case "Script_Extensions", "scx":
			if val == "Unknown" || val == "Zzzz" {
				return unknownScript()
			}
			if d, ok := props.scripts[val]; ok {
				return decodeRanges(d)
			}
		}
		return nil
	}
	if g := props.gc[name]; g != "" {
		return category(g)
	}
	switch name {
	case "Any":
		return setAll
	case "ASCII":
		return newSet(0, 127)
	case "Assigned":
		return category("Cn").invert()
	}
	if d, ok := props.binary[name]; ok {
		return decodeRanges(d)
	}
	return nil
}

// unknownScript has the code points without a script. They have no
// Script_Extensions either.
func unknownScript() *Set {
	var l []*Set
	for _, t := range unicode.Scripts {
		l = append(l, fromTable(t))
	}
	return union(l...).invert()
}

// stringProperty returns the members of a property of strings.
func stringProperty(name string) ([]string, bool) {
	props.load()
	if name == "RGI_Emoji" {
		var l []string
		for _, s := range props.strs {
			l = append(l, strings.Fields(s)...)
		}
		return l, true
	}
	s, ok := props.strs[name]
	return strings.Fields(s), ok
}
