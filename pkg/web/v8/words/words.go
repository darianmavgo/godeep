// Package words finds the words of languages that are written without spaces
// between them: Chinese, Japanese, Thai, Lao, Khmer and Burmese. It has the
// word lists and the methods of ICU's break engines.
package words

//go:generate go run ./gen -icu ../../../../../chromium_project/chromium/src/third_party/icu

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"io"
	"math"
	"sort"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed data.bin
var data []byte

// Script says which words a character can be part of.
type Script int

const (
	None Script = iota
	CJ
	Thai
	Lao
	Khmer
	Burmese
)

// Of returns the script of a character, None if its words have spaces between
// them.
func Of(r rune) Script {
	switch {
	case r < 0xe00:
	case r < 0xe80:
		if r >= 0xe01 && r <= 0xe3a || r >= 0xe40 && r <= 0xe4e {
			return Thai
		}
	case r < 0xf00:
		if r < 0xed0 || r >= 0xedc {
			return Lao
		}
	case r >= 0x1000 && r <= 0x109f:
		if !(r >= 0x1040 && r <= 0x104f || r >= 0x1090 && r <= 0x1099) {
			return Burmese
		}
	case r >= 0x1780 && r <= 0x17d3:
		return Khmer
	case r >= 0x2e80:
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r == 0x30fc || r == 0xff70 || r == 0xff9e || r == 0xff9f {
			return CJ
		}
	}
	return None
}

// dict is a sorted list of words, one after the other in text. Word i ends at
// ends[i].
type dict struct {
	text []byte
	ends []uint32
	cost []byte
}

func open(n int) func() *dict {
	return sync.OnceValue(func() *dict {
		at, size, count := 5*8, 0, 0
		for i := 0; i <= n; i++ {
			at += size
			count = int(binary.LittleEndian.Uint32(data[i*8:]))
			size = int(binary.LittleEndian.Uint32(data[i*8+4:]))
		}
		b, _ := io.ReadAll(flate.NewReader(bytes.NewReader(data[at : at+size])))
		d := &dict{ends: make([]uint32, 0, count)}
		total, p := 0, b
		for range count {
			total += int(p[0]) + int(p[1])
			p = p[2+int(p[1]):]
		}
		d.cost = append(d.cost, p...)
		d.text = make([]byte, 0, total)
		last := 0
		for range count {
			same, more := int(b[0]), int(b[1])
			start := len(d.text)
			d.text = append(append(d.text, d.text[last:last+same]...), b[2:2+more]...)
			d.ends = append(d.ends, uint32(len(d.text)))
			last, b = start, b[2+more:]
		}
		return d
	})
}

var dicts = [...]func() *dict{CJ: open(0), Thai: open(1), Lao: open(2), Khmer: open(3), Burmese: open(4)}

func (d *dict) word(i int) []byte {
	start := uint32(0)
	if i > 0 {
		start = d.ends[i-1]
	}
	return d.text[start:d.ends[i]]
}

// match is a word at the start of a text.
type match struct{ n, cost int }

// matches returns the words that s starts with, shortest first, and how much
// of s is the start of some word.
func (d *dict) matches(s []rune, most int, l []match) ([]match, int) {
	l = l[:0]
	var key [4 * 24]byte
	n := 0
	lo, hi := 0, len(d.ends)
	for i, r := range s[:min(len(s), most, 24)] {
		n += utf8.EncodeRune(key[n:], r)
		k := key[:n]
		lo += sort.Search(hi-lo, func(j int) bool { return bytes.Compare(d.word(lo+j), k) >= 0 })
		hi = lo + sort.Search(hi-lo, func(j int) bool { return !bytes.HasPrefix(d.word(lo+j), k) })
		if lo == hi {
			return l, i
		}
		if len(d.word(lo)) == n {
			l = append(l, match{i + 1, int(d.cost[lo])})
		}
	}
	return l, min(len(s), most, 24)
}

// Split returns where the words of s end. All of s is of one script.
func Split(s []rune, in Script) []int {
	if in == CJ {
		return splitCJ(s)
	}
	return splitSA(s, in)
}

func katakana(r rune) bool {
	return r >= 0x30a1 && r <= 0x30fe && r != 0x30fb || r >= 0xff66 && r <= 0xff9f
}

// splitCJ finds the words that cost least together: common words cost little.
func splitCJ(s []rune) []int {
	d := dicts[CJ]()
	kana := [...]int{8192, 984, 408, 240, 204, 252, 300, 372, 480}
	best, prev := make([]int, len(s)+1), make([]int, len(s)+1)
	for i := range best[1:] {
		best[i+1] = math.MaxInt
	}
	var l []match
	for i := range s {
		l, _ = d.matches(s[i:], 20, l)
		if len(l) == 0 || l[0].n != 1 {
			l = append(l, match{1, 255})
		}
		take := func(n, cost int) {
			if c := best[i] + cost; c < best[i+n] {
				best[i+n], prev[i+n] = c, i
			}
		}
		for _, m := range l {
			take(m.n, m.cost)
		}
		if katakana(s[i]) && (i == 0 || !katakana(s[i-1])) {
			n := 1
			for i+n < len(s) && n < 20 && katakana(s[i+n]) {
				n++
			}
			if n < 20 {
				c := 8192
				if n < len(kana) {
					c = kana[n]
				}
				take(n, c)
			}
		}
	}
	var ends []int
	for i := len(s); i > 0; i = prev[i] {
		ends = append(ends, i)
	}
	for i, j := 0, len(ends)-1; i < j; i, j = i+1, j-1 {
		ends[i], ends[j] = ends[j], ends[i]
	}
	return ends
}

// starts and stops report whether a word that is in no list may start or end
// with a character.
func starts(r rune, in Script) bool {
	switch in {
	case Thai:
		return r >= 0xe01 && r <= 0xe2e || r >= 0xe40 && r <= 0xe44
	case Lao:
		return r >= 0xe81 && r <= 0xeae || r >= 0xedc && r <= 0xedd || r >= 0xec0 && r <= 0xec4
	case Khmer:
		return r >= 0x1780 && r <= 0x17b3
	}
	return r >= 0x1000 && r <= 0x102a
}

func stops(r rune, in Script) bool {
	switch in {
	case Thai:
		return r != 0xe31 && !(r >= 0xe40 && r <= 0xe44)
	case Lao:
		return !(r >= 0xec0 && r <= 0xec4)
	case Khmer:
		return r != 0x17d2
	}
	return true
}

// splitSA takes at each place the longest word that two more words can follow.
func splitSA(s []rune, in Script) (ends []int) {
	d := dicts[in]()
	if len(s) <= 4 {
		return []int{len(s)}
	}
	find := func(at int) ([]match, int) { return d.matches(s[at:], len(s), nil) }
	next := func(at int) int { // the word at at, or 0
		l, _ := find(at)
		if len(l) == 0 {
			return 0
		}
		good := len(l) - 1
		if good == 0 || at+l[good].n >= len(s) {
			return l[good].n
		}
		for i := good; i >= 0; i-- {
			b, _ := find(at + l[i].n)
			if len(b) == 0 {
				continue
			}
			good = i
			if at+l[i].n+b[len(b)-1].n >= len(s) {
				break
			}
			for j := len(b) - 1; j >= 0; j-- {
				if c, _ := find(at + l[i].n + b[j].n); len(c) > 0 {
					return l[i].n
				}
			}
		}
		return l[good].n
	}
	for at := 0; at < len(s); {
		n := next(at)
		if at+n < len(s) && n < 3 {
			if l, prefix := find(at + n); len(l) == 0 && (n == 0 || prefix < 3) {
				// Neither here nor after a short word is a known one: go on to
				// where one may start.
				for n++; at+n < len(s); n++ {
					if stops(s[at+n-1], in) && starts(s[at+n], in) {
						if l, _ := find(at + n); len(l) > 0 {
							break
						}
					}
				}
			}
		}
		for at+n < len(s) && unicode.Is(unicode.M, s[at+n]) {
			n++
		}
		if in == Thai && at+n < len(s) {
			if l, _ := find(at + n); len(l) == 0 {
				for _, r := range "\u0e2f\u0e46" { // the signs for "and so on" and "again"
					if at+n < len(s) && s[at+n] == r && s[at+n-1] != r {
						n++
					}
				}
			}
		}
		at += n
		ends = append(ends, at)
	}
	return ends
}
