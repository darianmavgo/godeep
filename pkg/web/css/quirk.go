package css

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// In quirks mode some properties take lengths without a unit and colors without a #
// (https://quirks.spec.whatwg.org). Quirky writes such a stylesheet, or the
// declarations of a style attribute, as one in standards mode would be.

var quirkyLengths = map[string]bool{
	"background-position": true, "border-spacing": true, "border-width": true, "border-top-width": true, "border-right-width": true, "border-bottom-width": true, "border-left-width": true,
	"bottom": true, "clip": true, "font-size": true, "height": true, "left": true, "letter-spacing": true, "margin": true, "margin-top": true, "margin-right": true, "margin-bottom": true, "margin-left": true,
	"max-height": true, "max-width": true, "min-height": true, "min-width": true, "padding": true, "padding-top": true, "padding-right": true, "padding-bottom": true, "padding-left": true,
	"right": true, "text-indent": true, "top": true, "vertical-align": true, "width": true, "word-spacing": true,
}

var quirkyColors = map[string]bool{
	"background-color": true, "border-color": true, "border-top-color": true, "border-right-color": true, "border-bottom-color": true, "border-left-color": true, "color": true,
}

// QuirkyValue is the value v of a property as it is meant in quirks mode.
func QuirkyValue(prop, v string) string {
	lengths := quirkyLengths[prop]
	if !lengths && !quirkyColors[prop] || strings.ContainsAny(v, "\"'") {
		return v
	}
	var b strings.Builder
	from, depth, clip := 0, 0, prop == "clip"
	put := func(word string) {
		switch {
		case word == "" || depth > 0 && !clip:
		case lengths && bareNumber(word):
			if f, err := strconv.ParseFloat(word, 64); err == nil && f != 0 {
				word += "px"
			}
		case !lengths:
			if c := quirkyColor(word); c != "" {
				word = c
			}
		}
		b.WriteString(word)
	}
	for i := 0; i <= len(v); i++ {
		if i < len(v) && !isSpace(v[i]) && strings.IndexByte("(),!/", v[i]) < 0 {
			continue
		}
		if i < len(v) && v[i] == '(' { // the name of a function
			b.WriteString(v[from:i])
		} else {
			put(v[from:i])
		}
		if i == len(v) {
			break
		}
		if v[i] == '(' {
			depth++
		} else if v[i] == ')' {
			depth--
		}
		b.WriteByte(v[i])
		from = i + 1
	}
	return b.String()
}

func bareNumber(s string) bool {
	s = strings.TrimLeft(s, "+-")
	dots := 0
	for i := range len(s) {
		if s[i] == '.' {
			dots++
		} else if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != "" && dots < 2 && s[len(s)-1] != '.'
}

// quirkyColor is the color that a word of hexadecimal digits means, "" for none.
func quirkyColor(s string) string {
	digits := 0
	for i := range len(s) {
		c := s[i] | 0x20
		if (s[i] < '0' || s[i] > '9') && (c < 'a' || c > 'f') {
			return ""
		}
		if digits == i && s[i] <= '9' {
			digits++
		}
	}
	if digits > 0 {
		n, err := strconv.Atoi(s[:digits])
		if err != nil || n >= 1000000 {
			return ""
		}
		s = fmt.Sprintf("%06s", strconv.Itoa(n)+s[digits:])
	}
	if len(s) != 3 && len(s) != 6 {
		return ""
	}
	return "#" + s
}

// Quirky is the stylesheet s, or with inline the declarations s, as they are meant in
// quirks mode.
func Quirky(s string, inline bool) string {
	var b strings.Builder
	copied, start, colon, parens := 0, 0, -1, 0
	depth := 0
	if inline {
		depth = 1
	}
	end := func(i int) { // a declaration, or something else, ends
		if colon >= 0 && depth > 0 {
			prop := strings.ToLower(strings.TrimSpace(s[start:colon]))
			if quirkyLengths[prop] || quirkyColors[prop] {
				if v := QuirkyValue(prop, s[colon+1:i]); v != s[colon+1:i] {
					b.WriteString(s[copied : colon+1])
					b.WriteString(v)
					copied = i
				}
			}
		}
		start, colon, parens = i+1, -1, 0
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '/':
			if i+1 < len(s) && s[i+1] == '*' {
				n := strings.Index(s[i+2:], "*/")
				if n < 0 {
					n = len(s)
				}
				if i = i + 3 + n; colon < 0 && strings.TrimSpace(s[start:min(max(start, i-3-n), len(s))]) == "" {
					start = min(i+1, len(s))
				}
			}
		case '(':
			parens++
		case ')':
			parens--
		case ':':
			if colon < 0 && parens <= 0 {
				colon = i
			}
		case ';':
			if parens <= 0 {
				end(i)
			}
		case '{':
			start, colon, parens = i+1, -1, 0
			depth++
		case '}':
			end(i)
			depth--
		}
	}
	if end(len(s)); copied == 0 {
		return s
	}
	return b.String() + s[copied:]
}

// QuirkySheet is what stands behind UserAgent in quirks mode (Blink's quirks.css).
const QuirkySheet = `
img[align="left" i] { margin-right: 3px; }
img[align="right" i] { margin-left: 3px; }
table { white-space: normal; line-height: normal; font-weight: normal; font-size: medium; font-variant: normal; font-style: normal; color: -internal-quirk-inherit; text-align: start; }
input:not([type="image" i]), textarea { box-sizing: border-box; }
form { margin-block-end: 1em; }
li { list-style-position: inside; }
li dir, li menu, li ol, li ul { list-style-position: outside; }
dir dir, dir menu, dir ol, dir ul, dir li, menu dir, menu menu, menu ol, menu ul, menu li,
ol dir, ol menu, ol ol, ol ul, ol li, ul dir, ul menu, ul ol, ul ul, ul li { list-style-position: unset; }
`

// FoldNames has the selectors of b match ids and classes without regard to capital
// letters, as in quirks mode: they get small ones, as elements do in dom.Node.FoldName.
func (b *Block) FoldNames() { b.then(func(b *Block) { foldNames(b.rules) }) }

func foldNames(rules []Rule) {
	for i := range rules {
		rules[i].Sel, rules[i].traced = foldSelector(rules[i].Sel), foldSelector(rules[i].traced)
	}
}

func foldSelector(s Selector) Selector {
	s.Parts = slices.Clone(s.Parts)
	for i := range s.Parts {
		c := &s.Parts[i]
		c.ID, c.Classes, c.Pseudos = dom.SmallName(c.ID), slices.Clone(c.Classes), slices.Clone(c.Pseudos)
		for k := range c.Classes {
			c.Classes[k] = dom.SmallName(c.Classes[k])
		}
		for k := range c.Pseudos {
			p := &c.Pseudos[k]
			p.Args = slices.Clone(p.Args)
			for j := range p.Args {
				p.Args[j] = foldSelector(p.Args[j])
			}
		}
	}
	return s
}
