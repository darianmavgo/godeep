package cldr

import (
	"slices"
	"strconv"
	"strings"
)

// PluralLocale returns a locale for the plural rules of a language, which there
// are more of than of languages with other data. It returns nil if there are
// none.
func PluralLocale(lang string) *Locale {
	t := load()
	m := map[string]string{}
	for _, kind := range []string{"p/", "o/"} {
		if set := t.plurals[kind+lang]; set != "" {
			for _, c := range []string{"zero", "one", "two", "few", "many", "other"} {
				if r, ok := t.plurals[set+"/"+c]; ok {
					m[kind+c] = strings.ReplaceAll(r, "_", " ") + " "
				}
			}
		}
	}
	if len(m) == 0 {
		return nil
	}
	l := &Locale{Name: lang, up: t.locales["root"]}
	l.once[Core].Do(func() { l.m[Core] = m })
	return l
}

// Categories returns the plural categories of a locale, in the order of
// CLDR.
func (l *Locale) Categories(ordinal bool) []string {
	var out []string
	for _, c := range []string{"zero", "one", "two", "few", "many"} {
		if l.rule(c, ordinal) != "" {
			out = append(out, c)
		}
	}
	return append(out, "other")
}

func (l *Locale) rule(cat string, ordinal bool) string {
	k := "p/"
	if ordinal {
		k = "o/"
	}
	// The rules of a language replace all of those of the root.
	for ; l != nil; l = l.up {
		if m := l.chunk(Core); m[k+"other"] != "" || m[k+cat] != "" {
			return strings.TrimSpace(m[k+cat])
		}
	}
	return ""
}

// Plural returns the plural category of a formatted number: its integer
// digits, its fraction digits and its compact exponent.
func (l *Locale) Plural(ip, fp string, exp int, ordinal bool) string {
	for _, c := range []string{"zero", "one", "two", "few", "many"} {
		if r := l.rule(c, ordinal); r != "" && holds(r, ip, fp, exp) {
			return c
		}
	}
	return "other"
}

func holds(rule, ip, fp string, exp int) bool {
	if exp > 0 { // the digits of the number that is meant
		for range exp {
			d := "0"
			if fp != "" {
				d, fp = fp[:1], fp[1:]
			}
			ip += d
		}
	}
	for range -exp {
		d := "0"
		if n := len(ip); n > 0 {
			ip, d = ip[:n-1], ip[n-1:]
		}
		fp = d + fp
	}
	ip = strings.TrimLeft(ip, "0")
	small := ip // enough digits for any rule
	if len(small) > 15 {
		small = "1" + small[len(small)-14:]
	}
	i, _ := strconv.Atoi(small)
	f, _ := strconv.Atoi(fp[:min(len(fp), 15)])
	tt := strings.TrimRight(fp, "0")
	t, _ := strconv.Atoi(tt[:min(len(tt), 15)])
	for or := range strings.SplitSeq(rule, " or ") {
		ok := true
		for and := range strings.SplitSeq(or, " and ") {
			w := strings.Fields(and) // operand [% n] (= | !=) list
			if len(w) < 3 {
				ok = false
				break
			}
			v, whole := 0, true
			switch w[0] {
			case "n":
				v, whole = i, tt == ""
			case "i":
				v = i
			case "v":
				v = len(fp)
			case "w":
				v = len(tt)
			case "f":
				v = f
			case "t":
				v = t
			case "c", "e":
				v = exp
			}
			w = w[1:]
			if w[0] == "%" {
				m, _ := strconv.Atoi(w[1])
				v %= m
				w = w[2:]
			}
			in := whole && slices.ContainsFunc(strings.Split(strings.Join(w[1:], ""), ","), func(r string) bool {
				a, b, ok := strings.Cut(r, "..")
				if !ok {
					b = a
				}
				lo, _ := strconv.Atoi(a)
				hi, _ := strconv.Atoi(b)
				return v >= lo && v <= hi
			})
			if in != (w[0] == "=") {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}
