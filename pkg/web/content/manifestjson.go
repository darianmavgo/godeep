package content

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The JSON of web app manifests, as blink reads it (platform/json/json_parser.cc):
// with comments, and with the place and words of its errors, which the developer
// tools show.

// manifestValue is one value: nil, bool, float64, string, []manifestValue or *manifestObject.
type manifestValue any

// manifestObject has its members in the order in which they came first.
type manifestObject struct {
	keys []string
	vals map[string]manifestValue
}

// get returns a member, and whether there is one; it may be null.
func (o *manifestObject) get(key string) (manifestValue, bool) {
	v, ok := o.vals[key]
	return v, ok
}

func (o *manifestObject) object(key string) *manifestObject {
	v, _ := o.vals[key].(*manifestObject)
	return v
}

const (
	jsonSyntax   = "Syntax error."
	jsonToken    = "Unexpected token."
	jsonEscape   = "Invalid escape sequence."
	jsonDeep     = "Too much nesting."
	jsonAfter    = "Unexpected data after root element."
	jsonEncoding = "Unsupported encoding. JSON and all string literals must contain valid Unicode characters."
)

type manifestPlace struct{ line, start, pos int }

type manifestJSON struct {
	manifestPlace
	b     []uint16
	plain bool // without comments
}

// readManifestJSON reads a manifest. Without a value, message says why, for line and
// column, which count from 1.
func readManifestJSON(s string) (v manifestValue, message string, line, column int) {
	return readJSON(s, false)
}

// jsonError is what is wrong with s as JSON without comments, or "".
func jsonError(s string) string {
	_, message, _, _ := readJSON(s, true)
	return message
}

func readJSON(s string, plain bool) (v manifestValue, message string, line, column int) {
	r := &manifestJSON{b: utf16.Encode([]rune(s)), plain: plain}
	fault := jsonSyntax
	if len(r.b) > 0 {
		v, fault = r.value(1000)
		if fault == "" && r.pos != len(r.b) {
			fault = jsonAfter
		}
	}
	if fault == "" {
		return v, "", 0, 0
	}
	line, column = r.line+1, r.pos-r.start+1
	return nil, fmt.Sprintf("Line: %d, column: %d, %s", line, column, fault), line, column
}

// space goes past white space and comments.
func (r *manifestJSON) space() string {
	for r.pos < len(r.b) {
		switch r.b[r.pos] {
		case '\n':
			r.line++
			r.pos++
			r.start = r.pos
		case ' ', '\r', '\t':
			r.pos++
		case '/':
			if r.plain {
				return ""
			}
			if !r.comment() {
				return jsonSyntax
			}
		default:
			return ""
		}
	}
	return ""
}

func (r *manifestJSON) comment() bool {
	at := r.pos + 1
	if at >= len(r.b) {
		return false
	}
	switch r.b[at] {
	case '/':
		for at++; at < len(r.b); at++ {
			if r.b[at] == '\n' {
				r.line++
				r.pos = at + 1
				r.start = r.pos
				return true
			}
		}
		r.pos = len(r.b)
		return true
	case '*':
		before := uint16(0)
		for at++; at < len(r.b); at++ {
			if r.b[at] == '\n' {
				r.line++
				r.start = at + 1
			}
			if before == '*' && r.b[at] == '/' {
				r.pos = at + 1
				return true
			}
			before = r.b[at]
		}
	}
	return false
}

// token goes past the next token, whose kind is its first letter, '0' for any
// number. from is where it begins.
func (r *manifestJSON) token() (kind byte, from manifestPlace, fault string) {
	if fault = r.space(); fault != "" {
		return 0, r.manifestPlace, fault
	}
	from = r.manifestPlace
	if r.pos == len(r.b) {
		return 0, from, jsonSyntax
	}
	switch c := r.b[r.pos]; c {
	case 'n', 't', 'f':
		word := map[uint16]string{'n': "null", 't': "true", 'f': "false"}[c]
		if end := r.pos + len(word); end > len(r.b) || string(utf16.Decode(r.b[r.pos:end])) != word {
			return byte(c), from, jsonSyntax
		}
		r.pos += len(word)
		return byte(c), from, ""
	case '[', ']', ',', '{', '}', ':':
		r.pos++
		return byte(c), from, ""
	case '"':
		return '"', from, r.quoted()
	default:
		if c == '-' || c >= '0' && c <= '9' {
			return '0', from, r.number()
		}
	}
	return 0, from, jsonSyntax
}

func (r *manifestJSON) at() uint16 {
	if r.pos < len(r.b) {
		return r.b[r.pos]
	}
	return 0
}

func (r *manifestJSON) digits(zeros bool) bool {
	from := r.pos
	for r.at() >= '0' && r.at() <= '9' {
		r.pos++
	}
	if r.pos == from {
		return false
	}
	if !zeros && r.pos-from > 1 && r.b[from] == '0' {
		r.pos = from + 1
		return false
	}
	return true
}

func (r *manifestJSON) number() string {
	if r.at() == '-' {
		r.pos++
	}
	if !r.digits(false) {
		return jsonSyntax
	}
	if r.at() == '.' {
		r.pos++
		if !r.digits(true) {
			return jsonSyntax
		}
	}
	if r.at() == 'e' || r.at() == 'E' {
		r.pos++
		if r.at() == '-' || r.at() == '+' {
			r.pos++
		}
		if !r.digits(true) {
			return jsonSyntax
		}
	}
	return ""
}

func (r *manifestJSON) hex(n int) bool {
	if len(r.b)-r.pos < n {
		return false
	}
	for _, c := range r.b[r.pos : r.pos+n] {
		if c > 'f' || !strings.ContainsRune("0123456789abcdefABCDEF", rune(c)) {
			return false
		}
	}
	r.pos += n
	return true
}

func (r *manifestJSON) quoted() string {
	for r.pos++; r.pos < len(r.b); {
		c := r.b[r.pos]
		r.pos++
		switch {
		case c == '"':
			return ""
		case c < 0x20:
			return jsonSyntax
		case c == '\\':
			if r.pos == len(r.b) {
				return jsonEscape
			}
			c = r.b[r.pos]
			r.pos++
			ok := c < 0x80 && strings.ContainsRune(`\/bfnrtv"`, rune(c))
			switch c {
			case 'x':
				ok = r.hex(2)
			case 'u':
				ok = r.hex(4)
			}
			if !ok {
				return jsonEscape
			}
		}
	}
	return jsonSyntax
}

// text is the string whose token goes from from to here.
func (r *manifestJSON) text(from manifestPlace) (string, string) {
	in := r.b[from.pos+1 : r.pos-1]
	out := make([]uint16, 0, len(in))
	for i := 0; i < len(in); i++ {
		c := in[i]
		if c == '\\' {
			i++
			switch c = in[i]; c {
			case 'x':
				r.manifestPlace = from
				r.pos += i + 2
				return "", jsonEscape
			case 'u':
				n, _ := strconv.ParseUint(string(utf16.Decode(in[i+1:i+5])), 16, 16)
				c = uint16(n)
				i += 4
			case 'b', 'f', 'n', 'r', 't', 'v':
				c = uint16(map[uint16]byte{'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}[c])
			}
		}
		out = append(out, c)
	}
	for i := 0; i < len(out); i++ {
		if !utf16.IsSurrogate(rune(out[i])) {
			continue
		}
		if i+1 == len(out) || utf16.DecodeRune(rune(out[i]), rune(out[i+1])) == utf8.RuneError {
			r.manifestPlace = from
			return "", jsonEncoding
		}
		i++
	}
	return string(utf16.Decode(out)), ""
}

func (r *manifestJSON) value(deep int) (v manifestValue, fault string) {
	if deep == 0 {
		return nil, jsonDeep
	}
	kind, from, fault := r.token()
	if fault != "" {
		return nil, fault
	}
	back := func() (manifestValue, string) {
		r.manifestPlace = from
		return nil, jsonToken
	}
	switch kind {
	case 'n':
	case 't', 'f':
		v = kind == 't'
	case '0':
		n, err := strconv.ParseFloat(string(utf16.Decode(r.b[from.pos:r.pos])), 64)
		if err != nil && math.IsInf(n, 0) {
			r.manifestPlace = from
			return nil, jsonSyntax
		}
		v = n
	case '"':
		if v, fault = r.text(from); fault != "" {
			return nil, fault
		}
	case '[':
		list := []manifestValue{}
		before := r.manifestPlace
		if kind, from, fault = r.token(); fault != "" {
			return nil, fault
		}
		for kind != ']' {
			r.manifestPlace = before
			one, fault := r.value(deep - 1)
			if fault != "" {
				return nil, fault
			}
			list = append(list, one)
			if kind, from, fault = r.token(); fault != "" {
				return nil, fault
			}
			if kind == ',' {
				before = r.manifestPlace
				if kind, from, fault = r.token(); fault != "" {
					return nil, fault
				}
				if kind == ']' {
					return back()
				}
			} else if kind != ']' {
				return back()
			}
		}
		v = list
	case '{':
		o := &manifestObject{vals: map[string]manifestValue{}}
		if kind, from, fault = r.token(); fault != "" {
			return nil, fault
		}
		for kind != '}' {
			if kind != '"' {
				return back()
			}
			key, fault := r.text(from)
			if fault != "" {
				return nil, fault
			}
			if kind, from, _ = r.token(); kind != ':' {
				return back()
			}
			one, fault := r.value(deep - 1)
			if fault != "" {
				return nil, fault
			}
			if _, twice := o.vals[key]; !twice {
				o.keys = append(o.keys, key)
			}
			o.vals[key] = one
			if kind, from, fault = r.token(); fault != "" {
				return nil, fault
			}
			if kind == ',' {
				if kind, from, fault = r.token(); fault != "" {
					return nil, fault
				}
				if kind == '}' {
					return back()
				}
			} else if kind != '}' {
				return back()
			}
		}
		v = o
	default:
		return back()
	}
	return v, r.space()
}

// writeManifestJSON writes a value as errors quote it (JSONValue::ToJSONString).
func writeManifestJSON(v manifestValue) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return numberText(v)
	case string:
		var b strings.Builder
		b.WriteByte('"')
		for _, c := range v {
			if at := strings.IndexRune("\b\f\n\r\t\\\"", c); at >= 0 {
				b.WriteString(`\` + `bfnrt\"`[at:at+1])
			} else if c < 32 || c == '<' || c == '>' {
				fmt.Fprintf(&b, `\u%04X`, c)
			} else {
				b.WriteRune(c)
			}
		}
		return b.String() + `"`
	case []manifestValue:
		var l []string
		for _, one := range v {
			l = append(l, writeManifestJSON(one))
		}
		return "[" + strings.Join(l, ",") + "]"
	case *manifestObject:
		var l []string
		for _, k := range v.keys {
			l = append(l, writeManifestJSON(k)+":"+writeManifestJSON(v.vals[k]))
		}
		return "{" + strings.Join(l, ",") + "}"
	}
	return ""
}

// numberText writes a number as scripts do.
func numberText(v float64) string {
	if v == 0 {
		return "0"
	}
	if a := math.Abs(v); a >= 1e-6 && a < 1e21 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	s := strconv.FormatFloat(v, 'e', -1, 64)
	if at := strings.IndexByte(s, 'e'); s[at+2] == '0' {
		s = s[:at+2] + s[at+3:]
	}
	return s
}
