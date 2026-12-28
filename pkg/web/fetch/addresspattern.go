package fetch

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// AddressPattern is a URL pattern (https://urlpattern.spec.whatwg.org) such as
// "*://*:*/*.css", without groups of regular expressions: what Chromium's
// components/url_pattern has for the rules of its developer tools.
type AddressPattern struct{ of [parts]*regexp.Regexp }

const (
	inScheme = iota
	inUser
	inPassword
	inHost
	inPort
	inPath
	inSearch
	inHash
	parts
)

var errPattern = errors.New("not a URL pattern")

// NewAddressPattern reads a pattern that is written as an address.
func NewAddressPattern(s string) (*AddressPattern, error) {
	given, err := patternParts(s)
	if err != nil {
		return nil, err
	}
	if given[inScheme] == nil {
		return nil, errPattern
	}
	if tokens, err := patternTokens([]rune(*given[inScheme]), false); err != nil {
		return nil, err
	} else {
		for i, t := range tokens {
			letter := len(t.is) == 1 && (t.is[0]|32 >= 'a' && t.is[0]|32 <= 'z')
			if (t.kind == "char" || t.kind == "escaped") && !letter && (i == 0 || len(t.is) != 1 || strings.Trim(t.is, "0123456789+-.") != "") {
				return nil, errPattern // no address has such a scheme
			}
		}
	}
	p := &AddressPattern{}
	wrong := false
	if p.of[inScheme], err = patternRegexp(*given[inScheme], func(s string) string {
		wrong = wrong || !schemeText.MatchString(s)
		return strings.ToLower(s)
	}, "", ""); err != nil {
		return nil, err
	} else if wrong {
		return nil, errPattern
	}
	special := matchesSpecial(p.of[inScheme])
	for i := inUser; i < parts; i++ {
		part, encode, delimiter, prefix := "*", func(s string) string { return s }, "", ""
		if given[i] != nil {
			part = *given[i]
		}
		switch i {
		case inUser, inPassword:
			encode = func(s string) string { return strings.ReplaceAll(url.PathEscape(s), ":", "%3A") }
		case inHost:
			delimiter = "."
			encode = func(s string) string {
				if u := Canonical(&url.URL{Scheme: "https", Host: s}); u != nil {
					return u.Host
				}
				return s
			}
		case inPort:
			for scheme, port := range map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21"} {
				if part == port && *given[inScheme] == scheme {
					part = ""
				}
			}
			if strings.Trim(part, "0123456789") == "" && part != "" {
				n, err := strconv.ParseUint(part, 10, 16)
				if err != nil {
					return nil, errPattern
				}
				part = strconv.FormatUint(n, 10)
			}
		case inPath:
			if special {
				delimiter, prefix = "/", "/"
			}
			encode = func(s string) string { return escaped(s, "\"#<>?^`{}") }
		case inSearch:
			encode = func(s string) string { return escaped(s, "\"#<>'") }
		case inHash:
			encode = func(s string) string { return escaped(s, "\"<>`") }
		}
		if p.of[i], err = patternRegexp(part, encode, delimiter, prefix); err != nil {
			return nil, err
		}
	}
	return p, nil
}

var schemeText = regexp.MustCompile("^[A-Za-z][A-Za-z0-9+.-]*$")

// escaped is s with what may not be in a part of an address as %XX.
func escaped(s, not string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c <= ' ' || c >= 0x7f || strings.IndexByte(not, c) >= 0 {
			b.WriteString("%" + strings.ToUpper(strconv.FormatUint(0x100|uint64(c), 16)[1:]))
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Matches reports whether u is one of those that the pattern is for.
func (p *AddressPattern) Matches(u *url.URL) bool {
	if u == nil {
		return false
	}
	u = Canonical(u)
	password, _ := u.User.Password()
	path := u.EscapedPath()
	if u.Opaque != "" {
		path = u.Opaque
	} else if path == "" && u.Host != "" {
		path = "/"
	}
	port := u.Port()
	if port == map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}[u.Scheme] {
		port = ""
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	for i, s := range [parts]string{u.Scheme, u.User.Username(), password, host, port, path, u.RawQuery, u.EscapedFragment()} {
		if !p.of[i].MatchString(s) {
			return false
		}
	}
	return true
}

func matchesSpecial(re *regexp.Regexp) bool {
	return slices.ContainsFunc([]string{"http", "https", "ws", "wss", "ftp", "file"}, re.MatchString)
}

// patternToken is a char, or what kind says: "escaped", "name", "open", "close",
// "asterisk", "modifier", "wrong" or "end".
type patternToken struct {
	kind, is string
	at       int
}

func patternTokens(cs []rune, lenient bool) ([]patternToken, error) {
	var out []patternToken
	for at := 0; at < len(cs); {
		t, next := patternToken{"char", string(cs[at]), at}, at+1
		switch cs[at] {
		case '*':
			t.kind = "asterisk"
		case '+', '?':
			t.kind = "modifier"
		case '{':
			t.kind = "open"
		case '}':
			t.kind = "close"
		case '(': // a regular expression
			return nil, errPattern
		case '\\':
			if t.kind = "wrong"; next < len(cs) {
				t.kind, t.is = "escaped", string(cs[next])
				next++
			}
		case ':':
			for next < len(cs) && (cs[next] == '$' || cs[next] == '_' || unicode.IsLetter(cs[next]) || next > at+1 && (unicode.IsDigit(cs[next]) || unicode.IsMark(cs[next]))) {
				next++
			}
			if t.kind = "wrong"; next > at+1 {
				t.kind, t.is = "name", string(cs[at+1:next])
			}
		}
		if t.kind == "wrong" && !lenient {
			return nil, errPattern
		}
		out = append(out, t)
		at = next
	}
	return append(out, patternToken{"end", "", len(cs)}), nil
}

// patternRegexp compiles the pattern of one part of an address.
func patternRegexp(input string, encode func(string) string, delimiter, prefix string) (*regexp.Regexp, error) {
	tokens, err := patternTokens([]rune(input), false)
	if err != nil {
		return nil, err
	}
	segment := ".+?"
	if delimiter != "" {
		segment = "[^" + regexp.QuoteMeta(delimiter) + "]+?"
	}
	var out strings.Builder
	out.WriteString("^")
	pending, names := "", map[string]bool{}
	take := func(kinds ...string) *patternToken {
		if t := tokens[0]; slices.Contains(kinds, t.kind) {
			tokens = tokens[1:]
			return &t
		}
		return nil
	}
	quoted := func(s string) string {
		if s == "" {
			return ""
		}
		return regexp.QuoteMeta(encode(s))
	}
	flush := func() { out.WriteString(quoted(pending)); pending = "" }
	text := func() (s string) {
		for t := take("char", "escaped"); t != nil; t = take("char", "escaped") {
			s += t.is
		}
		return s
	}
	add := func(before string, name *patternToken, wild bool, after string) error {
		mod := ""
		if t := take("modifier", "asterisk"); t != nil {
			mod = t.is
		}
		if name == nil && !wild {
			if mod == "" {
				pending += before
				return nil
			}
			if flush(); before != "" {
				out.WriteString("(?:" + quoted(before) + ")" + mod)
			}
			return nil
		}
		flush()
		if name != nil {
			if names[name.is] {
				return errPattern
			}
			names[name.is] = true
		}
		v := segment
		if wild {
			v = ".*"
		}
		b, a := quoted(before), quoted(after)
		switch {
		case mod == "" || mod == "?":
			out.WriteString("(?:" + b + "(?:" + v + ")" + a + ")" + mod)
		default:
			out.WriteString("(?:" + b + "(?:" + v + ")(?:" + a + b + "(?:" + v + "))*" + a + ")")
			if mod == "*" {
				out.WriteString("?")
			}
		}
		return nil
	}
	for {
		c, name := take("char"), take("name")
		wild := take("asterisk") != nil
		if name != nil && wild { // it says how often
			tokens, wild = append([]patternToken{{kind: "asterisk", is: "*"}}, tokens...), false
		}
		if name != nil || wild {
			before := ""
			if c != nil {
				if before = c.is; before != prefix {
					pending, before = pending+before, ""
				}
			}
			if err := add(before, name, wild, ""); err != nil {
				return nil, err
			}
			continue
		}
		if c == nil {
			c = take("escaped")
		}
		if c != nil {
			pending += c.is
			continue
		}
		if take("open") != nil {
			before, name := text(), take("name")
			wild := name == nil && take("asterisk") != nil
			after := text()
			if take("close") == nil {
				return nil, errPattern
			}
			if err := add(before, name, wild, after); err != nil {
				return nil, err
			}
			continue
		}
		flush()
		if take("end") == nil {
			return nil, errPattern
		}
		out.WriteString("$")
		return regexp.Compile(out.String())
	}
}

// patternParts cuts a pattern into those of the parts of an address; nil is one that
// it doesn't mention ("parse a constructor string").
func patternParts(input string) (of [parts]*string, err error) {
	cs := []rune(input)
	tokens, err := patternTokens(cs, true)
	if err != nil {
		return of, err
	}
	const begin, authority, done = -1, -2, -3
	start, at, step, depth, brackets, special, state := 0, 0, 1, 0, 0, false, begin
	is := func(i int, s string) bool {
		t := tokens[min(i, len(tokens)-1)]
		return t.is == s && (t.kind == "char" || t.kind == "escaped" || t.kind == "wrong")
	}
	search := func() bool {
		return is(at, "?") || tokens[at].is == "?" && (at == 0 || !slices.Contains([]string{"name", "close", "asterisk"}, tokens[at-1].kind))
	}
	text := func() string { return string(cs[tokens[min(start, len(tokens)-1)].at:tokens[at].at]) }
	leave := func(i int, s string) {
		if of[i] == nil {
			of[i] = &s
		}
	}
	enter := func(to, skip int) {
		if state >= 0 {
			s := text()
			of[state] = &s
		}
		if state != begin && to != done {
			if (state == authority || state <= inPassword) && to >= inPort {
				leave(inHost, "")
			}
			if (state == authority || state <= inPort) && to >= inSearch {
				if special {
					leave(inPath, "/")
				}
				leave(inPath, "")
			}
			if state <= inPath && to == inHash {
				leave(inSearch, "")
			}
		}
		state, at = to, at+skip
		start, step = at, 0
	}
	back := func(to int) { at, step, state = start, 0, to }
	for ; at < len(tokens); at += step {
		step = 1
		switch t := tokens[at]; {
		case t.kind == "end":
			switch state {
			case begin:
				switch back(begin); {
				case is(at, "#"):
					enter(inHash, 1)
				case search():
					enter(inSearch, 1)
				default:
					enter(inPath, 0)
				}
			case authority:
				back(inHost)
			default:
				enter(done, 0)
				if of[inHost] != nil {
					leave(inPort, "")
				}
				return of, nil
			}
			continue
		case t.kind == "open":
			depth++
			continue
		case depth > 0:
			if t.kind != "close" {
				continue
			}
			depth--
		}
		switch state {
		case begin:
			if is(at, ":") {
				back(inScheme)
			}
		case inScheme:
			if is(at, ":") {
				re, err := patternRegexp(text(), strings.ToLower, "", "")
				if err != nil {
					return of, err
				}
				special = matchesSpecial(re)
				if is(at+1, "/") && is(at+2, "/") {
					enter(authority, 3)
				} else if special {
					enter(authority, 1)
				} else {
					enter(inPath, 1)
				}
			}
		case authority:
			if is(at, "@") {
				back(inUser)
			} else if is(at, "/") || search() || is(at, "#") {
				back(inHost)
			}
		case inUser:
			if is(at, ":") {
				enter(inPassword, 1)
			} else if is(at, "@") {
				enter(inHost, 1)
			}
		case inPassword:
			if is(at, "@") {
				enter(inHost, 1)
			}
		default:
			switch {
			case state == inHost && is(at, "["):
				brackets++
			case state == inHost && is(at, "]"):
				brackets--
			case state == inHost && is(at, ":") && brackets == 0:
				enter(inPort, 1)
			case state <= inPort && is(at, "/"):
				enter(inPath, 0)
			case state <= inPath && search():
				enter(inSearch, 1)
			case state <= inSearch && is(at, "#"):
				enter(inHash, 1)
			}
		}
	}
	return of, nil
}
