package v8

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"godeep/pkg/web/v8/value"
)

// The upper and lower case of the languages that have rules of their own
// (Unicode's SpecialCasing.txt; ICU's ustrcase.cpp for Greek).

func cased(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }

func caseIgnorable(r rune) bool {
	return r == '\'' || r == '.' || r == ':' || r == '·' || r == 0xad || r == '’' || unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// casedNext says whether the next character of s that counts is a letter with case.
func casedNext(s string) bool {
	for len(s) > 0 {
		r, n := value.DecodeRune(s)
		if s = s[n:]; !caseIgnorable(r) {
			return cased(r)
		}
	}
	return false
}

func casedBefore(s string) bool {
	for len(s) > 0 {
		r, n := utf8.DecodeLastRuneInString(s)
		if s = s[:len(s)-n]; !caseIgnorable(r) {
			return cased(r)
		}
	}
	return false
}

func lowerIn(lang, s string) string {
	switch lang {
	case "tr", "az":
		// A capital I with a dot is i, with or without its dot apart.
		var b strings.Builder
		for len(s) > 0 {
			i := strings.IndexAny(s, "Iİ")
			if i < 0 {
				break
			}
			b.WriteString(s[:i])
			if s = s[i:]; s[0] != 'I' {
				b.WriteByte('i')
				s = s[len("İ"):]
				continue
			}
			s = s[1:]
			if a, at := accentAbove(s); a == 0x307 {
				b.WriteByte('i')
				b.WriteString(s[:at])
				s = s[at+2:]
			} else {
				b.WriteString("ı")
			}
		}
		s = b.String() + s
	case "lt":
		return lowerLithuanian(s)
	}
	return lower(s)
}

func upperIn(lang, s string) string {
	switch lang {
	case "tr", "az":
		s = strings.ReplaceAll(s, "i", "İ")
	case "el":
		return upperGreek(s)
	case "lt":
		return upperLithuanian(s)
	}
	return upper(s)
}

// accentAbove says whether the letter before s has an accent above it, and
// where the marks before that accent end.
func accentAbove(s string) (rune, int) {
	for i, r := range s {
		switch norm.NFD.PropertiesString(s[i:]).CCC() {
		case 0:
			return 0, 0
		case 230:
			return r, i
		}
	}
	return 0, 0
}

// lowerLithuanian keeps the dot of i and j under accents.
func lowerLithuanian(s string) string {
	if value.IsASCII(s) {
		return lower(s)
	}
	var b strings.Builder
	for i, r := range s {
		switch r {
		case 'I', 'J', 'Į':
			b.WriteRune(r)
			if a, _ := accentAbove(s[i+utf8.RuneLen(r):]); a != 0 {
				b.WriteRune(0x307)
			}
		case 'Ì':
			b.WriteString("i\u0307\u0300")
		case 'Í':
			b.WriteString("i\u0307\u0301")
		case 'Ĩ':
			b.WriteString("i\u0307\u0303")
		default:
			_, n := value.DecodeRune(s[i:])
			b.WriteString(s[i : i+n])
		}
	}
	return lower(b.String())
}

// upperLithuanian takes that dot away again.
func upperLithuanian(s string) string {
	if value.IsASCII(s) {
		return upper(s)
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := value.DecodeRune(s)
		b.WriteString(s[:n])
		s = s[n:]
		if unicode.Is(unicode.Soft_Dotted, r) {
			if a, at := accentAbove(s); a == 0x307 {
				b.WriteString(s[:at])
				s = s[at+2:]
			}
		}
	}
	return upper(b.String())
}

// upperGreek writes capitals without accents, as Greek does: a vowel that
// told i or y apart by its accent gives them a dialytika, and the word "ή"
// keeps its accent.
func upperGreek(s string) string {
	var b []byte
	const none, joined, apart = 0, 1, 2 // how the last vowel had its accent
	last := none
	for i := 0; i < len(s); {
		r, n := value.DecodeRune(s[i:])
		if !unicode.Is(unicode.Greek, r) || !cased(r) {
			end := i + n
			b = append(b, upper(s[i:end])...)
			i, last = end, none
			continue
		}
		d := []rune(norm.NFD.String(string(r)))
		up := unicode.ToUpper(d[0])
		vowel := strings.ContainsRune("ΑΕΗΙΟΥΩ", up)
		accent, dialytika, iota := false, none, 0
		mark := func(m rune, how int) bool {
			switch m {
			case 0x300, 0x301, 0x302, 0x303, 0x311, 0x342:
				accent = true
			case 0x308:
				dialytika = max(dialytika, how)
			case 0x344:
				accent, dialytika = true, max(dialytika, how)
			case 0x345:
				iota++
			case 0x304, 0x306, 0x313, 0x314, 0x343:
			default:
				return false
			}
			return true
		}
		for _, m := range d[1:] {
			mark(m, joined)
		}
		joinedAccent, joinedDialytika := accent, dialytika == joined
		if last != none && (up == 'Ι' || up == 'Υ') {
			joinedDialytika = joinedDialytika || last == joined
			dialytika = max(dialytika, last)
		}
		end := i + n
		for end < len(s) {
			m, n := value.DecodeRune(s[end:])
			if !mark(m, apart) {
				break
			}
			end += n
		}
		last = none
		if vowel && accent && dialytika == none {
			if last = apart; joinedAccent {
				last = joined
			}
		}
		tonos := false
		switch {
		case up == 'Η' && accent && iota == 0 && !casedBefore(s[:i]) && !casedNext(s[end:]):
			if joinedAccent {
				up = 'Ή'
			} else {
				tonos = true
			}
		case joinedDialytika && up == 'Ι':
			up, dialytika = 'Ϊ', none
		case joinedDialytika && up == 'Υ':
			up, dialytika = 'Ϋ', none
		}
		b = utf8.AppendRune(b, up)
		if dialytika != none {
			b = utf8.AppendRune(b, 0x308)
		}
		if tonos {
			b = utf8.AppendRune(b, 0x301)
		}
		b = append(b, slices.Repeat([]byte("Ι"), iota)...)
		i = end
	}
	return string(b)
}
