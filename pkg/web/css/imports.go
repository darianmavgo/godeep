package css

import (
	"strconv"
	"strings"
	"sync/atomic"
)

// Import is an @import rule.
type Import struct {
	URL         string // as it is written
	Layered     bool   // with layer or layer(name)
	Layer       string // the name, or ""
	Conditional bool   // with supports()
	Supports    string // what is in it
	Supported   bool   // it holds, or there is none
	Media       string
	// What url() says of the request.
	CrossOrigin, Integrity, ReferrerPolicy string
	modifiers                              string
}

// ImportHead cuts off the head of a sheet that has @import rules in it: the rules
// that may come before and between them, without comments. rest is what follows,
// where an @import counts for nothing. Without any import the whole sheet is rest.
func ImportHead(text string) (head []string, rest string) {
	if !hasImport(text) {
		return nil, text
	}
	s := stripComments(text)
	head, _, last := importHead(s)
	if head == nil {
		return nil, text
	}
	return head, s[last:]
}

// ImportPlaces are where the @import rules of ImportHead(text) are in text.
func ImportPlaces(text string) []int {
	if !hasImport(text) {
		return nil
	}
	_, at, _ := importHead(stripComments(text))
	// A comment has become one space.
	for n, i, gone := 0, 0, 0; n < len(at) && i < len(text); {
		if i-gone == at[n] {
			at[n] = i
			n++
		}
		if strings.HasPrefix(text[i:], "/*") {
			long := strings.Index(text[i+2:], "*/") + 4
			if long < 4 {
				break
			}
			i, gone = i+long, gone+long-1
			continue
		}
		i++
	}
	return at
}

// importHead is ImportHead for a sheet without comments: also where the imports are, and
// where the last one ends.
func importHead(s string) (head []string, places []int, last int) {
	imports := 0
	for i := 0; i < len(s); {
		if isSpace(s[i]) {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], "<!--") || strings.HasPrefix(s[i:], "-->") {
			i += 3
			if s[i-3] == '<' {
				i++
			}
			continue
		}
		end, block := ruleEnd(s, i)
		rule := trimCSS(s[i:end])
		if rule[0] != '@' {
			if block && knownPseudos(rule[:strings.IndexByte(rule, '{')]) && rule[0] != '}' {
				break
			}
			i = end
			continue
		}
		name, _ := ident(rule[1:])
		name = strings.ToLower(name)
		if name == "import" {
			if _, ok := ParseImport(rule); ok {
				head = append(head, rule)
				last, imports = end, len(head)
				places = append(places, i)
			}
		} else if name == "layer" && !block && imports == 0 {
			head = append(head, rule)
		} else if name != "charset" && atRules[name] {
			break
		}
		i = end
	}
	if imports == 0 {
		return nil, nil, 0
	}
	return head[:imports], places, last
}

// atRules are those that end the head of a sheet.
var atRules = map[string]bool{"namespace": true, "media": true, "supports": true, "container": true, "layer": true, "font-face": true,
	"font-feature-values": true, "font-palette-values": true, "keyframes": true, "-webkit-keyframes": true, "page": true, "property": true,
	"counter-style": true, "scope": true, "starting-style": true, "view-transition": true, "position-try": true, "function": true}

func hasImport(s string) bool {
	for {
		i := strings.IndexByte(s, '@')
		if i < 0 {
			return false
		}
		if s = s[i+1:]; len(s) > 6 && strings.EqualFold(s[:6], "import") {
			return true
		}
	}
}

// ruleEnd is where the rule at i ends, and whether it has a block.
func ruleEnd(s string, i int) (end int, block bool) {
	at := s[i] == '@'
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '(':
			i = closeAt(s, i, ')')
		case ';':
			if at {
				return i + 1, false
			}
		case '{':
			_, end = readBlock(s, i)
			return end, true
		}
	}
	return len(s), false
}

// ParseImport reads an @import rule. ok is false if it isn't one.
func ParseImport(rule string) (im Import, ok bool) {
	s := trimCSS(stripComments(rule))
	if len(s) < 7 || !strings.EqualFold(s[:7], "@import") {
		return im, false
	}
	if n, _ := ident(s[1:]); len(n) != 6 {
		return im, false
	}
	if end, block := ruleEnd(s, 0); block || end != len(s) {
		return im, false
	}
	s = trimCSS(strings.TrimSuffix(s[7:], ";"))
	switch {
	case s == "":
		return im, false
	case s[0] == '"' || s[0] == '\'':
		end := skipString(s, 0)
		if end < 2 || s[end-1] != s[0] {
			return im, false
		}
		im.URL, s = unescape(s[1:end-1]), s[end:]
	case len(s) > 4 && strings.EqualFold(s[:4], "url("):
		end := closeAt(s, 3, ')')
		if end == len(s) {
			return im, false
		}
		in := trimCSS(s[4:end])
		s = s[end+1:]
		if in != "" && (in[0] == '"' || in[0] == '\'') {
			n := skipString(in, 0)
			if n < 2 || in[n-1] != in[0] || !im.modify(trimCSS(in[n:])) {
				return im, false
			}
			im.URL = unescape(in[1 : n-1])
		} else if strings.ContainsAny(in, " \t\n\r\f\"'(") {
			return im, false
		} else {
			im.URL = unescape(in)
		}
	default:
		return im, false
	}
	s = trimCSS(s)
	if name, n := ident(s); strings.EqualFold(name, "layer") {
		if n == len(s) || s[n] != '(' {
			im.Layered, s = true, trimCSS(s[n:])
		} else if end := closeAt(s, n, ')'); end < len(s) {
			if l := trimCSS(s[n+1 : end]); layerName(l) {
				im.Layered, im.Layer, s = true, l, trimCSS(s[end+1:])
			}
		}
	}
	im.Supported = true
	if name, n := ident(s); strings.EqualFold(name, "supports") && n < len(s) && s[n] == '(' {
		end := closeAt(s, n, ')')
		if end == len(s) {
			return im, false
		}
		im.Conditional, im.Supports = true, trimCSS(s[n+1:end])
		if !supportsText(im.Supports) {
			return im, false
		}
		im.Supported = Supports == nil || Supports(im.Supports)
		s = trimCSS(s[end+1:])
	}
	im.Media = lowerWords(s)
	return im, true
}

// supportsText reports whether s can be in supports(): a declaration, or conditions in
// parentheses.
func supportsText(s string) bool {
	if name, n := ident(s); name != "" && strings.HasPrefix(trimCSS(s[n:]), ":") {
		return true
	}
	for s = trimCSS(s); ; {
		name, n := ident(s)
		if strings.EqualFold(name, "not") {
			s = trimCSS(s[n:])
			name, n = ident(s)
		}
		if n == len(s) || s[n] != '(' {
			return false
		}
		end := closeAt(s, n, ')')
		if end == len(s) {
			return false
		}
		if s = trimCSS(s[end+1:]); s == "" {
			return true
		}
		if name, n = ident(s); !strings.EqualFold(name, "and") && !strings.EqualFold(name, "or") {
			return false
		}
		s = trimCSS(s[n:])
	}
}

// layerName reports whether s is the name of a layer, such as a.b.
func layerName(s string) bool {
	for _, part := range strings.Split(s, ".") {
		if _, n := ident(part); n == 0 || n != len(part) || part[0] >= '0' && part[0] <= '9' {
			return false
		}
	}
	return true
}

// lowerWords is a media query as scripts read it.
func lowerWords(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, " :", ":"), ": ", ":"), ":", ": ")
}

// modify reads what follows the address in url().
func (im *Import) modify(s string) bool {
	im.modifiers = ""
	for s != "" {
		name, n := ident(s)
		if n == len(s) || s[n] != '(' {
			return false
		}
		end := closeAt(s, n, ')')
		if end == len(s) {
			return false
		}
		arg := trimCSS(s[n+1 : end])
		s = trimCSS(s[end+1:])
		switch name = strings.ToLower(name); name {
		case "cross-origin":
			arg = strings.ToLower(arg)
			if im.CrossOrigin != "" || arg != "anonymous" && arg != "use-credentials" {
				return false
			}
			im.CrossOrigin = arg
		case "integrity":
			if im.Integrity != "" || len(arg) < 2 || arg[0] != '"' && arg[0] != '\'' || skipString(arg, 0) != len(arg) {
				return false
			}
			im.Integrity = unescape(arg[1 : len(arg)-1])
			arg = quoted(im.Integrity)
		case "referrer-policy":
			arg = strings.ToLower(arg)
			if im.ReferrerPolicy != "" {
				return false
			}
			switch arg {
			case "no-referrer", "no-referrer-when-downgrade", "same-origin", "origin", "strict-origin", "origin-when-cross-origin", "strict-origin-when-cross-origin", "unsafe-url":
			default:
				return false
			}
			im.ReferrerPolicy = arg
		default:
			return false
		}
		im.modifiers += " " + name + "(" + arg + ")"
	}
	return true
}

func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// String is the rule as scripts read it.
func (im Import) String() string {
	s := "@import url(" + quoted(im.URL) + im.modifiers + ")"
	if im.Layered {
		s += " layer"
		if im.Layer != "" {
			s += "(" + im.Layer + ")"
		}
	}
	if im.Conditional {
		s += " supports(" + im.Supports + ")"
	}
	if im.Media != "" {
		s += " " + im.Media
	}
	return s + ";"
}

// Around is what a sheet is in: the media query and the layer of the @import rule
// that it is there for. Either may be "".
type Around struct{ Media, Layer string }

var importLayers atomic.Int64

// ImportLayer is the name of the layer of an @import rule with only the word layer,
// which no other has. It can be in the text of a sheet.
func ImportLayer() string { return "-import-layer-" + strconv.FormatInt(importLayers.Add(1), 10) }

// NewBlockIn is NewBlock for a sheet in others, the outermost first.
func NewBlockIn(text string, origin Origin, in []Around) *Block {
	b := NewBlock(text, origin)
	for i := len(in) - 1; i >= 0; i-- {
		a := in[i]
		if a.Layer != "" {
			b.then(func(b *Block) {
				for k := range b.rules {
					if r := &b.rules[k]; r.Layer != "" {
						r.Layer = a.Layer + "." + r.Layer
					} else {
						r.Layer = a.Layer
					}
				}
				b.rules = append([]Rule{{ruleText: &ruleText{Layer: a.Layer}, Origin: origin}}, b.rules...)
			})
			b.Text = "@layer " + a.Layer + " {" + b.Text + "\n}"
		}
		if a.Media == "" {
			continue
		}
		b.then(func(b *Block) {
			for k := range b.rules {
				if r := &b.rules[k]; r.Media != "" {
					r.Media = a.Media + mediaWithin + r.Media
				} else {
					r.Media = a.Media
				}
			}
		})
		b.Text = "@media " + a.Media + " {" + b.Text + "\n}"
	}
	return b
}

func trimCSS(s string) string { return strings.Trim(s, " \t\n\r\f") }
