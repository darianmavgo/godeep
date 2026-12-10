package template

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"godeep/internal/ctxtmpl"
)

// Swift is a known-safe fragment of view code, written as is in code (as
// html/template's HTML): a view, a modifier's argument like .title.
// Don't use it for data. Inside a string literal it is escaped.
type Swift string

// The lexical states between actions (0 is code).
const (
	stCode  ctxtmpl.State = iota
	stStr                 // "..."
	stEsc                 // after a backslash in "..."
	stLine                // // comment
	stBlock               // /* comment */
	stMulti               // """ ... """
)

var lang = ctxtmpl.Lang{
	Name: "swiftui",
	Next: next,
	Escaper: func(s ctxtmpl.State) (string, error) {
		switch s {
		case stCode:
			return "_swift_value", nil
		case stStr:
			return "_swift_str", nil
		case stLine, stBlock:
			return "", fmt.Errorf("action inside a comment")
		case stMulti:
			return "", fmt.Errorf("action inside a multi-line string (use a quoted string)")
		}
		return "", fmt.Errorf("action right after a backslash in a string")
	},
	End: func(s ctxtmpl.State) bool { return s == stCode || s == stLine },
}

func next(s ctxtmpl.State, text string) (ctxtmpl.State, error) {
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch s {
		case stCode:
			switch {
			case strings.HasPrefix(text[i:], `"""`):
				s, i = stMulti, i+2
			case c == '"':
				s = stStr
			case c == '/' && i+1 < len(text) && text[i+1] == '/':
				s, i = stLine, i+1
			case c == '/' && i+1 < len(text) && text[i+1] == '*':
				s, i = stBlock, i+1
			}
		case stStr:
			switch c {
			case '\\':
				s = stEsc
			case '"':
				s = stCode
			case '\n':
				return s, fmt.Errorf("newline inside a string literal")
			}
		case stEsc:
			s = stStr
		case stLine:
			if c == '\n' {
				s = stCode
			}
		case stBlock:
			if c == '*' && i+1 < len(text) && text[i+1] == '/' {
				s, i = stCode, i+1
			}
		case stMulti:
			if strings.HasPrefix(text[i:], `"""`) {
				s, i = stCode, i+2
			}
		}
	}
	return s, nil
}

var escapers = map[string]any{
	"_swift_value": func(args ...any) string {
		if len(args) == 1 {
			if q, ok := args[0].(Swift); ok {
				return string(q)
			}
		}
		return SwiftValue(args...)
	},
	"_swift_str": func(args ...any) string { return SwiftEscapeString(stringify(args)) },
}

func stringify(args []any) string {
	if len(args) == 1 {
		switch v := args[0].(type) {
		case string:
			return v
		case Swift:
			return string(v)
		case fmt.Stringer:
			return v.String()
		}
	}
	return fmt.Sprint(args...)
}

// SwiftValue is its arguments as one Swift literal: a bool as true or
// false, an integer or a finite float as a number, anything else as a
// quoted string.
func SwiftValue(args ...any) string {
	if len(args) == 1 {
		switch v := args[0].(type) {
		case bool:
			return strconv.FormatBool(v)
		case int:
			return strconv.Itoa(v)
		case int8, int16, int32, int64:
			return fmt.Sprint(v)
		case uint, uint8, uint16, uint32, uint64:
			return fmt.Sprint(v)
		case float32:
			if f := float64(v); !math.IsInf(f, 0) && !math.IsNaN(f) {
				return strconv.FormatFloat(f, 'g', -1, 32)
			}
		case float64:
			if !math.IsInf(v, 0) && !math.IsNaN(v) {
				return strconv.FormatFloat(v, 'g', -1, 64)
			}
		}
	}
	return `"` + SwiftEscapeString(stringify(args)) + `"`
}

// SwiftEscapeString is s escaped as the content of a quoted Swift string:
// backslash, quote, and control characters (as Swift's own escapes), so
// no "\(" interpolation can be formed.
func SwiftEscapeString(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		default:
			if r < 0x20 || r == 0x7f || r == 0x2028 || r == 0x2029 {
				fmt.Fprintf(&b, "%cu{%X}", '\\', r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// SwiftEscape writes the escaped b to w.
func SwiftEscape(w io.Writer, b []byte) { io.WriteString(w, SwiftEscapeString(string(b))) }

// SwiftEscaper is the escaped textual form of its arguments.
func SwiftEscaper(args ...any) string { return SwiftEscapeString(stringify(args)) }

// SwiftUnquote reads a string literal this package writes ("..." with
// Swift's escapes); ok is false for anything else.
func SwiftUnquote(lit string) (s string, ok bool) {
	if len(lit) < 2 || lit[0] != '"' || lit[len(lit)-1] != '"' {
		return "", false
	}
	in := lit[1 : len(lit)-1]
	var b strings.Builder
	for i := 0; i < len(in); i++ {
		c := in[i]
		if c == '"' {
			return "", false
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(in) {
			return "", false
		}
		switch in[i] {
		case '\\', '"', '\'':
			b.WriteByte(in[i])
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		case 'u':
			end := strings.IndexByte(in[i:], '}')
			if i+1 >= len(in) || in[i+1] != '{' || end < 0 {
				return "", false
			}
			n, err := strconv.ParseUint(in[i+2:i+end], 16, 32)
			if err != nil {
				return "", false
			}
			b.WriteRune(rune(n))
			i += end
		default:
			return "", false // "\(" interpolation and anything else
		}
	}
	return b.String(), true
}

// IsLiteral reports whether v is a literal the app can set by itself: a
// string, a number, true or false.
func IsLiteral(v string) bool {
	if v == "true" || v == "false" {
		return true
	}
	if _, ok := SwiftUnquote(v); ok {
		return true
	}
	_, err := strconv.ParseFloat(v, 64)
	return err == nil
}
