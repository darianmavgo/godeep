package v8

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

const maxStringLen = 1<<29 - 24

// thisStr converts the receiver of a String.prototype method.
func (iso *Isolate) thisStr(ctx Ctx, this V, name string) (V, error) {
	switch this.Kind() {
	case value.KindString:
		return this, nil
	case value.KindUndefined, value.KindNull:
		return V{}, iso.typeError("String.prototype.%s called on null or undefined", name)
	}
	s, err := ignition.ToStr(ctx, iso, this)
	return str(s), err
}

// slice returns the code units [from, to) of s.
func slice(s V, from, to int) V {
	if from >= to {
		return str("")
	}
	if s.StrASCII() {
		return s.StrASCIISlice(from, to)
	}
	return str(value.UTF16Slice(s.Str(), from, to))
}

// indexIn finds needle in s at or after code unit from.
func indexIn(s, needle V, from int) int {
	n := s.StrLen()
	if from > n {
		return -1
	}
	if s.StrASCII() {
		if i := strings.Index(s.Str()[from:], needle.Str()); i >= 0 {
			return from + i
		}
		return -1
	}
	u, w := value.UTF16(s.Str()), value.UTF16(needle.Str())
	for i := from; i+len(w) <= len(u); i++ {
		if matchAt(u, w, i) {
			return i
		}
	}
	return -1
}

func lastIndexIn(s, needle V, from int) int {
	if s.StrASCII() {
		if !needle.StrASCII() {
			return -1
		}
		return strings.LastIndex(s.Str()[:min(len(s.Str()), from+len(needle.Str()))], needle.Str())
	}
	u, w := value.UTF16(s.Str()), value.UTF16(needle.Str())
	for i := min(from, len(u)-len(w)); i >= 0; i-- {
		if matchAt(u, w, i) {
			return i
		}
	}
	return -1
}

func matchAt(u, w []uint16, i int) bool {
	if i+len(w) > len(u) {
		return false
	}
	for j := range w {
		if u[i+j] != w[j] {
			return false
		}
	}
	return true
}

func (iso *Isolate) isRegExp(ctx Ctx, v V) (bool, error) {
	if !v.IsObject() {
		return false, nil
	}
	m, err := ignition.GetV(ctx, iso, v, value.SymMatch.Key)
	if err != nil {
		return false, err
	}
	if m.Kind() != kindUndef {
		return m.Truthy(), nil
	}
	return v.Kind() == value.KindObject && v.Obj().RegExpData() != nil, nil
}

// substitute implements GetSubstitution.
func (iso *Isolate) substitute(ctx Ctx, matched V, s V, pos int, caps []V, groups V, repl string) (string, error) {
	if !strings.Contains(repl, "$") {
		return repl, nil
	}
	var b strings.Builder
	for i := 0; i < len(repl); i++ {
		c := repl[i]
		if c != '$' || i+1 >= len(repl) {
			b.WriteByte(c)
			continue
		}
		switch d := repl[i+1]; {
		case d == '$':
			b.WriteByte('$')
			i++
		case d == '&':
			b.WriteString(matched.Str())
			i++
		case d == '`':
			b.WriteString(slice(s, 0, pos).Str())
			i++
		case d == '\'':
			b.WriteString(slice(s, min(pos+matched.StrLen(), s.StrLen()), s.StrLen()).Str())
			i++
		case d >= '0' && d <= '9':
			n, l := int(d-'0'), 1
			if i+2 < len(repl) && repl[i+2] >= '0' && repl[i+2] <= '9' {
				if m := n*10 + int(repl[i+2]-'0'); m >= 1 && m <= len(caps) {
					n, l = m, 2
				}
			}
			if n < 1 || n > len(caps) {
				b.WriteByte('$')
				continue
			}
			if caps[n-1].Kind() != kindUndef {
				b.WriteString(caps[n-1].Str())
			}
			i += l
		case d == '<' && groups.Kind() != kindUndef:
			e := strings.IndexByte(repl[i+2:], '>')
			if e < 0 {
				b.WriteByte('$')
				continue
			}
			v, err := ignition.GetV(ctx, iso, groups, repl[i+2:i+2+e])
			if err != nil {
				return "", err
			}
			if v.Kind() != kindUndef {
				x, err := ignition.ToStr(ctx, iso, v)
				if err != nil {
					return "", err
				}
				b.WriteString(x)
			}
			i += 2 + e
		default:
			b.WriteByte('$')
		}
	}
	return b.String(), nil
}

// joinParts concatenates strings whose edges may hold halves of a pair.
func joinParts(wide bool, s string) V {
	if wide && !value.IsASCII(s) {
		return str(value.DecodeUTF16(value.EncodeUTF16(s)))
	}
	return str(s)
}

func upper(s string) string {
	if value.IsASCII(s) {
		return strings.ToUpper(s)
	}
	var b []byte
	for i := 0; i < len(s); {
		r, n := value.DecodeRune(s[i:])
		i += n
		if x, ok := specialUpper[r]; ok {
			b = append(b, x...)
		} else {
			b = value.AppendRune(b, unicode.ToUpper(r))
		}
	}
	return string(b)
}

var specialUpper = func() map[rune]string {
	m := map[rune]string{
		'ß': "SS", 'ŉ': "ʼN", 'ǰ': "J̌", 'ΐ': "Ϊ́", 'ΰ': "Ϋ́", 'և': "ԵՒ", 'ẖ': "H̱", 'ẗ': "T̈", 'ẘ': "W̊", 'ẙ': "Y̊", 'ẚ': "Aʾ",
		'ﬀ': "FF", 'ﬁ': "FI", 'ﬂ': "FL", 'ﬃ': "FFI", 'ﬄ': "FFL", 'ﬅ': "ST", 'ﬆ': "ST", 'ﬓ': "ՄՆ", 'ﬔ': "ՄԵ", 'ﬕ': "ՄԻ", 'ﬖ': "ՎՆ", 'ﬗ': "ՄԽ",
		'ὐ': "Υ̓", 'ὒ': "Υ̓̀", 'ὔ': "Υ̓́", 'ὖ': "Υ̓͂", 'ᾶ': "Α͂", 'ῆ': "Η͂", 'ῒ': "Ϊ̀", 0x1fd3: "Ϊ́", 'ῖ': "Ι͂", 'ῗ': "Ϊ͂", 'ῢ': "Ϋ̀", 0x1fe3: "Ϋ́",
		'ῤ': "Ρ̓", 'ῦ': "Υ͂", 'ῧ': "Ϋ͂", 'ῶ': "Ω͂", 'ᾳ': "ΑΙ", 'ᾼ': "ΑΙ", 'ῃ': "ΗΙ", 'ῌ': "ΗΙ", 'ῳ': "ΩΙ", 'ῼ': "ΩΙ",
		'ᾲ': "ᾺΙ", 'ᾴ': "ΆΙ", 'ῂ': "ῊΙ", 'ῄ': "ΉΙ", 'ῲ': "ῺΙ", 'ῴ': "ΏΙ", 'ᾷ': "Α͂Ι", 'ῇ': "Η͂Ι", 'ῷ': "Ω͂Ι",
	}
	for i := rune(0); i < 8; i++ {
		m[0x1f80+i], m[0x1f88+i] = string(0x1f08+i)+"Ι", string(0x1f08+i)+"Ι"
		m[0x1f90+i], m[0x1f98+i] = string(0x1f28+i)+"Ι", string(0x1f28+i)+"Ι"
		m[0x1fa0+i], m[0x1fa8+i] = string(0x1f68+i)+"Ι", string(0x1f68+i)+"Ι"
	}
	return m
}()

func lower(s string) string {
	if value.IsASCII(s) {
		return strings.ToLower(s)
	}
	var b []byte
	cased := func(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }
	ignorable := func(r rune) bool {
		return r == '\'' || r == '.' || r == ':' || r == '·' || r == 0xad || r == '’' || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Lm, r) || unicode.Is(unicode.Sk, r)
	}
	for i := 0; i < len(s); {
		r, n := value.DecodeRune(s[i:])
		switch r {
		case 'İ':
			b = append(b, "i̇"...)
		case 'Σ':
			before, after := false, false
			for j := i; j > 0; {
				p, m := utf8.DecodeLastRuneInString(s[:j])
				j -= m
				if !ignorable(p) {
					before = cased(p)
					break
				}
			}
			for j := i + n; j < len(s); {
				p, m := value.DecodeRune(s[j:])
				j += m
				if !ignorable(p) {
					after = cased(p)
					break
				}
			}
			if before && !after {
				b = append(b, "ς"...)
			} else {
				b = append(b, "σ"...)
			}
		default:
			b = value.AppendRune(b, unicode.ToLower(r))
		}
		i += n
	}
	return string(b)
}

func (iso *Isolate) installString() {
	p := iso.strProto
	empty := str("")
	p.Data, p.Exotic = &empty, true
	mk := func(ctx Ctx, nt V, a []V) (V, error) {
		s := str("")
		if len(a) > 0 {
			if a[0].Kind() == value.KindSymbol && nt.Kind() == kindUndef {
				return str(a[0].Sym().String()), nil
			}
			x, err := ignition.ToStr(ctx, iso, a[0])
			if err != nil {
				return V{}, err
			}
			s = str(x)
		}
		if nt.Kind() == kindUndef {
			return s, nil
		}
		o, err := iso.newFrom(ctx, nt, p)
		if err != nil {
			return V{}, err
		}
		o.Data, o.Exotic = &s, true
		return value.FromObject(o), nil
	}
	c := iso.ctor("String", 1, p, func(ctx Ctx, _ V, a []V) (V, error) { return mk(ctx, V{}, a) }, mk).Own(iso.shapes)
	iso.method(c, "fromCharCode", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		u := make([]uint16, len(a))
		for i, x := range a {
			f, err := ignition.ToNumber(ctx, iso, x)
			if err != nil {
				return V{}, err
			}
			u[i] = uint16(value.ToInt32(f))
		}
		if len(u) == 1 {
			return str(value.UnitString(u[0])), nil
		}
		return str(value.DecodeUTF16(u)), nil
	}).Fn().Quick = func(_ V, a []V) (V, bool) {
		if len(a) != 1 || a[0].Kind() != value.KindSmi || uint32(a[0].Int()) >= 0x80 {
			return V{}, false
		}
		return str(value.UnitString(uint16(a[0].Int()))), true
	}
	iso.method(c, "fromCodePoint", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		var b []byte
		for _, x := range a {
			f, err := ignition.ToNumber(ctx, iso, x)
			if err != nil {
				return V{}, err
			}
			if f != math.Trunc(f) || f < 0 || f > 0x10ffff {
				return V{}, iso.throw("RangeError", "Invalid code point %s", ignition.Describe2(x))
			}
			b = value.AppendRune(b, rune(f))
		}
		return joinParts(true, string(b)), nil
	})
	iso.method(c, "raw", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		r, err := ignition.GetV(ctx, iso, o, "raw")
		if err != nil {
			return V{}, err
		}
		if r, err = ignition.ToObj(iso, r); err != nil {
			return V{}, err
		}
		n, err := ignition.LengthOf(ctx, iso, r)
		if err != nil {
			return V{}, err
		}
		out := ""
		for i := 0; i < n; i++ {
			v, err := ignition.GetIdx(ctx, iso, r, i)
			if err != nil {
				return V{}, err
			}
			s, err := ignition.ToStr(ctx, iso, v)
			if err != nil {
				return V{}, err
			}
			out = value.Concat(out, s)
			if i+1 < n && i+1 < len(a) {
				if s, err = ignition.ToStr(ctx, iso, a[i+1]); err != nil {
					return V{}, err
				}
				out = value.Concat(out, s)
			}
		}
		return str(out), nil
	})

	def := func(name string, n int, f func(ctx Ctx, s V, a []V) (V, error)) V {
		return iso.method(p, name, n, func(ctx Ctx, this V, a []V) (V, error) {
			s, err := iso.thisStr(ctx, this, name)
			if err != nil {
				return V{}, err
			}
			return f(ctx, s, a)
		})
	}
	def("at", 1, func(ctx Ctx, s V, a []V) (V, error) {
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if f < 0 {
			f += float64(s.StrLen())
		}
		if f < 0 || f >= float64(s.StrLen()) {
			return V{}, nil
		}
		return slice(s, int(f), int(f)+1), nil
	})
	unit := func(ctx Ctx, s, x V) (int, uint16, bool, error) {
		f := float64(x.Int())
		if x.Kind() != value.KindSmi {
			var err error
			if f, err = ignition.ToInt(ctx, iso, x); err != nil {
				return 0, 0, false, err
			}
		}
		if f < 0 || f >= float64(s.StrLen()) {
			return 0, 0, false, nil
		}
		u, ok := s.StrUnit(int(f))
		return int(f), u, ok, nil
	}
	def("charAt", 1, func(ctx Ctx, s V, a []V) (V, error) {
		_, u, ok, err := unit(ctx, s, arg(a, 0))
		if !ok {
			return str(""), err
		}
		return str(value.UnitString(u)), nil
	}).Fn().Quick = func(this V, a []V) (V, bool) {
		if this.Kind() != value.KindString || len(a) == 0 || a[0].Kind() != value.KindSmi {
			return V{}, false
		}
		if u, ok := this.StrUnit(int(a[0].Int())); ok && u < 0x80 {
			return str(value.UnitString(u)), true
		}
		return V{}, false
	}
	def("charCodeAt", 1, func(ctx Ctx, s V, a []V) (V, error) {
		_, u, ok, err := unit(ctx, s, arg(a, 0))
		if !ok {
			return value.FromNumber(math.NaN()), err
		}
		return value.Smi(int32(u)), nil
	}).Fn().Quick = func(this V, a []V) (V, bool) {
		if this.Kind() != value.KindString || len(a) == 0 || a[0].Kind() != value.KindSmi {
			return V{}, false
		}
		u, ok := this.StrUnit(int(a[0].Int()))
		return value.Smi(int32(u)), ok
	}
	def("codePointAt", 1, func(ctx Ctx, s V, a []V) (V, error) {
		i, u, ok, err := unit(ctx, s, arg(a, 0))
		if !ok {
			return V{}, err
		}
		if u >= 0xd800 && u < 0xdc00 {
			if v, ok := s.StrUnit(i + 1); ok && v >= 0xdc00 && v < 0xe000 {
				return value.Smi((int32(u)-0xd800)<<10 + int32(v) - 0xdc00 + 0x10000), nil
			}
		}
		return value.Smi(int32(u)), nil
	})
	def("concat", 1, func(ctx Ctx, s V, a []V) (V, error) {
		out := s.Str()
		for _, x := range a {
			t, err := ignition.ToStr(ctx, iso, x)
			if err != nil {
				return V{}, err
			}
			if out = value.Concat(out, t); len(out) > maxStringLen {
				return V{}, iso.throw("RangeError", "Invalid string length")
			}
		}
		return str(out), nil
	})
	// search prepares includes, startsWith and endsWith.
	search := func(name string, f func(s, x V, pos int, has bool) bool) {
		def(name, 1, func(ctx Ctx, s V, a []V) (V, error) {
			re, err := iso.isRegExp(ctx, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			if re {
				return V{}, iso.typeError("First argument to String.prototype.%s must not be a regular expression", name)
			}
			x, err := ignition.ToStr(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			pos, has := 0.0, arg(a, 1).Kind() != kindUndef
			if has {
				if pos, err = ignition.ToInt(ctx, iso, a[1]); err != nil {
					return V{}, err
				}
			}
			return boolv(f(s, str(x), int(min(max(pos, 0), float64(s.StrLen()))), has)), nil
		})
	}
	at := func(s, x V, i int) bool {
		if s.StrASCII() {
			return strings.HasPrefix(s.Str()[i:], x.Str())
		}
		return matchAt(value.UTF16(s.Str()), value.UTF16(x.Str()), i)
	}
	search("endsWith", func(s, x V, pos int, has bool) bool {
		if !has {
			pos = s.StrLen()
		}
		i := pos - x.StrLen()
		return i >= 0 && at(s, x, i)
	})
	search("includes", func(s, x V, pos int, _ bool) bool { return indexIn(s, x, pos) >= 0 })
	def("indexOf", 1, func(ctx Ctx, s V, a []V) (V, error) {
		x, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		pos, err := ignition.ToInt(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		return intv(indexIn(s, str(x), int(min(max(pos, 0), float64(s.StrLen()))))), nil
	})
	def("isWellFormed", 0, func(_ Ctx, s V, _ []V) (V, error) { return boolv(wellFormed(s.Str()) == s.Str()), nil })
	def("lastIndexOf", 1, func(ctx Ctx, s V, a []V) (V, error) {
		x, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		f, err := ignition.ToNumber(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		pos := s.StrLen()
		if !math.IsNaN(f) {
			pos = int(min(max(f, 0), float64(pos)))
		}
		return intv(lastIndexIn(s, str(x), pos)), nil
	})
	def("localeCompare", 1, func(ctx Ctx, s V, a []V) (V, error) {
		x, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		iso.intlWho = "String.prototype.localeCompare"
		return iso.localeCompare(ctx, s.Str(), x, arg(a, 1), arg(a, 2))
	})
	def("normalize", 0, func(ctx Ctx, s V, a []V) (V, error) {
		f := "NFC"
		if x := arg(a, 0); x.Kind() != kindUndef {
			var err error
			if f, err = ignition.ToStr(ctx, iso, x); err != nil {
				return V{}, err
			}
		}
		form, ok := map[string]norm.Form{"NFC": norm.NFC, "NFD": norm.NFD, "NFKC": norm.NFKC, "NFKD": norm.NFKD}[f]
		if !ok {
			return V{}, iso.throw("RangeError", "The normalization form should be one of NFC, NFD, NFKC, NFKD.")
		}
		if s.StrASCII() {
			return s, nil
		}
		return str(form.String(s.Str())), nil
	})
	pad := func(name string, start bool) {
		def(name, 1, func(ctx Ctx, s V, a []V) (V, error) {
			n, err := ignition.ToLength(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			if n <= s.StrLen() {
				return s, nil
			}
			fill := " "
			if x := arg(a, 1); x.Kind() != kindUndef {
				if fill, err = ignition.ToStr(ctx, iso, x); err != nil {
					return V{}, err
				}
			}
			need := n - s.StrLen()
			if need <= 0 || fill == "" {
				return s, nil
			}
			if n > maxStringLen {
				return V{}, iso.throw("RangeError", "Invalid string length")
			}
			f := str(fill)
			l := f.StrLen()
			fs := slice(str(strings.Repeat(fill, need/l+1)), 0, need).Str()
			if start {
				return str(value.Concat(fs, s.Str())), nil
			}
			return str(value.Concat(s.Str(), fs)), nil
		})
	}
	pad("padEnd", false)
	pad("padStart", true)
	def("repeat", 1, func(ctx Ctx, s V, a []V) (V, error) {
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if f < 0 || math.IsInf(f, 0) {
			return V{}, iso.throw("RangeError", "Invalid count value: %s", ignition.Describe2(arg(a, 0)))
		}
		if len(s.Str()) == 0 {
			return s, nil
		}
		if f*float64(len(s.Str())) > maxStringLen {
			return V{}, iso.throw("RangeError", "Invalid string length")
		}
		return joinParts(!s.StrASCII(), strings.Repeat(s.Str(), int(f))), nil
	})
	// viaSymbol hands the call to a method of the argument, as replace does.
	viaSymbol := func(ctx Ctx, this V, name string, sym *value.Symbol, x V, rest ...V) (V, bool, error) {
		if this.IsNullish() {
			return V{}, false, iso.typeError("String.prototype.%s called on null or undefined", name)
		}
		if !x.IsObject() {
			return V{}, false, nil
		}
		if name == "matchAll" || name == "replaceAll" {
			re, err := iso.isRegExp(ctx, x)
			if err != nil {
				return V{}, false, err
			}
			if re {
				fl, err := ignition.GetV(ctx, iso, x, "flags")
				if err != nil {
					return V{}, false, err
				}
				if fl.IsNullish() {
					return V{}, false, iso.typeError("String.prototype.%s called with a non-global RegExp argument", name)
				}
				s, err := ignition.ToStr(ctx, iso, fl)
				if err != nil {
					return V{}, false, err
				}
				if !strings.Contains(s, "g") {
					if name == "replaceAll" {
						return V{}, false, iso.typeError("replaceAll must be called with a global RegExp")
					}
					return V{}, false, iso.typeError("String.prototype.%s called with a non-global RegExp argument", name)
				}
			}
		}
		m, err := ignition.GetMethod(ctx, iso, x, sym.Key)
		if err != nil || m.Kind() == kindUndef {
			return V{}, false, err
		}
		v, err := iso.Call(ctx, m, x, append([]V{this}, rest...))
		return v, true, err
	}
	replace := func(name string, all bool) {
		iso.method(p, name, 2, func(ctx Ctx, this V, a []V) (V, error) {
			x, r := arg(a, 0), arg(a, 1)
			if v, ok, err := viaSymbol(ctx, this, name, value.SymReplace, x, r); ok || err != nil {
				return v, err
			}
			s, err := iso.thisStr(ctx, this, name)
			if err != nil {
				return V{}, err
			}
			pat, err := ignition.ToStr(ctx, iso, x)
			if err != nil {
				return V{}, err
			}
			fn := r.IsCallable()
			rs := ""
			if !fn {
				if rs, err = ignition.ToStr(ctx, iso, r); err != nil {
					return V{}, err
				}
			}
			pv := str(pat)
			l := pv.StrLen()
			var b strings.Builder
			last := 0
			for pos := indexIn(s, pv, 0); pos >= 0; {
				t := rs
				if fn {
					v, err := iso.Call(ctx, r, V{}, []V{pv, intv(pos), s})
					if err != nil {
						return V{}, err
					}
					if t, err = ignition.ToStr(ctx, iso, v); err != nil {
						return V{}, err
					}
				} else if t, err = iso.substitute(ctx, pv, s, pos, nil, V{}, rs); err != nil {
					return V{}, err
				}
				b.WriteString(slice(s, last, pos).Str())
				b.WriteString(t)
				if b.Len() > maxStringLen {
					return V{}, iso.throw("RangeError", "Invalid string length")
				}
				last = pos + l
				if !all {
					break
				}
				pos = indexIn(s, pv, pos+max(l, 1))
			}
			b.WriteString(slice(s, last, s.StrLen()).Str())
			return joinParts(true, b.String()), nil
		})
	}
	replace("replace", false)
	replace("replaceAll", true)
	viaRegExp := func(name string, sym *value.Symbol, flags string) {
		iso.method(p, name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			x := arg(a, 0)
			if v, ok, err := viaSymbol(ctx, this, name, sym, x); ok || err != nil {
				return v, err
			}
			s, err := iso.thisStr(ctx, this, name)
			if err != nil {
				return V{}, err
			}
			re, err := iso.regExpCreate(ctx, x, flags)
			if err != nil {
				return V{}, err
			}
			m, err := ignition.GetV(ctx, iso, re, sym.Key)
			if err != nil {
				return V{}, err
			}
			return iso.Call(ctx, m, re, []V{s})
		})
	}
	viaRegExp("match", value.SymMatch, "")
	viaRegExp("matchAll", value.SymMatchAll, "g")
	viaRegExp("search", value.SymSearch, "")
	def("slice", 2, func(ctx Ctx, s V, a []V) (V, error) {
		n := s.StrLen()
		from, err := iso.relIndex(ctx, arg(a, 0), n, 0)
		if err != nil {
			return V{}, err
		}
		to, err := iso.relIndex(ctx, arg(a, 1), n, n)
		return slice(s, from, to), err
	})
	iso.method(p, "split", 2, func(ctx Ctx, this V, a []V) (V, error) {
		x, lim := arg(a, 0), arg(a, 1)
		if v, ok, err := viaSymbol(ctx, this, "split", value.SymSplit, x, lim); ok || err != nil {
			return v, err
		}
		s, err := iso.thisStr(ctx, this, "split")
		if err != nil {
			return V{}, err
		}
		limit := uint32(math.MaxUint32)
		if lim.Kind() != kindUndef {
			f, err := ignition.ToNumber(ctx, iso, lim)
			if err != nil {
				return V{}, err
			}
			limit = uint32(value.ToInt32(f))
		}
		sep, err := ignition.ToStr(ctx, iso, x)
		if err != nil {
			return V{}, err
		}
		if limit == 0 {
			return iso.array(nil), nil
		}
		if x.Kind() == kindUndef {
			return iso.array([]V{s}), nil
		}
		if s.Str() == "" {
			if sep == "" {
				return iso.array(nil), nil
			}
			return iso.array([]V{s}), nil
		}
		var out []V
		if sep == "" {
			n := min(s.StrLen(), int(limit))
			out = make([]V, n)
			for i := range out {
				out[i] = slice(s, i, i+1)
			}
			return iso.array(out), nil
		}
		sv := str(sep)
		last := 0
		for i := indexIn(s, sv, 0); i >= 0; i = indexIn(s, sv, last) {
			out = append(out, slice(s, last, i))
			if len(out) == int(limit) {
				return iso.array(out), nil
			}
			last = i + sv.StrLen()
		}
		return iso.array(append(out, slice(s, last, s.StrLen()))), nil
	})
	search("startsWith", func(s, x V, pos int, _ bool) bool { return at(s, x, pos) })
	def("substr", 2, func(ctx Ctx, s V, a []V) (V, error) {
		n := s.StrLen()
		from, err := iso.relIndex(ctx, arg(a, 0), n, 0)
		if err != nil {
			return V{}, err
		}
		l := float64(n - from)
		if x := arg(a, 1); x.Kind() != kindUndef {
			f, err := ignition.ToInt(ctx, iso, x)
			if err != nil {
				return V{}, err
			}
			l = min(l, f)
		}
		return slice(s, from, from+int(max(l, 0))), nil
	})
	def("substring", 2, func(ctx Ctx, s V, a []V) (V, error) {
		n := float64(s.StrLen())
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		t := n
		if x := arg(a, 1); x.Kind() != kindUndef {
			if t, err = ignition.ToInt(ctx, iso, x); err != nil {
				return V{}, err
			}
		}
		i, j := int(min(max(f, 0), n)), int(min(max(t, 0), n))
		return slice(s, min(i, j), max(i, j)), nil
	})
	def("toLocaleLowerCase", 0, func(ctx Ctx, s V, a []V) (V, error) {
		l, err := iso.caseLocale(ctx, arg(a, 0))
		if l == "tr" || l == "az" {
			// A capital I with a dot is i, with or without its dot apart.
			return str(lower(strings.NewReplacer("I\u0307", "i", "İ", "i", "I", "ı").Replace(s.Str()))), err
		}
		return str(lower(s.Str())), err
	})
	def("toLocaleUpperCase", 0, func(ctx Ctx, s V, a []V) (V, error) {
		l, err := iso.caseLocale(ctx, arg(a, 0))
		if l == "tr" || l == "az" {
			return str(upper(strings.ReplaceAll(s.Str(), "i", "İ"))), err
		}
		return str(upper(s.Str())), err
	})
	def("toLowerCase", 0, func(_ Ctx, s V, _ []V) (V, error) { return str(lower(s.Str())), nil })
	for _, name := range []string{"toString", "valueOf"} {
		iso.method(p, name, 0, func(_ Ctx, this V, _ []V) (V, error) {
			if this.Kind() == value.KindString {
				return this, nil
			}
			if this.Kind() == value.KindObject && this.Obj().Boxed() != nil && this.Obj().Boxed().Kind() == value.KindString {
				return *this.Obj().Boxed(), nil
			}
			return V{}, iso.typeError("String.prototype.%s requires that 'this' be a String", name)
		})
	}
	def("toUpperCase", 0, func(_ Ctx, s V, _ []V) (V, error) { return str(upper(s.Str())), nil })
	def("toWellFormed", 0, func(_ Ctx, s V, _ []V) (V, error) { return str(wellFormed(s.Str())), nil })
	def("trim", 0, func(_ Ctx, s V, _ []V) (V, error) { return str(value.TrimSpace(s.Str(), true, true)), nil })
	te := def("trimEnd", 0, func(_ Ctx, s V, _ []V) (V, error) { return str(value.TrimSpace(s.Str(), false, true)), nil })
	ts := def("trimStart", 0, func(_ Ctx, s V, _ []V) (V, error) { return str(value.TrimSpace(s.Str(), true, false)), nil })
	p.Define("trimLeft", ts, value.HiddenFlags)
	p.Define("trimRight", te, value.HiddenFlags)
	for _, x := range [][3]string{
		{"anchor", "a", "name"}, {"big", "big"}, {"blink", "blink"}, {"bold", "b"}, {"fixed", "tt"}, {"fontcolor", "font", "color"},
		{"fontsize", "font", "size"}, {"italics", "i"}, {"link", "a", "href"}, {"small", "small"}, {"strike", "strike"}, {"sub", "sub"}, {"sup", "sup"},
	} {
		n := 0
		if x[2] != "" {
			n = 1
		}
		def(x[0], n, func(ctx Ctx, s V, a []V) (V, error) {
			attr := ""
			if x[2] != "" {
				v, err := ignition.ToStr(ctx, iso, arg(a, 0))
				if err != nil {
					return V{}, err
				}
				attr = " " + x[2] + `="` + strings.ReplaceAll(v, `"`, "&quot;") + `"`
			}
			return str("<" + x[1] + attr + ">" + s.Str() + "</" + x[1] + ">"), nil
		})
	}
	ip := iso.newObj(iso.shapes.IterProto)
	iso.symMethod(p, value.SymIterator, "[Symbol.iterator]", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		s, err := iso.thisStr(ctx, this, "[Symbol.iterator]")
		it := iso.newObj(ip)
		it.Data = &stringIter{s: s.Str()}
		return value.FromObject(it), err
	})
	iso.method(ip, "next", 0, func(_ Ctx, this V, _ []V) (V, error) {
		var it *stringIter
		if this.Kind() == value.KindObject {
			it, _ = this.Obj().Data.(*stringIter)
		}
		if it == nil {
			return V{}, iso.incompatible("String Iterator.prototype.next", this)
		}
		if it.i >= len(it.s) {
			return ignition.IterResult(iso, V{}, true), nil
		}
		_, n := value.DecodeRune(it.s[it.i:])
		it.i += n
		return ignition.IterResult(iso, str(it.s[it.i-n:it.i]), false), nil
	})
	iso.tag(ip, "String Iterator")
}

type stringIter struct {
	s string
	i int
}

// wellFormed replaces lone surrogates.
func wellFormed(s string) string {
	if value.IsASCII(s) {
		return s
	}
	var b []byte
	for i := 0; i < len(s); {
		r, n := value.DecodeRune(s[i:])
		i += n
		if r >= 0xd800 && r < 0xe000 {
			r = utf8.RuneError
		}
		b = utf8.AppendRune(b, r)
	}
	return string(b)
}

func (iso *Isolate) installSymbol() {
	p := iso.symProto
	next := func(desc V) (V, error) {
		iso.symbolID++
		s := &value.Symbol{ID: iso.symbolID, NoDesc: desc.Kind() == kindUndef, Desc: desc.Str(), Key: value.SymbolKeyPrefix + indexKey(int(iso.symbolID))}
		return value.FromSymbol(s), nil
	}
	f := iso.ctor("Symbol", 0, p, func(ctx Ctx, _ V, a []V) (V, error) {
		d := arg(a, 0)
		if d.Kind() != kindUndef {
			s, err := ignition.ToStr(ctx, iso, d)
			if err != nil {
				return V{}, err
			}
			d = str(s)
		}
		return next(d)
	}, func(Ctx, V, []V) (V, error) { return V{}, iso.typeError("Symbol is not a constructor") })
	c := f.Own(iso.shapes)
	for _, s := range value.WellKnownSymbols {
		c.Define(s.Desc[len("Symbol."):], value.FromSymbol(s), 0)
	}
	iso.method(c, "for", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		k, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		s := iso.symFor[k]
		if s == nil {
			v, _ := next(str(k))
			s = v.Sym()
			s.Registered = true
			iso.symFor[k] = s
		}
		return value.FromSymbol(s), nil
	})
	iso.method(c, "keyFor", 1, func(_ Ctx, _ V, a []V) (V, error) {
		s := arg(a, 0)
		if s.Kind() != value.KindSymbol {
			return V{}, iso.typeError("%s is not a symbol", ignition.Describe2(s))
		}
		if s.Sym().Registered {
			return str(s.Sym().Desc), nil
		}
		return V{}, nil
	})
	this := func(name string, v V) (V, error) {
		if v.Kind() == value.KindSymbol {
			return v, nil
		}
		if v.Kind() == value.KindObject && v.Obj().Boxed() != nil && v.Obj().Boxed().Kind() == value.KindSymbol {
			return *v.Obj().Boxed(), nil
		}
		return V{}, iso.typeError("%s requires that 'this' be a Symbol", name)
	}
	iso.getter(p, "description", "description", func(_ Ctx, t V, _ []V) (V, error) {
		s, err := this("Symbol.prototype.description", t)
		if err != nil || s.Sym().NoDesc {
			return V{}, err
		}
		return str(s.Sym().Desc), nil
	})
	iso.method(p, "toString", 0, func(_ Ctx, t V, _ []V) (V, error) {
		s, err := this("Symbol.prototype.toString", t)
		if err != nil {
			return V{}, err
		}
		return str(s.Sym().String()), nil
	})
	iso.method(p, "valueOf", 0, func(_ Ctx, t V, _ []V) (V, error) { return this("Symbol.prototype.valueOf", t) })
	p.Define(value.SymToPrimitive.Key, iso.fn("[Symbol.toPrimitive]", 1, func(_ Ctx, t V, _ []V) (V, error) {
		return this("Symbol.prototype [ @@toPrimitive ]", t)
	}), value.Configurable)
	iso.tag(p, "Symbol")
}
