package collate

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// types are the names of collations in language tags, where they differ.
var types = map[string]string{"phonebk": "phonebook", "trad": "traditional", "dict": "dictionary", "gb2312": "gb2312han"}

// Types returns the collations that locale (en, zh_Hant_TW) can be asked for
// in a language tag.
func Types(locale string) []string {
	t := load()
	var l []string
	for _, loc := range t.chain(locale) {
		for k := range t.rules {
			if typ, ok := strings.CutPrefix(k, loc+"/"); ok && public(typ) {
				l = append(l, tagName(typ))
			}
		}
	}
	slices.Sort(l)
	return slices.Compact(l)
}

// AllTypes returns the collations that any locale has.
func AllTypes() []string {
	var l []string
	for k := range load().rules {
		if _, typ, _ := strings.Cut(k, "/"); public(typ) {
			l = append(l, tagName(typ))
		}
	}
	slices.Sort(l)
	return slices.Compact(l)
}

func public(typ string) bool {
	switch typ {
	case "alias", "parent", "default", "standard", "search":
		return false
	}
	return !strings.HasPrefix(typ, "private-")
}

func tagName(typ string) string {
	for k, v := range types {
		if v == typ {
			return k
		}
	}
	return typ
}

// chain is locale and what it falls back to, root last.
func (t *tables) chain(locale string) []string {
	var l []string
	for loc := locale; loc != "" && loc != "root"; {
		if a := t.rules[loc+"/alias"]; a != "" {
			loc = a
			continue
		}
		l = append(l, loc)
		if p := t.rules[loc+"/parent"]; p != "" {
			loc = p
			continue
		}
		i := strings.LastIndexByte(loc, '_')
		loc = loc[:max(i, 0)]
	}
	return append(l, "root")
}

// find returns the name in rules of a collation of locale. An empty typ is
// the usual one.
func (t *tables) find(locale, typ string) string {
	if n := types[typ]; n != "" {
		typ = n
	}
	c := t.chain(locale)
	if typ == "" {
		typ = "standard"
		for _, loc := range c {
			if d := t.rules[loc+"/default"]; d != "" {
				typ = d
				break
			}
		}
	}
	for _, loc := range c {
		if _, ok := t.rules[loc+"/"+typ]; ok {
			return loc + "/" + typ
		}
	}
	return "root/standard"
}

var (
	ordersMu sync.Mutex
	orders   = map[string]*Order{}
)

// For returns an order of locale, which is written as ICU does (zh_Hant_TW).
// typ is a collation as in a language tag, "search", or empty.
func For(locale, typ string) *Order {
	t := load()
	name := t.find(locale, typ)
	ordersMu.Lock()
	defer ordersMu.Unlock()
	if o := orders[name]; o != nil {
		return o
	}
	o, err := t.build(name)
	if err != nil {
		panic(fmt.Sprintf("collate: %s: %v", name, err)) // the rules are ours
	}
	orders[name] = o
	return o
}

// A node is an element of the order that rules make: one of the root
// collation or, if tailored, a new one after the node before it, from which it
// differs at its level.
type node struct {
	next, prev *node
	head       *node // the first of the list
	level      int
	weight     uint32 // of the root collation, at its level
	tailored   bool
	ce         CE // set in the end
}

// ref is a collation element whose weights may not be known yet.
type ref struct {
	n  *node
	ce CE
}

type builder struct {
	*Order
	t     *tables
	lists map[uint32]*node // by primary weight of the root collation
	keys  []pending
	index map[[2]string]int // of keys, by key and prefix

	ces   []ref // of the last string
	reset string
}

type pending struct {
	key, prefix string
	ces         []ref
}

const beforeWeight = 0x0400 // less than any

func (t *tables) build(name string) (*Order, error) {
	b := &builder{Order: &Order{root: t}, t: t, lists: map[uint32]*node{}, index: map[[2]string]int{}}
	b.suppress = map[rune]bool{}
	if err := b.rules(t.rules[name]); err != nil {
		return nil, err
	}
	b.weigh()
	o := b.Order
	o.single, o.more = map[rune][]CE{}, map[rune][]mapping{}
	contracts := map[rune]bool{}
	for _, k := range b.keys {
		if k.key == "" {
			continue
		}
		ces := make([]CE, len(k.ces))
		for i, r := range k.ces {
			ces[i] = r.ce
			if r.n != nil {
				ces[i].P, ces[i].S, ces[i].T = r.n.ce.P, r.n.ce.S, r.n.ce.T
			}
		}
		r, n := utf8.DecodeRuneInString(k.key)
		if k.prefix == "" && n == len(k.key) {
			o.single[r] = ces
			continue
		}
		contracts[r] = true
		o.more[r] = append(o.more[r], mapping{k.key, k.prefix, ces})
	}
	for r, l := range o.more {
		// What the root collation has for r goes on working.
		if !o.suppress[r] {
			for _, m := range t.more[r] {
				if !slices.ContainsFunc(l, func(x mapping) bool { return x.key == m.key && x.prefix == m.prefix }) {
					ces := make([]CE, len(m.ces))
					for i, c := range m.ces {
						ces[i] = c.ce()
					}
					l = append(l, mapping{m.key, m.prefix, ces})
				}
			}
		}
		slices.SortStableFunc(l, func(a, b mapping) int {
			if d := len(b.prefix) - len(a.prefix); d != 0 {
				return d
			}
			return len(b.key) - len(a.key)
		})
		o.more[r] = l
	}
	for c := range rune(128) {
		if o.more[c] == nil && (t.more[c] == nil || o.suppress[c]) {
			if l, ok := o.single[c]; ok {
				o.ascii[c] = l
			} else {
				o.ascii[c] = t.single(c, []CE{})
			}
		}
	}
	return o, nil
}

// --- The rules ---

// scan reads one string of the rules at s: up to white space or syntax.
func scan(s string) (string, string) {
	var b strings.Builder
	for s != "" {
		r, n := utf8.DecodeRuneInString(s)
		switch {
		case r == '\\' && len(s) > 1:
			_, m := utf8.DecodeRuneInString(s[1:])
			b.WriteString(s[1 : 1+m])
			s = s[1+m:]
			continue
		case r == '\'':
			if strings.HasPrefix(s, "''") {
				b.WriteByte('\'')
				s = s[2:]
				continue
			}
			s = s[1:]
			for s != "" && s[0] != '\'' {
				b.WriteByte(s[0])
				s = s[1:]
			}
			if s != "" {
				s = s[1:]
			}
			continue
		case r == 0x20 || r >= 9 && r <= 13 || r == 0x85 || r == 0x200e || r == 0x200f || r == 0x2028 || r == 0x2029:
			t := strings.TrimLeft(s, " \t\r\n")
			if t == "" || r < utf8.RuneSelf && strings.IndexByte("&<=[/|#!@", t[0]) >= 0 {
				return b.String(), t
			}
			s = s[max(n, len(s)-len(t)):]
			continue
		case r < 127 && r > 32 && !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-':
			return b.String(), s
		}
		b.WriteString(s[:n])
		s = s[n:]
	}
	return b.String(), ""
}

func (b *builder) rules(s string) error {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		if s == "" {
			return nil
		}
		switch s[0] {
		case '#':
			_, s, _ = strings.Cut(s, "\n")
		case '[':
			body, rest, err := bracket(s)
			if err != nil {
				return err
			}
			s = rest
			if err := b.setting(body); err != nil {
				return err
			}
		case '&':
			s = strings.TrimLeft(s[1:], " ")
			before := 0
			if strings.HasPrefix(s, "[before ") {
				before = int(s[8] - '0')
				s = strings.TrimLeft(s[10:], " ")
			}
			if strings.HasPrefix(s, "[") {
				body, rest, err := bracket(s)
				if err != nil {
					return err
				}
				s = rest
				c, ok := positions[body]
				if !ok {
					return fmt.Errorf("position [%s]", body)
				}
				b.ces = []ref{{ce: c.ce()}}
			} else {
				var str string
				str, s = scan(s)
				if str == "" {
					return fmt.Errorf("no string after &: %.40q", s)
				}
				b.ces = b.lookup(norm.NFD.String(str))
			}
			if before > 0 {
				if err := b.before(before - 1); err != nil {
					return err
				}
			}
		case '<', '=':
			level := 3
			if s[0] == '<' {
				level = 0
				for s = s[1:]; strings.HasPrefix(s, "<"); s = s[1:] {
					level++
				}
			} else {
				s = s[1:]
			}
			if strings.HasPrefix(s, "*") {
				var list string
				list, s = scan(strings.TrimLeft(s[1:], " "))
				var last rune
				for i, r := range list {
					if r == '-' && i > 0 && i+1 < len(list) {
						to, _ := utf8.DecodeRuneInString(list[i+1:])
						for last++; last < to; last++ {
							b.relation(level, "", string(last), "")
						}
						continue
					}
					b.relation(level, "", string(r), "")
					last = r
				}
				continue
			}
			var str, prefix, ext string
			str, s = scan(strings.TrimLeft(s, " "))
			if strings.HasPrefix(s, "|") {
				prefix = str
				str, s = scan(strings.TrimLeft(s[1:], " "))
			}
			if strings.HasPrefix(s, "/") {
				ext, s = scan(strings.TrimLeft(s[1:], " "))
			}
			if str == "" {
				return fmt.Errorf("no string at %.40q", s)
			}
			b.relation(level, prefix, str, ext)
		default:
			return fmt.Errorf("syntax: %.40q", s)
		}
	}
}

// bracket cuts [...] off s; a set may be inside.
func bracket(s string) (body, rest string, err error) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return strings.Join(strings.Fields(s[1:i]), " "), s[i+1:], nil
			}
		}
	}
	return "", "", fmt.Errorf("no ]: %.40q", s)
}

func (b *builder) setting(s string) error {
	name, arg, _ := strings.Cut(s, " ")
	switch name {
	case "import":
		loc, typ, _ := strings.Cut(arg, "-u-co-")
		loc = strings.ReplaceAll(loc, "-", "_")
		if loc == "und" {
			loc = "root"
		}
		if typ == "" {
			typ = "standard"
		}
		if n := types[typ]; n != "" {
			typ = n
		}
		for _, l := range b.t.chain(loc) {
			if r, ok := b.t.rules[l+"/"+typ]; ok {
				return b.rules(r)
			}
		}
		return fmt.Errorf("import %s", arg)
	case "caseFirst":
		b.CaseFirst = map[string]byte{"upper": 'u', "lower": 'l'}[arg]
	case "alternate":
		b.Shifted = arg == "shifted"
	case "backwards":
		b.backwards = true
	case "reorder":
		b.reorder(strings.Fields(arg))
	case "suppressContractions":
		var last rune
		list := []rune(strings.Trim(arg, "[]"))
		for i, r := range list {
			if r == '-' && i > 0 && i+1 < len(list) {
				for last++; last < list[i+1]; last++ {
					b.suppress[last] = true
				}
				continue
			}
			b.suppress[r] = true
			last = r
		}
		for i := range b.keys {
			r, n := utf8.DecodeRuneInString(b.keys[i].key)
			if k := &b.keys[i]; b.suppress[r] && (n < len(k.key) || k.prefix != "") {
				delete(b.index, [2]string{k.key, k.prefix})
				k.key = ""
			}
		}
	case "normalization", "optimize", "strength", "hiraganaQ":
	default:
		return fmt.Errorf("setting [%s]", s)
	}
	return nil
}

// reorder puts scripts in another order: those named first, after the white
// space, punctuation, symbols and digits, and the rest where others is.
func (b *builder) reorder(names []string) {
	special := map[string]string{"space": "SPACE", "punct": "PUNCTUATION", "symbol": "SYMBOL", "currency": "CURRENCY", "digit": "DIGIT"}
	var order []string
	for _, n := range []string{"space", "punct", "symbol", "currency", "digit"} {
		if !slices.Contains(names, n) {
			order = append(order, special[n])
		}
	}
	for _, n := range names {
		if s := special[n]; s != "" {
			n = s
		}
		order = append(order, n)
	}
	others := slices.IndexFunc(order, func(s string) bool { return s == "others" || s == "Zzzz" })
	b.ranks = make([]uint8, len(b.t.groups))
	at := uint8(1)
	put := func(name string) {
		for i, g := range b.t.groups {
			if g.name == name && b.ranks[i] == 0 {
				b.ranks[i] = at
				at++
			}
		}
	}
	rest := func() {
		for i, g := range b.t.groups {
			if b.ranks[i] == 0 && (others < 0 || !slices.Contains(order[others+1:], g.name)) {
				b.ranks[i] = at
				at++
			}
		}
	}
	for i, n := range order {
		if i == others {
			rest()
			continue
		}
		put(n)
	}
	rest()
}

// positions are the places that rules can name.
var positions = map[string]rootCE{
	"first tertiary ignorable": {}, "last tertiary ignorable": {},
	"first secondary ignorable": {0, 0, 0x3D02}, "last secondary ignorable": {0, 0, 0x3D02},
	"first primary ignorable": {0, 0x8200, 0x0500}, "last primary ignorable": {0, 0xFBB6, 0x0500},
	"first variable": {0x03040000, 0x0500, 0x0500}, "last variable": {0x0B8E6400, 0x0500, 0x0500},
	"first regular": {0x0C040000, 0x0500, 0x0500}, "last regular": {lastRoot, 0x0500, 0x0500},
	"first implicit": {hanFirst, 0x0500, 0x0500}, "first trailing": {0xEFFD0000, 0x0500, 0x0500},
}

// lookup returns the elements that s, which is decomposed, has by now.
func (b *builder) lookup(s string) []ref {
	var out []ref
	var ces []CE
	for i := 0; i < len(s); {
		best := -1
	search:
		for start := range i + 1 {
			for end := len(s); end > i; end-- {
				if k, ok := b.index[[2]string{s[i:end], s[start:i]}]; ok {
					best = k
					break search
				}
			}
		}
		if best >= 0 {
			out = append(out, b.keys[best].ces...)
			i += len(b.keys[best].key)
			continue
		}
		var used []int
		plain := Order{root: b.t}
		plain.suppress = b.suppress
		ces, i = plain.element(s, i, &used, ces[:0])
		for _, c := range ces {
			out = append(out, ref{ce: c})
		}
	}
	return out
}

// strengthOf is the strongest level at which r counts.
func strengthOf(r ref) int {
	if r.n != nil {
		return r.n.strength()
	}
	switch {
	case r.ce.P != 0:
		return 0
	case r.ce.S != 0:
		return 1
	case r.ce.T != 0:
		return 2
	}
	return 3
}

func (n *node) strength() int {
	if n.head != nil && n.head.weight != 0 {
		return 0
	}
	s := 3
	for ; n.prev != nil; n = n.prev {
		s = min(s, n.level)
	}
	return s
}

// relation gives str a place after the string before, from which it differs
// at level; at level 3 it is the same.
func (b *builder) relation(level int, prefix, str, ext string) {
	str, prefix = norm.NFD.String(str), norm.NFD.String(prefix)
	if level < 3 {
		// The new element comes in place of the last that counts at level.
		n := len(b.ces)
		for n > 0 && strengthOf(b.ces[n-1]) > level {
			n--
		}
		var at *node
		if n == 0 {
			b.ces, n = []ref{{}}, 1
			at = b.list(0)
		} else {
			b.ces = slices.Clone(b.ces[:n])
			at = b.nodeOf(b.ces[n-1])
		}
		for at.next != nil && at.next.level > level {
			at = at.next
		}
		b.ces[n-1] = ref{n: at.insert(&node{level: level, tailored: true})}
	}
	ces := slices.Clone(b.ces)
	b.cases(str, ces)
	if level < 3 {
		b.ces = slices.Clone(ces)
	}
	if ext != "" {
		ces = append(ces, b.lookup(norm.NFD.String(ext))...)
	}
	k := [2]string{str, prefix}
	if i, ok := b.index[k]; ok {
		b.keys[i].ces = ces
		return
	}
	b.index[k] = len(b.keys)
	b.keys = append(b.keys, pending{str, prefix, ces})
}

// cases takes the case of the elements from the characters of str.
func (b *builder) cases(str string, ces []ref) {
	var have []uint8
	plain := Order{root: b.t}
	plain.suppress = map[rune]bool{}
	for _, r := range str {
		for _, c := range plain.root.single(r, nil) {
			if c.P != 0 {
				have = append(have, c.C)
			}
		}
	}
	n := 0
	for _, c := range ces {
		if strengthOf(c) == 0 {
			n++
		}
	}
	for i := range ces {
		if strengthOf(ces[i]) != 0 || len(have) == 0 {
			ces[i].ce.C = 0
			continue
		}
		c := have[0]
		if n--; n == 0 {
			for _, x := range have[1:] {
				if x != c {
					c = 1
				}
			}
		} else {
			have = have[1:]
		}
		ces[i].ce.C = c
	}
}

func (n *node) insert(m *node) *node {
	m.next, m.prev, m.head = n.next, n, n.head
	if n.next != nil {
		n.next.prev = m
	}
	n.next = m
	return m
}

func (b *builder) list(p uint32) *node {
	l := b.lists[p]
	if l == nil {
		l = &node{weight: p}
		l.head = l
		b.lists[p] = l
	}
	return l
}

// nodeOf returns the node of an element, which is made if need be.
func (b *builder) nodeOf(r ref) *node {
	if r.n != nil {
		at := r.n
		for l := at.level + 1; l <= 2; l++ {
			at = at.weak(l, common>>16)
		}
		return at
	}
	at := b.list(uint32(r.ce.P >> 24))
	s, t := r.ce.S>>16, r.ce.T>>16
	if r.ce.P != 0 || s != 0 {
		at = at.weak(1, s)
	}
	if r.ce.P != 0 || s != 0 || t != 0 {
		at = at.weak(2, t)
	}
	return at
}

// weak returns the node after n, and before the next at a stronger level, with
// a weight of the root collation.
func (n *node) weak(level int, w uint32) *node {
	if w == common>>16 {
		// n itself, unless something was put before it.
		if x := n.next; x == nil || x.level != level || x.tailored || x.weight != beforeWeight {
			return n
		}
	}
	at := n
	for x := n.next; x != nil && x.level >= level; x = x.next {
		if x.level == level && !x.tailored {
			if x.weight == w {
				return x
			}
			if x.weight > w {
				break
			}
		}
		at = x
	}
	return at.insert(&node{level: level, weight: w})
}

// before moves the place to just before the last element, at level.
func (b *builder) before(level int) error {
	n := len(b.ces)
	for n > 0 && strengthOf(b.ces[n-1]) > level {
		n--
	}
	if n == 0 {
		return fmt.Errorf("[before %d] of something ignorable", level+1)
	}
	b.ces = slices.Clone(b.ces[:n])
	last := b.ces[n-1]
	at := b.nodeOf(last)
	for at.level > level {
		at = at.prev
	}
	switch {
	case at.tailored && at.level == level:
		b.ces[n-1] = ref{n: at.prev, ce: last.ce}
	case level == 0:
		prims := b.t.primaries()
		p := at.weight
		if p >= hanFirst {
			p -= 1 << 8
		} else {
			i := sort.Search(len(prims), func(i int) bool { return prims[i] >= p })
			if i == 0 {
				return fmt.Errorf("[before 1] of the first")
			}
			p = prims[i-1]
		}
		at = b.list(p)
		for at.next != nil {
			at = at.next
		}
		b.ces[n-1] = ref{n: at, ce: last.ce}
	case at.level == level && at.weight != common>>16:
		// The weight of the root collation before it.
		w := b.t.weightBefore(last.ce, level)
		head := at.prev
		for head.level >= level {
			head = head.prev
		}
		head.weak(level, w)
		b.ces[n-1] = ref{n: at.prev, ce: last.ce}
	case at.level == level && level > 0: // something was put before it already
		b.ces[n-1] = ref{n: at.prev, ce: last.ce}
	default:
		x := at.next
		if x == nil || x.level != level || x.tailored || x.weight != beforeWeight {
			x = at.insert(&node{level: level, weight: beforeWeight})
			x.insert(&node{level: level, weight: common >> 16})
		}
		for x.next.level > level || x.next.tailored {
			x = x.next
		}
		b.ces[n-1] = ref{n: x, ce: last.ce}
	}
	return nil
}

// primaries are the primary weights of the root collation.
func (t *tables) primaries() []uint32 {
	t.order.Do(func() {
		for _, c := range t.pool {
			if c.p != 0 {
				t.prims = append(t.prims, c.p)
			}
		}
		slices.Sort(t.prims)
		t.prims = slices.Clip(slices.Compact(t.prims))
	})
	return t.prims
}

// weightBefore is the last weight of the root collation before that of c at
// level, among the elements that are the same at the levels above.
func (t *tables) weightBefore(c CE, level int) uint32 {
	best := uint32(beforeWeight)
	switch {
	case c.P != 0:
		best = common >> 16
	case level == 1:
		best = 0x8000 // more than any accent on a letter in the root collation
	case c.S == 0:
		best = 0x3C00
	}
	for _, x := range t.pool {
		if uint64(x.p) != c.P>>24 {
			continue
		}
		w, max := uint32(x.s), c.S>>16
		if level == 2 {
			if uint32(x.s) != c.S>>16 {
				continue
			}
			w, max = uint32(x.t&0x3fff), c.T>>16
		}
		if w < max && w > best {
			best = w
		}
	}
	return best
}

// weigh gives every new node its weights, between those of its neighbors.
func (b *builder) weigh() {
	for p, n := range b.lists {
		c := CE{P: uint64(p) << 24}
		if p != 0 {
			c.S, c.T = common, common
		}
		for ; n != nil; n = n.next {
			if n.prev != nil {
				switch {
				case n.level == 0:
					c.P++
					c.S, c.T = common, common
				case n.level == 1 && n.tailored:
					c.S++
					c.T = common
				case n.level == 1:
					c.S, c.T = n.weight<<16, common
				case n.tailored:
					c.T++
				default:
					c.T = n.weight << 16
				}
			}
			n.ce = c
		}
	}
}
