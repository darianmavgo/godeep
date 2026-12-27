package v8

import (
	"unicode"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/words"
)

// installBreakIterator defines Intl.v8BreakIterator, which only V8 has. It is
// older than Intl.Segmenter and can also find where lines may break.
func (iso *Isolate) installBreakIterator(class intlClass, rec func(kv ...any) V) {
	type breaker struct {
		loc   localeTag
		typ   string
		in    V
		ends  []int
		word  []bool
		i     int // the breaks passed, or 0 at the start
		bound map[string]V
	}
	p, this := class("v8BreakIterator", 0, true, func(ctx Ctx, a []V) (any, error) {
		t, err := iso.resolveLocale(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		o, err := iso.getOptions(ctx, arg(a, 1), true)
		if err != nil {
			return nil, err
		}
		o.str("localeMatcher", "", "lookup", "best fit")
		if iso.OnBreakIterator != nil {
			iso.OnBreakIterator()
		}
		return &breaker{loc: t, typ: o.str("type", "word", "word", "character", "sentence", "line"), in: str(""), bound: map[string]V{}}, o.err
	})
	pos := func(b *breaker) V {
		if b.i == 0 {
			return intv(0)
		}
		return intv(b.ends[b.i-1])
	}
	def := func(name string, n int, f func(ctx Ctx, b *breaker, a []V) (V, error)) {
		iso.getter(p, name, name, func(_ Ctx, on V, _ []V) (V, error) {
			x, err := this(name, on)
			if err != nil {
				return V{}, err
			}
			b := x.(*breaker)
			if _, ok := b.bound[name]; !ok {
				b.bound[name] = iso.fn("", n, func(ctx Ctx, _ V, a []V) (V, error) { return f(ctx, b, a) })
			}
			return b.bound[name], nil
		})
	}
	def("adoptText", 1, func(ctx Ctx, b *breaker, a []V) (V, error) {
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		b.in, b.i = str(s), 0
		switch b.typ {
		case "line":
			b.ends, b.word = lineBreaks(s), nil
		case "character":
			b.ends, b.word = segmentText(s, "grapheme")
		default:
			b.ends, b.word = segmentText(s, b.typ)
		}
		return V{}, nil
	})
	def("first", 0, func(_ Ctx, b *breaker, _ []V) (V, error) {
		b.i = 0
		return intv(0), nil
	})
	def("next", 0, func(_ Ctx, b *breaker, _ []V) (V, error) {
		if b.i >= len(b.ends) {
			return intv(-1), nil
		}
		b.i++
		return pos(b), nil
	})
	def("current", 0, func(_ Ctx, b *breaker, _ []V) (V, error) { return pos(b), nil })
	def("breakType", 0, func(_ Ctx, b *breaker, _ []V) (V, error) {
		if b.typ != "word" || b.i == 0 || !b.word[b.i-1] {
			return str("none"), nil
		}
		from := 0
		if b.i > 1 {
			from = b.ends[b.i-2]
		}
		// The last letter or digit says what the word is.
		typ := "letter"
		for _, r := range slice(b.in, from, b.ends[b.i-1]).Str() {
			switch {
			case words.Of(r) == words.CJ:
				typ = "ideo"
			case unicode.IsDigit(r):
				typ = "number"
			case unicode.IsLetter(r):
				typ = "letter"
			}
		}
		return str(typ), nil
	})
	iso.method(p, "resolvedOptions", 0, func(_ Ctx, on V, _ []V) (V, error) {
		x, err := this("resolvedOptions", on)
		if err != nil {
			return V{}, err
		}
		b := x.(*breaker)
		return rec("locale", b.loc.base(), "type", b.typ), nil
	})
}

// lineBreaks returns where the lines of s may end: after spaces and hyphens,
// and between the characters of Chinese and Japanese and the words of
// languages without spaces, except where punctuation belongs to its neighbour.
func lineBreaks(s string) (ends []int) {
	var l []rune
	var at []int // in code units
	n := 0
	for i := 0; i < len(s); {
		r, size := value.DecodeRune(s[i:])
		i += size
		l, at = append(l, r), append(at, n)
		if n++; r > 0xffff {
			n++
		}
	}
	opens := func(r rune) bool { return unicode.In(r, unicode.Ps, unicode.Pi) }
	closes := func(r rune) bool {
		return unicode.In(r, unicode.Pe, unicode.Pf, unicode.M) || unicode.Is(unicode.Po, r) && r != '¿' && r != '¡' || r == 'ー' || r == 0x200d
	}
	word := map[int]bool{} // where words in the scripts of words.Split end
	for i := 0; i < len(l); {
		in, j := words.Of(l[i]), i+1
		if in != words.None && in != words.CJ {
			for j < len(l) && words.Of(l[j]) == in {
				j++
			}
			for _, e := range words.Split(l[i:j], in) {
				word[i+e] = true
			}
		}
		i = j
	}
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		ok := false
		switch {
		case a == '\r' && b == '\n':
		case a == '\n' || a == '\r' || a == 0x2028 || a == 0x2029:
			ok = true
		case value.IsSpace(b) || b == 0xa0 || a == 0xa0 || b == 0x2060 || a == 0x2060:
		case value.IsSpace(a) || a == 0x200b:
			ok = true
		case closes(b) || opens(a):
		case unicode.Is(unicode.Pd, a):
			ok = !unicode.IsDigit(b) && !unicode.Is(unicode.Pd, b)
		case words.Of(a) == words.CJ || words.Of(b) == words.CJ:
			ok = true
		default:
			ok = word[i] && words.Of(b) != words.None
		}
		if ok {
			ends = append(ends, at[i])
		}
	}
	if n > 0 {
		ends = append(ends, n)
	}
	return ends
}
