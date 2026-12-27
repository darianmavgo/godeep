package css

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// FaceDescriptors are what an @font-face rule can say.
var FaceDescriptors = []string{"font-family", "src", "unicode-range", "font-display", "font-stretch", "font-style", "font-variant", "font-weight",
	"font-feature-settings", "font-variation-settings", "ascent-override", "descent-override", "line-gap-override", "size-adjust"}

// FaceValue is the value v of a descriptor of an @font-face rule as Chromium writes it, after
// ParseFontFaceDescriptor in its at_rule_descriptor_parser.cc. ok is false for a bad one.
func FaceValue(name, v string) (text string, ok bool) {
	v = strings.TrimSpace(stripComments(v))
	if v == "" {
		return "", false
	}
	low := strings.ToLower(v)
	words := topFields(low)
	one := func(of ...string) (string, bool) { return low, slices.Contains(of, low) }
	ends := func(read func(string) (string, bool)) (string, bool) {
		if len(words) > 2 {
			return "", false
		}
		out := make([]string, len(words))
		for i, w := range words {
			if out[i], ok = read(w); !ok {
				return "", false
			}
		}
		return strings.Join(out, " "), true
	}
	percent := func(w string) (string, bool) { return numberIn(w, "%", 0, 1e38) }
	switch name {
	case "font-family":
		return faceFamily(v)
	case "src":
		return faceSource(v)
	case "unicode-range":
		return faceRange(low)
	case "font-display":
		return one("auto", "block", "swap", "fallback", "optional")
	case "font-variant":
		if low == "all" {
			return low, true
		}
		var out []string
		for _, w := range splitComma(low) {
			if w = strings.TrimSpace(w); w != "normal" && w != "small-caps" {
				return "", false
			}
			out = append(out, w)
		}
		return strings.Join(out, ", "), true
	case "font-weight":
		if low == "normal" || low == "bold" || low == "auto" {
			return low, true
		}
		return ends(func(w string) (string, bool) { return numberIn(w, "", 1, 1000) })
	case "font-stretch":
		if low == "auto" || stretches[low] != "" {
			return low, true
		}
		return ends(percent)
	case "font-style":
		if words[0] != "oblique" || len(words) == 1 {
			return one("normal", "italic", "oblique", "auto")
		}
		words = words[1:]
		zero := true
		text, ok := ends(func(w string) (string, bool) {
			a, ok := parseAngle(w)
			zero = zero && a == 0
			if !ok || math.Abs(a) > math.Pi/2+1e-9 {
				return "", false
			}
			if strings.HasSuffix(w, ")") {
				return CalcText(w), true
			}
			for _, unit := range []string{"grad", "deg", "rad", "turn"} {
				if strings.HasSuffix(w, unit) {
					return numberIn(w, unit, -1e38, 1e38)
				}
			}
			return "", false
		})
		if ok && zero {
			return "normal", true
		}
		return "oblique " + text, ok
	case "font-feature-settings", "font-variation-settings":
		return FontValue(name, v)
	case "ascent-override", "descent-override", "line-gap-override":
		if low == "normal" {
			return low, true
		}
		return percent(low)
	case "size-adjust":
		return percent(low)
	}
	return "", false
}

// numberIn reads a number with a unit that is from least to most.
func numberIn(w, unit string, least, most float64) (string, bool) {
	if strings.HasSuffix(w, ")") {
		w = CalcText(w) // which its value has no bounds for
		in, ok := strings.CutPrefix(w, "calc(")
		in, percent := strings.CutSuffix(strings.TrimSuffix(in, ")"), "%")
		_, err := strconv.ParseFloat(in, 64)
		return w, ok && err == nil && percent == (unit == "%")
	}
	num, ok := strings.CutSuffix(w, unit)
	if !ok || num == "" || strings.Trim(num, "+-.0123456789e") != "" {
		return "", false
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f < least || f > most {
		return "", false
	}
	return cssNumber(f) + unit, true
}

// wideWords and generics are words that name no font without quotes, generics only in
// font-family.
var (
	wideWords = map[string]bool{"inherit": true, "initial": true, "unset": true, "revert": true, "revert-layer": true, "revert-rule": true, "default": true}
	generics  = map[string]bool{"serif": true, "sans-serif": true, "cursive": true, "fantasy": true, "monospace": true, "system-ui": true, "math": true, "-webkit-body": true}
)

// nameOf reads one string, or words that are a name.
func nameOf(v string) (name string, quoted, ok bool) {
	if v[0] == '"' || v[0] == '\'' {
		text, rest, ok := faceString(v)
		return text, true, ok && strings.TrimSpace(rest) == ""
	}
	var words []string
	for v = strings.TrimSpace(v); v != ""; v = strings.TrimSpace(v) {
		w, n := nameWord(v)
		if n == 0 || n < len(v) && !isSpace(v[n]) && !isSpace(v[n-1]) {
			return "", false, false
		}
		words, v = append(words, w), v[n:]
	}
	return strings.Join(words, " "), false, len(words) > 0
}

// faceString reads the string that s begins with.
func faceString(s string) (text, rest string, ok bool) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\n':
			return "", "", false
		case s[0]:
			return unescape(s[1:i]), s[i+1:], true
		}
	}
	return "", "", false
}

func faceFamily(v string) (string, bool) {
	name, quoted, ok := nameOf(v)
	if !ok || !quoted && (wideWords[strings.ToLower(name)] || generics[strings.ToLower(name)]) {
		return "", false
	}
	if _, n := nameWord(name); n == 0 || n < len(name) || strings.Contains(name, `\`) || (wideWords[strings.ToLower(name)] || generics[strings.ToLower(name)]) {
		return inQuotes(name), true
	}
	return name, true
}

var (
	faceFormats = map[string]bool{"collection": true, "opentype": true, "truetype": true, "woff": true, "woff2": true}
	faceTechs   = map[string]bool{"features-opentype": true, "features-aat": true, "color-colrv0": true, "color-colrv1": true, "color-sbix": true, "color-cbdt": true, "variations": true, "palettes": true}
)

// faceSource leaves out the sources that can't be read.
func faceSource(v string) (string, bool) {
	var out []string
	for _, part := range splitComma(v) {
		if text, ok := faceOneSource(strings.TrimSpace(part)); ok {
			out = append(out, text)
		}
	}
	return strings.Join(out, ", "), len(out) > 0
}

// call cuts name(...) off s.
func call(s, name string) (in, rest string, ok bool) {
	if len(s) <= len(name) || !strings.EqualFold(s[:len(name)], name) || s[len(name)] != '(' {
		return "", s, false
	}
	var quote byte
	depth := 0
	for i := len(name); i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return strings.TrimSpace(s[len(name)+1 : i]), strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return "", s, false
}

func faceOneSource(s string) (string, bool) {
	if in, rest, ok := call(s, "local"); ok {
		if in == "" || rest != "" {
			return "", false
		}
		name, quoted, ok := nameOf(in)
		return "local(" + inQuotes(name) + ")", ok && (quoted || !wideWords[strings.ToLower(name)])
	}
	in, rest, ok := call(s, "url")
	if !ok {
		return "", false
	}
	if in != "" && (in[0] == '"' || in[0] == '\'') {
		text, more, ok := faceString(in)
		if !ok || strings.TrimSpace(more) != "" {
			return "", false
		}
		in = text
	} else if strings.ContainsAny(in, " \t\n\"'(") {
		return "", false
	} else {
		in = unescape(in)
	}
	text := "url(" + inQuotes(in) + ")"
	if f, more, ok := call(rest, "format"); ok {
		if f == "" {
			return "", false
		}
		name, quoted, ok := nameOf(f)
		if !quoted {
			name = strings.ToLower(name)
		}
		if !ok || !faceFormats[strings.ToLower(name)] && !(quoted && slices.Contains([]string{"woff-variations", "truetype-variations", "opentype-variations", "woff2-variations"}, strings.ToLower(name))) {
			return "", false
		}
		text, rest = text+" format("+inQuotes(name)+")", more
	}
	if t, more, ok := call(rest, "tech"); ok {
		var l []string
		for _, w := range strings.Split(strings.ToLower(t), ",") {
			if w = strings.TrimSpace(w); !faceTechs[w] {
				return "", false
			}
			l = append(l, w)
		}
		text, rest = text+" tech("+strings.Join(l, ", ")+")", more
	}
	return text, rest == ""
}

func faceRange(low string) (string, bool) {
	var out []string
	for _, part := range strings.Split(low, ",") {
		part, ok := strings.CutPrefix(strings.TrimSpace(part), "u+")
		if !ok {
			return "", false
		}
		from, to, ranged := strings.Cut(part, "-")
		if !ranged {
			if i := strings.IndexByte(part, '?'); i >= 0 && strings.Trim(part[i:], "?") != "" {
				return "", false
			}
			from, to = strings.ReplaceAll(part, "?", "0"), strings.ReplaceAll(part, "?", "f")
		}
		a, err := strconv.ParseUint(from, 16, 24)
		b, err2 := strconv.ParseUint(to, 16, 24)
		if err != nil || err2 != nil || len(from) > 6 || len(to) > 6 || a > b || b > 0x10FFFF {
			return "", false
		}
		if a == b {
			out = append(out, fmt.Sprintf("U+%X", a))
		} else {
			out = append(out, fmt.Sprintf("U+%X-%X", a, b))
		}
	}
	return strings.Join(out, ", "), true
}

// nameWord is the identifier that s begins with, and how long it is there: 0 if there is none.
func nameWord(s string) (string, int) {
	i := 0
	for i < len(s) {
		if s[i] != '\\' {
			_, n := ident(s[i:])
			if n == 0 {
				break
			}
			i += n
			continue
		}
		n := 1
		for n < 7 && i+n < len(s) && isHex(s[i+n]) {
			n++
		}
		if i+1 == len(s) || s[i+1] == '\n' {
			return "", 0
		}
		if n == 1 {
			n = 2
		} else if i+n < len(s) && isSpace(s[i+n]) {
			n++
		}
		i += n
	}
	start := strings.TrimPrefix(s[:i], "-")
	if start == "" || start[0] >= '0' && start[0] <= '9' {
		return "", 0
	}
	return unescape(s[:i]), i
}
