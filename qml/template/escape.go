package template

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"godeep/internal/ctxtmpl"
)

// QML is a known-safe QML fragment, written as is in code (as
// html/template's HTML): a component, a binding expression. Don't use it
// for data. Inside a string literal it is escaped like any other value.
type QML string

// The lexical states between actions (0 is code).
const (
	stCode    ctxtmpl.State = iota
	stDQ                    // "..."
	stSQ                    // '...'
	stTmpl                  // `...`
	stLine                  // // comment
	stBlock                 // /* comment */
	stDQEsc                 // after a backslash in "..."
	stSQEsc                 // after a backslash in '...'
	stTmplEsc               // after a backslash in `...`
)

var lang = ctxtmpl.Lang{
	Name: "qml",
	Next: next,
	Escaper: func(s ctxtmpl.State) (string, error) {
		switch s {
		case stCode:
			return "_qml_value", nil
		case stDQ, stSQ:
			return "_qml_str", nil
		case stLine, stBlock:
			return "", fmt.Errorf("action inside a comment")
		case stTmpl:
			return "", fmt.Errorf("action inside a template literal (use a quoted string)")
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
			case c == '"':
				s = stDQ
			case c == '\'':
				s = stSQ
			case c == '`':
				s = stTmpl
			case c == '/' && i+1 < len(text) && text[i+1] == '/':
				s, i = stLine, i+1
			case c == '/' && i+1 < len(text) && text[i+1] == '*':
				s, i = stBlock, i+1
			}
		case stDQ, stSQ, stTmpl:
			q := map[ctxtmpl.State]byte{stDQ: '"', stSQ: '\'', stTmpl: '`'}[s]
			switch {
			case c == '\\':
				s = map[ctxtmpl.State]ctxtmpl.State{stDQ: stDQEsc, stSQ: stSQEsc, stTmpl: stTmplEsc}[s]
			case c == q:
				s = stCode
			case c == '\n' && s != stTmpl:
				return s, fmt.Errorf("newline inside a string literal")
			}
		case stDQEsc:
			s = stDQ
		case stSQEsc:
			s = stSQ
		case stTmplEsc:
			s = stTmpl
		case stLine:
			if c == '\n' {
				s = stCode
			}
		case stBlock:
			if c == '*' && i+1 < len(text) && text[i+1] == '/' {
				s, i = stCode, i+1
			}
		}
	}
	return s, nil
}

var escapers = map[string]any{
	"_qml_value": func(args ...any) string {
		if len(args) == 1 {
			if q, ok := args[0].(QML); ok {
				return string(q)
			}
		}
		return QMLValue(args...)
	},
	"_qml_str": func(args ...any) string { return QMLEscapeString(stringify(args)) },
}

func stringify(args []any) string {
	if len(args) == 1 {
		switch v := args[0].(type) {
		case string:
			return v
		case QML:
			return string(v)
		case fmt.Stringer:
			return v.String()
		}
	}
	return fmt.Sprint(args...)
}

// QMLValue is its arguments as one QML literal: a string quoted, a
// number, a bool, nil as null, a slice or map as a list or object (JSON,
// which QML reads as JavaScript). Several arguments are one string.
func QMLValue(args ...any) string {
	if len(args) != 1 {
		return quote(fmt.Sprint(args...))
	}
	switch v := args[0].(type) {
	case string:
		return quote(v)
	case fmt.Stringer:
		return quote(v.String())
	case error:
		return quote(v.Error())
	}
	b, err := json.Marshal(args[0])
	if err != nil {
		return quote(fmt.Sprint(args[0]))
	}
	return string(b)
}

// quote is s as a double-quoted string literal that is also JSON.
func quote(s string) string {
	b, _ := json.Marshal(s) // escapes ", \, controls, U+2028/2029 and <>&
	return strings.ReplaceAll(string(b), "'", "\\u0027")
}

// QMLEscapeString is s escaped as the content of a quoted QML string
// (either quote).
func QMLEscapeString(s string) string {
	q := quote(s)
	return q[1 : len(q)-1]
}

// QMLEscape writes the escaped b to w.
func QMLEscape(w io.Writer, b []byte) { io.WriteString(w, QMLEscapeString(string(b))) }

// QMLEscaper is the escaped textual form of its arguments.
func QMLEscaper(args ...any) string { return QMLEscapeString(stringify(args)) }
