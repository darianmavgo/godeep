package v8

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/v8/cldr"
)

// This file writes numbers the way a language does, from the patterns of
// CLDR ("#,##0.00 ¤"), as ICU's number formatter does.

// data returns the data of a resolved locale.
func (t localeTag) data() *cldr.Locale {
	s := t.lang
	if t.script != "" {
		s += "-" + t.script
	}
	if t.region != "" {
		s += "-" + t.region
	}
	if l := cldr.Find(s); l != nil {
		return l
	}
	return cldr.Find("en")
}

// numbering returns the numbering system of a locale: the one that is asked
// for, that of its tag, or its own.
func (t *localeTag) numbering(opt string) string {
	ext, has := t.get("nu")
	if has && cldr.Digits(ext) == "" {
		t.unset("nu")
		has = false
	}
	if cldr.Digits(opt) != "" {
		if has && ext != opt {
			t.unset("nu")
		}
		return opt
	}
	if has {
		return ext
	}
	if nu := t.data().Get(cldr.Core, "n/default"); cldr.Digits(nu) != "" {
		return nu
	}
	return "latn"
}

func (t *localeTag) unset(key string) {
	var u [][2]string
	for _, x := range t.u {
		if x[0] != key {
			u = append(u, x)
		}
	}
	t.u = u
}

// resolved writes the tag with only those extensions that a service uses.
func (t localeTag) resolved(keys ...string) string {
	r := localeTag{lang: t.lang, script: t.script, region: t.region, variants: t.variants}
	for _, k := range keys {
		if v, ok := t.get(k); ok {
			r.set(k, v)
		}
	}
	return r.String()
}

// localDigits writes the digits of s in a numbering system.
func localDigits(s, nu string) string {
	if nu == "latn" || nu == "" {
		return s
	}
	d := []rune(cldr.Digits(nu))
	if len(d) != 10 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return d[r-'0']
		}
		return r
	}, s)
}

func (f *numFormat) symbol(name string) string {
	d := f.loc.data()
	if s := d.Get(cldr.Core, "n/"+f.nu+"/symbols/"+name); s != "" {
		return s
	}
	return d.Get(cldr.Core, "n/latn/symbols/"+name)
}

func (f *numFormat) pattern(key string) string {
	d := f.loc.data()
	if s := d.Get(cldr.Core, "n/"+f.nu+"/"+key); s != "" {
		return s
	}
	return d.Get(cldr.Core, "n/latn/"+key)
}

// numPattern is a pattern taken apart. The affixes have the marks ¤ % - as
// runes of the private use area, so that they differ from quoted text.
type numPattern struct {
	pre, suf       string
	negPre, negSuf string
	hasNeg         bool
	size, size2    int // digits in the first group and in the others
	zeros          int
}

const (
	markCurrency = '\uE000' + iota
	markPercent
	markMinus
	markPlus
)

func parseNumPattern(p string) (r numPattern) {
	for part := range 2 {
		var pre, suf strings.Builder
		out, num := &pre, ""
		quoted, more := false, false
		rest := []rune(p)
		for i, c := range rest {
			switch {
			case c == '\'':
				if quoted = !quoted; i > 0 && rest[i-1] == '\'' && quoted {
					out.WriteRune('\'')
				}
				continue
			case quoted:
			case c == ';':
				more = true
			case strings.ContainsRune("#0123456789,.@", c):
				num += string(c)
				out = &suf
				continue
			case c == '¤':
				c = markCurrency
			case c == '%':
				c = markPercent
			case c == '-':
				c = markMinus
			case c == '+':
				c = markPlus
			}
			if more {
				p = string(rest[i+1:])
				break
			}
			out.WriteRune(c)
		}
		if part == 1 {
			r.negPre, r.negSuf, r.hasNeg = pre.String(), suf.String(), true
			break
		}
		r.pre, r.suf = pre.String(), suf.String()
		num, _, _ = strings.Cut(num, ".")
		r.zeros = strings.Count(num, "0")
		if g := strings.Split(num, ","); len(g) > 1 {
			r.size = len(g[len(g)-1])
			if r.size2 = r.size; len(g) > 2 {
				r.size2 = len(g[len(g)-2])
			}
		}
		if !more {
			break
		}
	}
	return r
}

// group puts the group signs in an integer.
func (f *numFormat) group(ip string, p numPattern, sep string) []part {
	least := 1
	if f.grouping != "always" && f.loc.data().Get(cldr.Core, "n/mingroup") == "2" || f.grouping == "min2" {
		least = 2
	}
	size, size2 := p.size, p.size2
	if size == 0 && f.grouping == "always" {
		size, size2 = 3, 3
	}
	if f.grouping == "false" || size == 0 || len(ip) < size+least {
		return []part{{"integer", localDigits(ip, f.nu)}}
	}
	l := []part{{"integer", localDigits(ip[len(ip)-size:], f.nu)}}
	for ip = ip[:len(ip)-size]; ip != ""; {
		n := min(size2, len(ip))
		l = append([]part{{"integer", localDigits(ip[len(ip)-n:], f.nu)}, {"group", sep}}, l...)
		ip = ip[:len(ip)-n]
	}
	return l
}

// numText is a formatted number: what is around the digits can be shared by
// the ends of a range.
type numText struct {
	body                     []part
	exp                      []part // scientific notation
	pre, suf, outPre, outSuf []part
	plural                   string
}

func (t *numText) parts() []part {
	return tidyParts(t.outPre, t.pre, t.body, t.exp, t.suf, t.outSuf)
}

// tidyParts joins parts, with the spaces at the edge of a part being
// literals, and neighbouring literals being one.
func tidyParts(lists ...[]part) []part {
	var l []part
	add := func(p part) {
		if p.val == "" {
			return
		}
		if n := len(l); n > 0 && p.typ == "literal" && l[n-1].typ == "literal" {
			l[n-1].val += p.val
			return
		}
		l = append(l, p)
	}
	blank := func(r rune) bool {
		return unicode.Is(unicode.Zs, r) || r == '\t' || unicode.Is(unicode.Bidi_Control, r) || unicode.Is(unicode.Variation_Selector, r)
	}
	for _, x := range lists {
		for _, p := range x {
			if p.typ == "group" || p.typ == "literal" || p.typ == "element" {
				add(p)
				continue
			}
			s := strings.TrimLeftFunc(p.val, blank)
			add(part{"literal", p.val[:len(p.val)-len(s)]})
			t := strings.TrimRightFunc(s, blank)
			add(part{p.typ, t})
			add(part{"literal", s[len(t):]})
		}
	}
	return l
}

// around splits a pattern such as "{0} km" at its number.
func around(p, typ string) (pre, suf []part) {
	a, b, ok := strings.Cut(p, "{0}")
	if !ok {
		return nil, []part{{typ, p}}
	}
	return []part{{typ, a}}, []part{{typ, b}}
}

// pluralOf looks up the text for a plural category, or for other.
func pluralOf(d *cldr.Locale, c cldr.Chunk, key, cat string) string {
	if s := d.Get(c, key+cat); s != "" {
		return s
	}
	return d.Get(c, key+"other")
}

func (f *numFormat) currencyText(cat string) string {
	d := f.loc.data()
	symName := d.List(cldr.Money, "s/"+f.currency)
	switch f.display {
	case "name":
		if s := pluralOf(d, cldr.Money, "p/"+f.currency+"/", cat); s != "" {
			return s
		}
		if len(symName) > 1 {
			return symName[1]
		}
	case "narrowSymbol":
		if s := d.Get(cldr.Money, "w/"+f.currency); s != "" {
			return s
		}
		fallthrough
	case "symbol":
		if len(symName) > 0 && symName[0] != "" {
			return symName[0]
		}
	}
	return f.currency
}

// unitPattern returns the text of a unit with {0} for the number.
func (f *numFormat) unitPattern(unit, cat string) string {
	d := f.loc.data()
	w := map[string]string{"long": "l/", "narrow": "n/"}[f.unitDisp]
	if w == "" {
		w = "s/"
	}
	get := func(u, cat string) string {
		for _, w := range []string{w, "s/", "l/"} {
			if s := pluralOf(d, cldr.Units, w+u+"/", cat); s != "" {
				return s
			}
		}
		return "{0} " + u
	}
	a, b, per := strings.Cut(unit, "-per-")
	if !per {
		return get(unit, cat)
	}
	for _, w := range []string{w, "s/", "l/"} {
		if s := pluralOf(d, cldr.Units, w+unit+"/", cat); s != "" {
			return s
		}
	}
	n := get(a, cat)
	if s := d.Get(cldr.Units, w+b+"/per"); s != "" {
		return strings.Replace(s, "{0}", n, 1)
	}
	s := d.Get(cldr.Units, w+"per")
	if s == "" {
		s = "{0}/{1}"
	}
	den := strings.TrimSpace(strings.Replace(get(b, "one"), "{0}", "", 1))
	return strings.NewReplacer("{0}", n, "{1}", den).Replace(s)
}

// compactPattern returns the pattern of 10^mag for a plural category.
func (f *numFormat) compactPattern(mag int, cat string) string {
	kind := "/decimalFormat/"
	if f.style == "currency" && f.display != "name" {
		kind = "/currencyFormat/"
	}
	for ; mag >= 3; mag-- { // the largest one there is
		n := "1" + strings.Repeat("0", mag)
		if f.compact == "long" {
			for _, c := range []string{cat, "other"} {
				if s := f.pattern("patternsLong" + kind + n + "/" + c); s != "" {
					return s
				}
			}
		}
		for _, c := range []string{cat, "other"} {
			if s := f.pattern("patternsShort" + kind + n + "/" + c); s != "" {
				return s
			}
		}
		if mag < 14 {
			return ""
		}
	}
	return ""
}

// compactShift returns by how many digits a number of size 10^mag is moved.
func (f *numFormat) compactShift(mag int) int {
	mag = min(mag, 14)
	if mag < 3 {
		return 0
	}
	p := f.compactPattern(mag, "other")
	if p == "" || p == "0" {
		return 0
	}
	return max(mag-parseNumPattern(p).zeros+1, 0)
}

// wrap makes the text of a number out of its digits and its sign, which is
// a mark or 0.
func (f *numFormat) wrap(t *numText, sign rune, approx bool, compact string) {
	acc := strings.HasSuffix(f.sign, " accounting")
	key := "decimalFormat"
	switch f.style {
	case "percent":
		if f.notation != "compact" {
			key = "percentFormat"
		}
	case "currency":
		if f.display == "name" {
			break
		}
		if key = "currencyFormat"; acc {
			key = "accountingFormat"
		}
	}
	base := parseNumPattern(f.pattern("patterns/" + key))
	p := base
	if compact != "" && compact != "0" {
		p = parseNumPattern(compact)
	}
	pre, suf := p.pre, p.suf
	useNeg := p.hasNeg && (sign == markMinus || sign == markPlus && strings.ContainsRune(p.negPre+p.negSuf, markMinus))
	if useNeg {
		pre, suf = p.negPre, p.negSuf
		if sign == markPlus {
			pre, suf = strings.ReplaceAll(pre, string(markMinus), string(markPlus)), strings.ReplaceAll(suf, string(markMinus), string(markPlus))
		}
	} else if sign != 0 {
		pre = string(sign) + pre
	}
	affix := func(s string) []part {
		var l []part
		lit := "literal"
		if compact != "" && compact != "0" {
			lit = "compact"
		}
		for _, r := range s {
			switch r {
			case markCurrency:
				l = append(l, part{"currency", f.currencyText("other")})
			case markPercent:
				typ := "percentSign"
				if f.style == "unit" {
					typ = "unit"
				}
				l = append(l, part{typ, f.symbol("percentSign")})
			case markMinus:
				l = append(l, part{"minusSign", f.symbol("minusSign")})
			case markPlus:
				l = append(l, part{"plusSign", f.symbol("plusSign")})
			default:
				if n := len(l); n > 0 && l[n-1].typ == lit {
					l[n-1].val += string(r)
				} else {
					l = append(l, part{lit, string(r)})
				}
			}
		}
		return l
	}
	t.pre, t.suf = affix(pre), affix(suf)
	if approx {
		t.pre = append([]part{{"approximatelySign", f.symbol("approximatelySign")}}, t.pre...)
	}
	// Between letters of a currency and a digit goes a space.
	letter := func(r rune) bool { return !unicode.IsSymbol(r) && !unicode.Is(unicode.Z, r) }
	if n := len(t.pre); n > 0 && t.pre[n-1].typ == "currency" && t.body[0].typ == "integer" {
		if r, _ := utf8.DecodeLastRuneInString(t.pre[n-1].val); letter(r) {
			t.pre = append(t.pre, part{"literal", "\u00a0"})
		}
	}
	if len(t.suf) > 0 && t.suf[0].typ == "currency" && (t.body[0].typ == "integer" || t.body[0].typ == "fraction") {
		if r, _ := utf8.DecodeRuneInString(t.suf[0].val); letter(r) {
			t.suf = append([]part{{"literal", "\u00a0"}}, t.suf...)
		}
	}
	switch {
	case f.style == "currency" && f.display == "name":
		s := pluralOf(f.loc.data(), cldr.Money, "u/", t.plural)
		if s == "" {
			s = "{0} {1}"
		}
		a, b, _ := strings.Cut(s, "{0}")
		split := func(s string) []part {
			x, y, ok := strings.Cut(s, "{1}")
			if !ok {
				return []part{{"literal", s}}
			}
			return []part{{"literal", x}, {"currency", f.currencyText(t.plural)}, {"literal", y}}
		}
		t.outPre, t.outSuf = split(a), split(b)
	case f.style == "unit":
		if f.unit == "percent" && f.unitDisp != "long" && f.notation != "compact" {
			q := parseNumPattern(f.pattern("patterns/percentFormat"))
			t.outPre, t.outSuf = affix(q.pre), affix(q.suf)
			break
		}
		t.outPre, t.outSuf = around(f.unitPattern(f.unit, t.plural), "unit")
	case f.style == "percent" && f.notation == "compact":
		g := *f
		g.unitDisp = "short"
		t.outPre, t.outSuf = around(g.unitPattern("percent", t.plural), "unit")
	}
}

// formatRange writes two numbers as one range, sharing what is around them
// when that is longer than a character.
func (f *numFormat) formatRange(a, b V) (l []part, source []string) {
	x, y := f.text(a, false), f.text(b, false)
	add := func(src string, ps ...[]part) {
		for _, p := range tidyParts(ps...) {
			l, source = append(l, p), append(source, src)
		}
	}
	if joinPartList(x.parts()) == joinPartList(y.parts()) {
		add("shared", f.text(a, true).parts())
		return l, source
	}
	text := func(l ...[]part) string {
		s := ""
		for _, p := range l {
			s += joinPartList(p) + "\x00"
		}
		return s
	}
	runes := func(l ...[]part) (n int) {
		for _, p := range l {
			n += utf8.RuneCountInString(joinPartList(p))
		}
		return n
	}
	d := f.loc.data()
	same := text(x.outPre, x.outSuf) == text(y.outPre, y.outSuf)
	if !same && f.style != "decimal" && f.style != "percent" { // plural forms of one unit
		z := f.text(b, false)
		same = z.plural != x.plural
	}
	mid := same && text(x.pre, x.suf) == text(y.pre, y.suf) && runes(x.pre, x.suf) > 1
	pat := d.Get(cldr.Core, "n/"+f.nu+"/miscPatterns/range")
	if pat == "" {
		pat = d.Get(cldr.Core, "n/latn/miscPatterns/range")
	}
	if pat == "" {
		pat = "{0}–{1}"
	}
	_, sep, _ := strings.Cut(pat, "{0}")
	sep, _, _ = strings.Cut(sep, "{1}")
	if runes(x.exp) > 0 || !mid && runes(x.pre, x.suf) > 0 || !same && runes(x.outPre, x.outSuf) > 0 {
		if strings.TrimLeftFunc(sep, unicode.IsSpace) == sep {
			sep = " " + sep
		}
		if strings.TrimRightFunc(sep, unicode.IsSpace) == sep {
			sep += " "
		}
	}
	var ap, as, bp, bs, pre, suf [][]part
	if same {
		pre, suf = append(pre, y.outPre), append(suf, y.outSuf)
	} else {
		ap, as, bp, bs = append(ap, x.outPre), append(as, x.outSuf), append(bp, y.outPre), append(bs, y.outSuf)
	}
	if mid {
		pre, suf = append(pre, x.pre), append([][]part{x.suf}, suf...)
	} else {
		ap, as, bp, bs = append(ap, x.pre), append([][]part{x.suf}, as...), append(bp, y.pre), append([][]part{y.suf}, bs...)
	}
	add("shared", pre...)
	add("startRange", append(append(ap, x.body, x.exp), as...)...)
	add("shared", []part{{"literal", sep}})
	add("endRange", append(append(bp, y.body, y.exp), bs...)...)
	add("shared", suf...)
	return l, source
}
