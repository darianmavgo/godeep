package css

import (
	"math"
	"strconv"
	"strings"
)

// FontFace is an @font-face rule: a font a page brings along.
type FontFace struct {
	Family               string  // in lower case
	Name                 string  // as it is written
	MinWeight, MaxWeight int     // the same unless the font is variable
	AnyWeight            bool    // nothing is said of it: those that a variable font has
	AnyStyle             bool    // the same of its style
	MinSlope, MaxSlope   float64 // how far it leans, in degrees
	Axes                 string  // font-variation-settings
	Stretch              string  // font-stretch as it is written
	Display              string  // font-display, "" if it is auto
	MinWide, MaxWide     float64 // font-stretch in percent, 0: nothing is said
	Italic               bool
	URLs                 []string  // of the formats we read, in order of preference
	Ranges               [][2]rune // the characters it is for; none: all
}

// FontFaces returns the @font-face rules of a stylesheet that apply now:
// media evaluates a media query.
func FontFaces(sheet string, media func(string) bool) []FontFace {
	if !strings.Contains(strings.ToLower(sheet), "@font-face") {
		return nil
	}
	return fontFaces(stripComments(sheet), media)
}

func fontFaces(s string, media func(string) bool) []FontFace {
	var out []FontFace
	for i := 0; i < len(s); {
		k := i
		for k < len(s) && s[k] != '{' && s[k] != ';' {
			if s[k] == '\\' {
				k++
			} else if s[k] == '"' || s[k] == '\'' { // a string, as in @import "a;b"
				if end := strings.IndexByte(s[k+1:], s[k]); end >= 0 {
					k += end + 1
				}
			}
			k++
		}
		if k >= len(s) {
			break
		}
		if s[k] == ';' {
			i = k + 1
			continue
		}
		head := strings.TrimSpace(s[i:k])
		body, after := readBlock(s, k)
		i = after
		if !strings.HasPrefix(head, "@") {
			continue
		}
		name, n := ident(head[1:])
		switch strings.ToLower(name) {
		case "font-face":
			if f, ok := parseFontFace(body); ok {
				out = append(out, f)
			}
		case "media":
			if media(strings.TrimSpace(head[1+n:])) {
				out = append(out, fontFaces(body, media)...)
			}
		case "layer", "supports", "starting-style":
			out = append(out, fontFaces(body, media)...)
		}
	}
	return out
}

func parseFontFace(body string) (FontFace, bool) {
	f := FontFace{MinWeight: 400, MaxWeight: 400, AnyWeight: true, AnyStyle: true}
	for _, d := range splitSemi(body) {
		k, v, _ := strings.Cut(d, ":")
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "font-family":
			f.Name = unescape(strings.Trim(v, `"'`))
			f.Family = strings.ToLower(f.Name)
		case "font-style":
			v = strings.ToLower(v)
			f.Italic = strings.HasPrefix(v, "italic") || strings.HasPrefix(v, "oblique")
			w := strings.Fields(v)
			if f.AnyStyle = len(w) == 0 || w[0] == "auto"; f.Italic {
				f.MinSlope, f.MaxSlope = 14, 14
			}
			if len(w) > 1 {
				from, ok := parseAngle(w[1])
				to, ok2 := parseAngle(w[len(w)-1])
				if ok && ok2 {
					f.MinSlope, f.MaxSlope = min(from, to)*180/math.Pi, max(from, to)*180/math.Pi
				}
			}
		case "font-weight":
			if w := strings.Fields(strings.ToLower(v)); len(w) > 0 {
				f.AnyWeight = w[0] == "auto"
				f.MinWeight = faceWeight(w[0])
				f.MaxWeight = max(faceWeight(w[len(w)-1]), f.MinWeight)
			}
		case "font-stretch":
			if w := strings.Fields(v); len(w) > 0 {
				from, ok := fontWide(w[0])
				to, ok2 := fontWide(w[len(w)-1])
				if ok && ok2 {
					f.MinWide, f.MaxWide, f.Stretch = min(from, to), max(from, to), v
				}
			}
		case "font-variation-settings":
			if tags, values, ok := fontAxes(v); ok {
				f.Axes = axesText(tags, values)
			}
		case "unicode-range":
			f.Ranges = unicodeRanges(v)
		case "font-display":
			switch v = strings.ToLower(v); v {
			case "block", "swap", "fallback", "optional":
				f.Display = v
			}
		case "src":
			f.URLs = fontURLs(v)
		}
	}
	return f, f.Family != "" && len(f.URLs) > 0
}

// ParseFontFace reads the descriptors of the FontFace family that a script
// makes, and reports whether its src can be read.
func ParseFontFace(family, descriptors string) (FontFace, bool) {
	f, _ := parseFontFace(descriptors)
	f.Name = strings.Trim(strings.TrimSpace(family), `"'`)
	f.Family = strings.ToLower(f.Name)
	return f, len(f.URLs) > 0
}

// ParseFont reads what a font shorthand says of the font to take.
func ParseFont(font string) (family string, weight int, italic, ok bool) {
	var order int
	var decls []Decl
	expandFont(font, false, &order, &decls)
	for _, d := range decls {
		switch d.Prop {
		case "font-family":
			family = d.Value
		case "font-weight":
			weight = faceWeight(d.Value)
		case "font-style":
			italic = d.Value != "normal"
		}
	}
	return family, weight, italic, family != ""
}

func faceWeight(s string) int {
	if s == "bold" {
		return 700
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil && n >= 1 && n <= 1000 {
		return int(n)
	}
	return 400
}

// LocalFont is what a source of a font begins with that is the name of an installed one.
const LocalFont = "\x00local:"

// fontURLs lists the sources of a src descriptor that can be read, and installed fonts, without
// Embedded OpenType and SVG.
func fontURLs(src string) []string {
	var out []string
	for _, part := range splitComma(src) {
		low := strings.ToLower(part)
		if in, ok := strings.CutPrefix(strings.TrimSpace(low), "local("); ok && strings.HasSuffix(in, ")") {
			name := strings.TrimSpace(part)
			name = strings.TrimSpace(name[len("local(") : len(name)-1])
			if quoted := strings.Trim(name, "\"'"); quoted == name {
				name = strings.Join(strings.Fields(name), " ")
			} else {
				name = quoted
			}
			if name != "" {
				out = append(out, LocalFont+unescape(name))
			}
			continue
		}
		i := strings.Index(low, "url(")
		if i < 0 {
			continue
		}
		u, rest := strings.TrimSpace(part[i+4:]), ""
		if u != "" && (u[0] == '"' || u[0] == '\'') {
			end := strings.IndexByte(u[1:], u[0])
			if end < 0 {
				continue
			}
			u, rest = u[1:1+end], u[2+end:]
		} else if u, rest, _ = strings.Cut(u, ")"); u == "" {
			continue
		}
		rest = strings.ToLower(rest)
		path, _, _ := strings.Cut(strings.ToLower(u), "?")
		path, _, _ = strings.Cut(path, "#")
		if strings.Contains(rest, "svg") || strings.Contains(rest, "embedded-opentype") || !strings.HasPrefix(path, "data:") && (strings.HasSuffix(path, ".svg") || strings.HasSuffix(path, ".eot")) {
			continue
		}
		out = append(out, strings.TrimSpace(u))
	}
	return out
}

// splitComma splits at commas outside strings and parentheses.
func splitComma(s string) []string {
	var out []string
	start, depth := 0, 0
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth <= 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func unicodeRanges(v string) [][2]rune {
	var out [][2]rune
	for _, part := range strings.Split(v, ",") {
		part = strings.ToUpper(strings.TrimSpace(part))
		part, ok := strings.CutPrefix(part, "U+")
		if !ok {
			continue
		}
		from, to, ranged := strings.Cut(part, "-")
		if !ranged {
			from, to = strings.ReplaceAll(part, "?", "0"), strings.ReplaceAll(part, "?", "F")
		}
		a, err1 := strconv.ParseUint(from, 16, 21)
		b, err2 := strconv.ParseUint(to, 16, 21)
		if err1 == nil && err2 == nil && a <= b {
			out = append(out, [2]rune{rune(a), rune(b)})
		}
	}
	return out
}

// unescape resolves the escapes of a CSS string: \f002 is one character.
func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		n := 0
		for n < 6 && i+1+n < len(s) && isHex(s[i+1+n]) {
			n++
		}
		if n == 0 { // the next character as it is; a line break goes
			if i+1 < len(s) && s[i+1] != '\n' {
				b.WriteByte(s[i+1])
			}
			i++
			continue
		}
		v, _ := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
		if v == 0 || v > 0x10ffff || v >= 0xd800 && v < 0xe000 {
			v = 0xfffd
		}
		b.WriteRune(rune(v))
		i += n
		if i+1 < len(s) && isSpace(s[i+1]) {
			i++ // ends the escape
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
