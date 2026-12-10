package template

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"godeep/internal/ctxtmpl"
)

// XAML is a known-safe XAML fragment, written as is into element content
// (as html/template's HTML). Don't use it for data: a value from outside
// in an XAML can rewrite the document. In an attribute it is escaped
// like any other value.
type XAML string

// The lexical states between actions (ctxtmpl.State; 0 is element text).
const (
	stText    ctxtmpl.State = iota
	stTag                   // inside <Name ...> between attributes
	stDQStart               // just inside a "..." attribute value
	stDQ                    // further along in it
	stSQStart
	stSQ
	stComment // <!-- -->
	stCDATA   // <![CDATA[ ]]>
	stPI      // <? ?>
)

var lang = ctxtmpl.Lang{
	Name: "xaml",
	Next: next,
	Escaper: func(s ctxtmpl.State) (string, error) {
		switch s {
		case stText:
			return "_xaml_text", nil
		case stDQStart, stSQStart:
			return "_xaml_attr_start", nil
		case stDQ, stSQ:
			return "_xaml_attr", nil
		case stTag:
			return "", fmt.Errorf("action inside a tag (only an attribute's quoted value or element text may hold one)")
		case stComment:
			return "", fmt.Errorf("action inside a comment")
		}
		return "", fmt.Errorf("action inside CDATA or a processing instruction")
	},
	End: func(s ctxtmpl.State) bool { return s == stText },
	After: func(s ctxtmpl.State) ctxtmpl.State {
		switch s {
		case stDQStart:
			return stDQ
		case stSQStart:
			return stSQ
		}
		return s
	},
	Join: func(a, b ctxtmpl.State) (ctxtmpl.State, bool) {
		for _, p := range [][2]ctxtmpl.State{{stDQStart, stDQ}, {stSQStart, stSQ}} {
			if (a == p[0] && b == p[1]) || (a == p[1] && b == p[0]) {
				return p[0], true
			}
		}
		return a, false
	},
}

func next(s ctxtmpl.State, text string) (ctxtmpl.State, error) {
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch s {
		case stText:
			if c == '<' {
				switch rest := text[i:]; {
				case strings.HasPrefix(rest, "<!--"):
					s, i = stComment, i+3
				case strings.HasPrefix(rest, "<![CDATA["):
					s, i = stCDATA, i+8
				case strings.HasPrefix(rest, "<?"):
					s, i = stPI, i+1
				default:
					s = stTag
				}
			}
		case stTag:
			switch c {
			case '"':
				s = stDQStart
			case '\'':
				s = stSQStart
			case '>':
				s = stText
			case '<':
				return s, fmt.Errorf("'<' inside a tag")
			}
		case stDQStart, stDQ:
			if c == '"' {
				s = stTag
			} else {
				s = stDQ
			}
		case stSQStart, stSQ:
			if c == '\'' {
				s = stTag
			} else {
				s = stSQ
			}
		case stComment:
			if strings.HasPrefix(text[i:], "-->") {
				s, i = stText, i+2
			}
		case stCDATA:
			if strings.HasPrefix(text[i:], "]]>") {
				s, i = stText, i+2
			}
		case stPI:
			if strings.HasPrefix(text[i:], "?>") {
				s, i = stText, i+1
			}
		}
	}
	return s, nil
}

var escapers = map[string]any{
	"_xaml_text": func(args ...any) string {
		if len(args) == 1 {
			if x, ok := args[0].(XAML); ok {
				return string(x)
			}
		}
		return XAMLEscapeString(stringify(args))
	},
	"_xaml_attr":       func(args ...any) string { return XAMLEscapeString(stringify(args)) },
	"_xaml_attr_start": func(args ...any) string { return attrStart(stringify(args)) },
}

// attrStart escapes a value that opens an attribute: "{" there would
// start a markup extension, so it is preceded by XAML's "{}" escape.
func attrStart(s string) string {
	e := XAMLEscapeString(s)
	if strings.HasPrefix(e, "{") {
		return "{}" + e
	}
	return e
}

func stringify(args []any) string {
	if len(args) == 1 {
		switch v := args[0].(type) {
		case string:
			return v
		case XAML:
			return string(v)
		case fmt.Stringer:
			return v.String()
		}
	}
	return fmt.Sprint(args...)
}

// XAMLEscapeString is s with the XML special characters, the characters
// an attribute value would normalize (tab, newline, carriage return) and
// the ones XML can't hold escaped.
func XAMLEscapeString(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		case '\t', '\n', '\r':
			fmt.Fprintf(&b, "&#x%X;", r)
		default:
			if r == utf8.RuneError || (r < 0x20) || (r >= 0xD800 && r <= 0xDFFF) || r == 0xFFFE || r == 0xFFFF {
				b.WriteRune('�')
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// XAMLEscape writes the escaped b to w.
func XAMLEscape(w io.Writer, b []byte) { io.WriteString(w, XAMLEscapeString(string(b))) }

// XAMLEscaper is the escaped textual form of its arguments, as
// html/template's HTMLEscaper.
func XAMLEscaper(args ...any) string { return XAMLEscapeString(stringify(args)) }
