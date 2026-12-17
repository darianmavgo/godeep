package speech

import (
	"strings"
	"unicode"
)

// Words is text as it is said: numbers, signs and names of letters as
// words, with "," "." and "?" where the voice pauses.
func Words(text string) []string {
	var out []string
	rs := []rune(text)
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsDigit(r):
			j := i
			for j < len(rs) && (unicode.IsDigit(rs[j]) || rs[j] == ',' && j+3 < len(rs) && unicode.IsDigit(rs[j+1]) && unicode.IsDigit(rs[j+2]) && unicode.IsDigit(rs[j+3])) {
				j++
			}
			out = append(out, number(strings.ReplaceAll(string(rs[i:j]), ",", ""))...)
			i = j
			if i+1 < len(rs) && rs[i] == '.' && unicode.IsDigit(rs[i+1]) {
				out = append(out, "point")
				for i++; i < len(rs) && unicode.IsDigit(rs[i]); i++ {
					out = append(out, digits[rs[i]-'0'])
				}
			}
		case r < 0x80 && unicode.IsLetter(r) || r == '\'':
			j := i
			for j < len(rs) && (rs[j] < 0x80 && unicode.IsLetter(rs[j]) || rs[j] == '\'') {
				// MacBook, GoDeep: a capital inside begins another word
				if j > i && unicode.IsUpper(rs[j]) && unicode.IsLower(rs[j-1]) {
					break
				}
				j++
			}
			out = append(out, spoken(string(rs[i:j]))...)
			i = j
		default:
			if w := signs[r]; w != "" {
				if len(out) > 0 || !strings.Contains(",.?", w) {
					if n := len(out); n == 0 || out[n-1] != w || w != "," && w != "." {
						out = append(out, strings.Fields(w)...)
					}
				}
			}
			i++
		}
	}
	return out
}

var signs = map[rune]string{
	',': ",", ';': ",", ':': ",", '(': ",", ')': ",", '—': ",", '·': ",", '\n': ".", '.': ".", '!': ".", '?': "?",
	'%': "percent", '&': "and", '+': "plus", '=': "equals", '@': "at", '/': "slash", '$': "dollar", '×': "by", '#': "number", '°': "degrees", '>': "greater", '<': "less",
}

var digits = [10]string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
var teens = [10]string{"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
var tens = [10]string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}

// number says a whole number; long ones, and ones with a zero in front,
// digit by digit.
func number(s string) []string {
	var out []string
	if len(s) > 9 || len(s) > 1 && s[0] == '0' {
		for _, c := range s {
			if c < '0' || c > '9' {
				continue
			}
			out = append(out, digits[c-'0'])
		}
		return out
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return nil
		}
		n = n*10 + int(c-'0')
	}
	if n == 0 {
		return []string{"zero"}
	}
	var say func(n int)
	say = func(n int) {
		switch {
		case n >= 1_000_000:
			say(n / 1_000_000)
			out = append(out, "million")
			n %= 1_000_000
		case n >= 1000:
			say(n / 1000)
			out = append(out, "thousand")
			n %= 1000
		case n >= 100:
			out = append(out, digits[n/100], "hundred")
			n %= 100
		case n >= 20:
			out = append(out, tens[n/10])
			n %= 10
		case n >= 10:
			out = append(out, teens[n-10])
			return
		case n > 0:
			out = append(out, digits[n])
			return
		}
		if n > 0 {
			say(n)
		}
	}
	say(n)
	return out
}

// spoken is one written word as words: itself, or its letters' names if it
// can't be said (ssh, CPU).
func spoken(w string) []string {
	low := strings.Trim(strings.ToLower(w), "'")
	if low == "" {
		return nil
	}
	if _, ok := words[low]; ok {
		return []string{low}
	}
	spell := !strings.ContainsAny(low, "aeiouy") || len(low) <= 3 && len(low) > 1 && w == strings.ToUpper(w)
	if !spell {
		return []string{low}
	}
	var out []string
	for _, c := range low {
		if c >= 'a' && c <= 'z' {
			out = append(out, string(c)+"#")
		}
	}
	return out
}
