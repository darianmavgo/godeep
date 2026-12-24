// Package collate orders strings as the languages of the world do: the
// Unicode Collation Algorithm with CLDR's root order and the rules for each
// language that Chromium has (data.bin, made by gen from the ICU sources;
// Unicode License V3, see ../cldr/LICENSE).
package collate

import (
	"bytes"
	"cmp"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"io"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

//go:embed data.bin
var packed []byte

// CE is a collation element: how a character counts at each level. P is the
// weight of the root collation, with 24 bits below for the characters that a
// language puts between, and the place of the script above, if the language
// has the scripts in another order. S and T have 16 such bits. T has no case,
// which is in C.
type CE struct {
	P    uint64
	S, T uint32
	C    uint8 // 0 lower case, 1 mixed, 2 upper
}

const (
	common = 0x0500 << 16 // S and T of a plain letter

	hanFirst  = 0x81030000 // Han characters are in the order of their ranges
	unknown   = 0xE1000000 // and these after them
	digitLead = 0x10000000 // for numbers
	lastRoot  = 0x81020200 // before all Han characters
)

type rootCE struct {
	p    uint32
	s, t uint16
}

func (c rootCE) ce() CE {
	x := CE{P: uint64(c.p) << 24, S: uint32(c.s) << 16, T: uint32(c.t&0x3fff) << 16}
	x.C = uint8(c.t >> 14)
	return x
}

type group struct {
	name  string // the script, or SPACE, PUNCTUATION, SYMBOL, CURRENCY, DIGIT
	first uint32
}

type rootMap struct {
	key, prefix string
	ces         []rootCE
}

type tables struct {
	groups []group
	han    []rune
	pages  [0x1100][]uint32 // of single characters: place<<5 | count
	pool   []rootCE
	more   map[rune][]rootMap // contractions and prefixes by the first character, longest first
	rules  map[string]string  // LOCALE/TYPE

	order sync.Once
	prims []uint32 // all primary weights in order
}

var load = sync.OnceValue(func() *tables {
	b, err := io.ReadAll(flate.NewReader(bytes.NewReader(packed)))
	if err != nil {
		panic(err)
	}
	num := func() uint64 {
		v, n := binary.Uvarint(b)
		b = b[n:]
		return v
	}
	delta := func() int64 {
		v, n := binary.Varint(b)
		b = b[n:]
		return v
	}
	str := func() string {
		n := num()
		s := string(b[:n])
		b = b[n:]
		return s
	}
	t := &tables{more: map[rune][]rootMap{}, rules: map[string]string{}}
	for range num() {
		t.groups = append(t.groups, group{str(), uint32(num())})
	}
	for range num() {
		t.han = append(t.han, rune(num()))
	}
	last, lastP := rune(0), int64(0)
	for range num() {
		nk, np := num(), num()
		last += rune(delta())
		var key, prefix []rune
		key = append(key, last)
		for range nk {
			key = append(key, rune(num()))
		}
		for range np {
			prefix = append(prefix, rune(num()))
		}
		at := len(t.pool)
		n := num()
		for range n {
			lastP += delta()
			t.pool = append(t.pool, rootCE{uint32(lastP), uint16(num()), uint16(num())})
		}
		if nk == 0 && np == 0 {
			pg := &t.pages[last>>8]
			if *pg == nil {
				*pg = make([]uint32, 256)
			}
			(*pg)[last&255] = uint32(at)<<5 | uint32(n)
		} else {
			t.more[last] = append(t.more[last], rootMap{string(key), string(prefix), t.pool[at:len(t.pool):len(t.pool)]})
		}
	}
	for _, l := range t.more {
		slices.SortStableFunc(l, func(a, b rootMap) int {
			if d := len(b.prefix) - len(a.prefix); d != 0 {
				return d
			}
			return len(b.key) - len(a.key)
		})
	}
	for range num() {
		n := str()
		t.rules[n] = str()
	}
	return t
})

// hanIndex is the place of r among the Han characters, or -1.
func (t *tables) hanIndex(r rune) int {
	at := 0
	for i := 0; i < len(t.han); i += 2 {
		if r >= t.han[i] && r <= t.han[i+1] {
			return at + int(r-t.han[i])
		}
		at += int(t.han[i+1]-t.han[i]) + 1
	}
	return -1
}

// single returns the elements of a character by itself in the root collation.
func (t *tables) single(r rune, out []CE) []CE {
	if pg := t.pages[r>>8]; pg != nil {
		if e := pg[r&255]; e != 0 {
			for _, c := range t.pool[e>>5 : e>>5+e&31] {
				out = append(out, c.ce())
			}
			return out
		}
	}
	p := uint64(unknown) + uint64(r)<<3
	if i := t.hanIndex(r); i >= 0 {
		p = hanFirst + uint64(i)<<8
	}
	return append(out, CE{P: p << 24, S: common, T: common})
}

// Strength says which differences count.
type Strength int

const (
	Primary   Strength = iota // letters
	Secondary                 // and accents
	Tertiary                  // and case
)

// Options change how a Collator compares.
type Options struct {
	Strength  Strength
	Case      bool // case counts even if accents don't
	CaseFirst byte // 'u' or 'l', or 0 for the language's own
	Numeric   bool // digits are numbers
	Shifted   bool // white space and punctuation don't count
}

// Order is the order of a language. It may be used by several goroutines.
type Order struct {
	root *tables
	tailoring
	ascii [128][]CE // of those without contractions
}

// tailoring is what the rules of a language change.
type tailoring struct {
	single   map[rune][]CE
	more     map[rune][]mapping // with contractions or prefixes, longest first
	suppress map[rune]bool      // no contractions of the root collation
	ranks    []uint8            // the place of each of root.groups, if they are reordered

	// Settings.
	CaseFirst byte // 'u' or 'l', or 0
	Shifted   bool
	backwards bool // accents count from the end
}

type mapping struct {
	key, prefix string
	ces         []CE
}

// element appends the collation elements of the text at s[i:] and returns
// where the rest is. A combining mark that belongs to a contraction but
// doesn't follow directly is marked in used.
func (o *Order) element(s string, i int, used *[]int, out []CE) ([]CE, int) {
	r, n := utf8.DecodeRuneInString(s[i:])
	if l := o.more[r]; l != nil {
		if ces, end, ok := match(l, s, i, used); ok {
			return append(out, ces...), end
		}
	}
	if l := o.root.more[r]; l != nil && !o.suppress[r] {
		if ces, end, ok := match(l, s, i, used); ok {
			for _, c := range ces {
				out = append(out, c.ce())
			}
			return out, end
		}
	}
	if ces, ok := o.single[r]; ok {
		return append(out, ces...), i + n
	}
	return o.root.single(r, out), i + n
}

func (m mapping) parts() (string, string, []CE)     { return m.key, m.prefix, m.ces }
func (m rootMap) parts() (string, string, []rootCE) { return m.key, m.prefix, m.ces }

// match looks for the longest contraction at s[i:].
func match[C any, M interface{ parts() (string, string, []C) }](l []M, s string, i int, used *[]int) ([]C, int, bool) {
	for _, m := range l {
		key, prefix, ces := m.parts()
		if !strings.HasSuffix(s[:i], prefix) {
			continue
		}
		if strings.HasPrefix(s[i:], key) {
			end := i + len(key)
			if end < len(s) && s[end] >= utf8.RuneSelf && len(l) > 1 {
				if c, ok := apart[C](l, s, i, end, prefix, key, used); ok {
					return c, end, true
				}
			}
			return ces, end, true
		}
	}
	// The first character may go with a mark further on.
	_, n := utf8.DecodeRuneInString(s[i:])
	if end := i + n; end < len(s) && s[end] >= utf8.RuneSelf {
		for _, m := range l {
			if _, prefix, _ := m.parts(); prefix == "" {
				if c, ok := apart[C](l, s, i, end, "", s[i:end], used); ok {
					return c, end, true
				}
				break
			}
		}
	}
	return nil, 0, false
}

// apart looks for a contraction of key with a combining mark after end that
// others are before, which don't block it (UTS #10, S2.1).
func apart[C any, M interface{ parts() (string, string, []C) }](l []M, s string, i, end int, prefix, key string, used *[]int) (found []C, ok bool) {
	last := uint8(0)
marks:
	for j := end; j < len(s); {
		p := norm.NFD.PropertiesString(s[j:])
		c, n := p.CCC(), p.Size()
		if n == 0 || c == 0 {
			break
		}
		_, n = utf8.DecodeRuneInString(s[j:])
		if c != last && !slices.Contains(*used, j) {
			want := key + s[j:j+n]
			for _, m := range l {
				if k, pre, ces := m.parts(); k == want && pre == prefix {
					*used = append(*used, j)
					found, ok, key = ces, true, want
					j += n
					continue marks
				}
			}
		}
		last = c
		j += n
	}
	return found, ok
}

// elements appends the collation elements of s.
func (o *Order) elements(s string, numeric bool, out []CE) []CE {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if !ascii && !norm.NFD.IsNormalString(s) {
		s = norm.NFD.String(s)
	}
	var buf [8]int
	used := buf[:0]
	for i := 0; i < len(s); {
		if len(used) > 0 {
			if slices.Contains(used, i) {
				_, n := utf8.DecodeRuneInString(s[i:])
				i += n
				continue
			}
		}
		if c := s[i]; c < utf8.RuneSelf {
			if numeric && c >= '0' && c <= '9' {
				out, i = o.number(s, i, out)
				continue
			}
			if l := o.ascii[c]; l != nil {
				out = append(out, l...)
				i++
				continue
			}
		} else if numeric {
			if r, _ := utf8.DecodeRuneInString(s[i:]); unicode.Is(unicode.Nd, r) {
				out, i = o.number(s, i, out)
				continue
			}
		}
		out, i = o.element(s, i, &used, out)
	}
	return out
}

// number appends elements that order a run of digits by its value: how many
// digits there are and then the digits.
func (o *Order) number(s string, i int, out []CE) ([]CE, int) {
	var digits []byte
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		d := digit(r)
		if d < 0 {
			break
		}
		if d > 0 || len(digits) > 0 {
			digits = append(digits, byte(d))
		}
		i += n
	}
	p := o.ranked(digitLead << 24)
	out = append(out, CE{P: p + uint64(len(digits)), S: common, T: common})
	for len(digits) > 0 {
		n := min(len(digits), 6)
		v := uint64(0)
		for _, d := range digits[:n] {
			v = v*10 + uint64(d)
		}
		out = append(out, CE{P: p + v + 1, S: common, T: common})
		digits = digits[n:]
	}
	return out, i
}

// digit is the value of a decimal digit, or -1.
func digit(r rune) int {
	if r >= '0' && r <= '9' {
		return int(r - '0')
	}
	if r < utf8.RuneSelf || !unicode.Is(unicode.Nd, r) {
		return -1
	}
	// They come in tens.
	for _, x := range unicode.Nd.R16 {
		if r <= rune(x.Hi) {
			return int(r-rune(x.Lo)) % 10
		}
	}
	for _, x := range unicode.Nd.R32 {
		if r <= rune(x.Hi) {
			return int(r-rune(x.Lo)) % 10
		}
	}
	return -1
}

// ranked puts the place of the script above a primary weight.
func (o *Order) ranked(p uint64) uint64 {
	if o.ranks == nil || p == 0 {
		return p
	}
	r := uint32(p >> 24)
	i, ok := slices.BinarySearchFunc(o.root.groups, r, func(g group, r uint32) int {
		if g.first < r {
			return -1
		} else if g.first > r {
			return 1
		}
		return 0
	})
	if !ok {
		i--
	}
	if i < 0 {
		return p
	}
	return p&(1<<56-1) | uint64(o.ranks[i])<<56
}

const (
	noRank   = 1<<56 - 1
	variable = 0x0BFFFFFF << 24 // up to here are white space and punctuation
)

var buffers = sync.Pool{New: func() any { return new([2][]CE) }}

// Compare returns -1, 0 or 1.
func (o *Order) Compare(a, b string, opt Options) int {
	if a == b {
		return 0
	}
	if !opt.Numeric && !opt.Shifted && !opt.Case && opt.CaseFirst|o.CaseFirst == 0 && opt.Strength >= Tertiary && o.ranks == nil && !o.backwards {
		if d, ok := o.plain(a, b); ok {
			return d
		}
	}
	return o.compare(a, b, opt)
}

func (o *Order) compare(a, b string, opt Options) int {
	buf := buffers.Get().(*[2][]CE)
	defer buffers.Put(buf)
	x, y := o.elements(a, opt.Numeric, buf[0][:0]), o.elements(b, opt.Numeric, buf[1][:0])
	buf[0], buf[1] = x, y
	if opt.Shifted {
		x, y = shift(x), shift(y)
	}
	if o.ranks != nil {
		for _, l := range [][]CE{x, y} {
			for i := range l {
				if l[i].P>>56 == 0 {
					l[i].P = o.ranked(l[i].P)
				}
			}
		}
	}
	if d := level(x, y, func(c *CE) uint64 { return c.P }); d != 0 {
		return d
	}
	if opt.Strength >= Secondary {
		s := func(c *CE) uint64 { return uint64(c.S) }
		if o.backwards {
			slices.Reverse(x)
			slices.Reverse(y)
		}
		d := level(x, y, s)
		if o.backwards {
			slices.Reverse(x)
			slices.Reverse(y)
		}
		if d != 0 {
			return d
		}
	}
	first := opt.CaseFirst
	if first == 0 {
		first = o.CaseFirst
	}
	if opt.Case {
		d := level(x, y, func(c *CE) uint64 {
			if c.P == 0 {
				return 0
			}
			if first == 'u' {
				return 3 - uint64(c.C)
			}
			return 1 + uint64(c.C)
		})
		if d != 0 {
			return d
		}
	}
	if opt.Strength >= Tertiary {
		return level(x, y, func(c *CE) uint64 {
			t := uint64(c.T)
			if t == 0 || first != 'u' && first != 'l' {
				return t
			}
			k := uint64(c.C)
			if c.P == 0 && c.S == 0 {
				k = 3
			} else if first == 'u' {
				k = 2 - k
			}
			return k<<32 | t
		})
	}
	return 0
}

// plain compares texts of ASCII characters that have one element each, with a
// weight on every level, and reports false for others.
func (o *Order) plain(a, b string) (d int, ok bool) {
	var s, t int // the first differences on the levels after the first
	for i := 0; ; i++ {
		if i == len(a) || i == len(b) {
			// The rest has to be plain too: it could belong to what is before it.
			for _, c := range []byte(a[i:] + b[i:]) {
				if o.one(c) == nil {
					return 0, false
				}
			}
			return cmp.Or(cmp.Compare(len(a), len(b)), s, t), true
		}
		x, y := o.one(a[i]), o.one(b[i])
		if x == nil || y == nil {
			return 0, false
		}
		if x == y {
			continue
		}
		if x.P != y.P {
			// The next character may change this one.
			if i+1 < len(a) && a[i+1] >= utf8.RuneSelf || i+1 < len(b) && b[i+1] >= utf8.RuneSelf {
				return 0, false
			}
			return cmp.Compare(x.P, y.P), true
		}
		if s == 0 {
			s = cmp.Compare(x.S, y.S)
		}
		if t == 0 {
			t = cmp.Compare(x.T, y.T)
		}
	}
}

func (o *Order) one(c byte) *CE {
	if c >= utf8.RuneSelf || len(o.ascii[c]) != 1 {
		return nil
	}
	if e := &o.ascii[c][0]; e.P != 0 && e.S != 0 && e.T != 0 {
		return e
	}
	return nil
}

// level compares the weights that w gives, without the zeros.
func level(x, y []CE, w func(*CE) uint64) int {
	i, j := 0, 0
	for {
		var a, b uint64
		for a == 0 && i < len(x) {
			a = w(&x[i])
			i++
		}
		for b == 0 && j < len(y) {
			b = w(&y[j])
			j++
		}
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		case a == 0:
			return 0
		}
	}
}

// shift drops white space and punctuation, and the accents on them.
func shift(l []CE) []CE {
	out, after := l[:0], false
	for _, c := range l {
		if p := c.P & noRank; p != 0 && p <= variable {
			after = true
			continue
		}
		if c.P == 0 && after {
			continue
		}
		after = false
		out = append(out, c)
	}
	return out
}
