package gdl

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"godeep/kernel/style"
)

// Limits, so that no input makes the parser or a later stage blow up.
const (
	MaxNodes = 4096
	MaxDepth = 64
)

// Parse reads a .gdl document.
func Parse(src string) (*Doc, error) {
	p := &parser{src: src, line: 1}
	if !utf8.ValidString(src) {
		return nil, p.errf("the document isn't valid UTF-8")
	}
	d := &Doc{}
	for {
		p.space()
		if p.eof() || p.peek() != '@' {
			break
		}
		p.next()
		name := p.ident()
		toks, err := p.value()
		if err != nil {
			return nil, err
		}
		if !p.eof() && p.peek() == ';' {
			p.next()
		} else {
			return nil, p.errf("expected ; after @%s", name)
		}
		switch name {
		case "doc":
			if len(toks) != 1 || !quoted(toks[0]) || !validName(unquote(toks[0])) {
				return nil, p.errf(`@doc wants one quoted name ("bar"; letters, digits, - and _)`)
			}
			d.Name = unquote(toks[0])
		default:
			return nil, p.errf("unknown at-rule @%s (want @doc)", name)
		}
	}
	if d.Name == "" {
		return nil, p.errf(`a document starts with @doc "name";`)
	}
	p.doc = d.Name
	p.space()
	root, err := p.node(0)
	if err != nil {
		return nil, err
	}
	p.space()
	if !p.eof() {
		return nil, p.errf("a document has one root node; found more after line %d", root.Line)
	}
	d.Root = root
	if err := d.Check(); err != nil {
		return nil, err
	}
	return d, nil
}

type parser struct {
	src   string
	pos   int
	line  int
	doc   string
	nodes int
}

func (p *parser) eof() bool  { return p.pos >= len(p.src) }
func (p *parser) peek() byte { return p.src[p.pos] }
func (p *parser) next() byte {
	c := p.src[p.pos]
	p.pos++
	if c == '\n' {
		p.line++
	}
	return c
}

func (p *parser) errf(f string, a ...any) error {
	return &Error{Doc: p.doc, Line: p.line, Msg: fmt.Sprintf(f, a...)}
}

func (p *parser) space() {
	for !p.eof() {
		switch {
		case p.peek() == ' ' || p.peek() == '\t' || p.peek() == '\n' || p.peek() == '\r':
			p.next()
		case strings.HasPrefix(p.src[p.pos:], "/*"):
			end := strings.Index(p.src[p.pos+2:], "*/")
			stop := len(p.src)
			if end >= 0 {
				stop = p.pos + 2 + end + 2
			}
			for p.pos < stop {
				p.next()
			}
		default:
			return
		}
	}
}

func identByte(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func (p *parser) ident() string {
	start := p.pos
	for !p.eof() && identByte(p.peek()) {
		p.next()
	}
	return p.src[start:p.pos]
}

// node reads the root: "[id:] kind { … }".
func (p *parser) node(depth int) (*Node, error) {
	line := p.line
	word := p.ident()
	if word == "" {
		if p.eof() {
			return nil, p.errf("expected a node")
		}
		return nil, p.errf("expected a node, found %q", p.peek())
	}
	p.space()
	id := ""
	if !p.eof() && p.peek() == ':' {
		p.next()
		p.space()
		id, word = word, p.ident()
		p.space()
	}
	return p.child(word, id, depth, line)
}

// child reads a node whose kind word (and id) were already read; the
// parser is at its '{'.
func (p *parser) child(kind, id string, depth, line int) (*Node, error) {
	if depth >= MaxDepth {
		return nil, p.errf("nodes nested deeper than %d", MaxDepth)
	}
	if _, ok := Kinds[kind]; !ok {
		return nil, &Error{Doc: p.doc, Node: id, Line: line, Msg: fmt.Sprintf("unknown kind %q (want one of %s)", kind, strings.Join(KindNames(), ", "))}
	}
	if p.eof() || p.peek() != '{' {
		return nil, p.errf("expected { after %s", kind)
	}
	return p.body(&Node{ID: id, Kind: kind, Line: line}, depth)
}

// body reads "{ … }" into n (the parser is at '{').
func (p *parser) body(n *Node, depth int) (*Node, error) {
	if p.nodes++; p.nodes > MaxNodes {
		return nil, p.errf("more than %d nodes", MaxNodes)
	}
	p.next() // '{'
	for {
		p.space()
		if p.eof() {
			return nil, &Error{Doc: p.doc, Node: n.ID, Line: n.Line, Msg: "unclosed {"}
		}
		if p.peek() == '}' {
			p.next()
			return n, nil
		}
		dline := p.line
		if p.peek() == ':' { // ":state { … }"
			if err := p.state(n); err != nil {
				return nil, err
			}
			continue
		}
		name := p.ident()
		if name == "" {
			return nil, p.errf("expected a property or a node, found %q", p.peek())
		}
		p.space()
		if !p.eof() && p.peek() == '{' {
			c, err := p.child(name, "", depth+1, dline)
			if err != nil {
				return nil, err
			}
			n.Children = append(n.Children, c)
			continue
		}
		if p.eof() || p.peek() != ':' {
			return nil, p.errf("expected : after %s", name)
		}
		p.next()
		toks, err := p.value()
		if err != nil {
			return nil, err
		}
		if !p.eof() && p.peek() == '{' {
			if len(toks) != 1 {
				return nil, p.errf("expected a kind after %s:", name)
			}
			c, err := p.child(toks[0], name, depth+1, dline)
			if err != nil {
				return nil, err
			}
			n.Children = append(n.Children, c)
			continue
		}
		if !p.eof() && p.peek() == ';' {
			p.next()
		}
		if err := n.declare(name, toks); err != nil {
			return nil, &Error{Doc: p.doc, Node: n.ID, Line: dline, Msg: err.Error()}
		}
	}
}

// state reads ":state { prop: value; … }" into n as "prop:state".
func (p *parser) state(n *Node) error {
	line := p.line
	p.next() // ':'
	st := p.ident()
	if !contains(States, st) {
		return &Error{Doc: p.doc, Node: n.ID, Line: line, Msg: fmt.Sprintf("unknown state :%s (want one of :%s)", st, strings.Join(States, ", :"))}
	}
	p.space()
	if p.eof() || p.peek() != '{' {
		return p.errf("expected { after :%s", st)
	}
	p.next()
	for {
		p.space()
		if p.eof() {
			return &Error{Doc: p.doc, Node: n.ID, Line: line, Msg: "unclosed {"}
		}
		if p.peek() == '}' {
			p.next()
			return nil
		}
		dline := p.line
		name := p.ident()
		if name == "" {
			return p.errf("expected a property in :%s, found %q", st, p.peek())
		}
		p.space()
		if p.eof() || p.peek() != ':' {
			return p.errf("expected : after %s", name)
		}
		p.next()
		toks, err := p.value()
		if err != nil {
			return err
		}
		if !p.eof() && p.peek() == '{' {
			return p.errf("a :%s block holds properties, not nodes", st)
		}
		if !p.eof() && p.peek() == ';' {
			p.next()
		}
		if err := n.declare(name+":"+st, toks); err != nil {
			return &Error{Doc: p.doc, Node: n.ID, Line: dline, Msg: err.Error()}
		}
	}
}

// value reads tokens up to ';', '{' or '}' (not consumed). A token is a
// quoted string, or a run of other bytes in which parentheses group (so
// sql("a b") and var(--x) are one token each).
func (p *parser) value() ([]string, error) {
	var toks []string
	for {
		p.space()
		if p.eof() {
			return toks, nil
		}
		c := p.peek()
		if c == ';' || c == '{' || c == '}' {
			return toks, nil
		}
		start, line := p.pos, p.line
		depth, inq := 0, false
		for !p.eof() {
			c := p.peek()
			if inq {
				if c == '\n' {
					return nil, &Error{Doc: p.doc, Line: line, Msg: "unterminated string"}
				}
				if c == '\\' && p.pos+1 < len(p.src) && p.src[p.pos+1] != '\n' {
					p.next()
				} else if c == '"' {
					inq = false
				}
				p.next()
				if !inq && depth == 0 {
					break
				}
				continue
			}
			if c == '"' {
				if p.pos > start && depth == 0 {
					break
				}
				inq = true
				p.next()
				continue
			}
			if depth == 0 && (c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ';' || c == '{' || c == '}' || strings.HasPrefix(p.src[p.pos:], "/*")) {
				break
			}
			if c == '(' {
				depth++
			} else if c == ')' {
				if depth == 0 {
					return nil, p.errf("unbalanced )")
				}
				depth--
			} else if depth > 0 && (c == '\n' || c == ';' || c == '{' || c == '}') {
				return nil, &Error{Doc: p.doc, Line: line, Msg: "unclosed ("}
			}
			p.next()
		}
		if inq {
			return nil, &Error{Doc: p.doc, Line: line, Msg: "unterminated string"}
		}
		if depth > 0 {
			return nil, &Error{Doc: p.doc, Line: line, Msg: "unclosed ("}
		}
		toks = append(toks, p.src[start:p.pos])
	}
}

// declare checks one declaration and stores it in n.
func (n *Node) declare(name string, toks []string) error {
	if len(toks) == 0 {
		return fmt.Errorf("%s has no value", name)
	}
	switch {
	case name == "bind":
		if n.Bind != "" {
			return fmt.Errorf("bind is set twice")
		}
		if err := CheckBind(toks); err != nil {
			return err
		}
		n.Bind = strings.Join(toks, " ")
		return nil
	case strings.HasPrefix(name, "on-"):
		ev := name[3:]
		if !contains(Events, ev) {
			return fmt.Errorf("unknown event %s (want on-%s)", name, strings.Join(Events, ", on-"))
		}
		if len(toks) != 1 || !quoted(toks[0]) {
			return fmt.Errorf(`%s wants one quoted command ("workspace 3")`, name)
		}
		if n.Actions == nil {
			n.Actions = map[string]string{}
		}
		n.Actions[ev] = unquote(toks[0])
		return nil
	}
	base, st, hasState := strings.Cut(name, ":")
	if hasState {
		if !contains(States, st) {
			return fmt.Errorf("unknown state :%s (want one of :%s)", st, strings.Join(States, ", :"))
		}
		if base == "bind" || strings.HasPrefix(base, "on-") {
			return fmt.Errorf("%s can't depend on a state", base)
		}
	}
	pr, ok := PropOf(n.Kind, base)
	if !ok {
		return fmt.Errorf("%s has no property %s (want one of %s, bind, on-EVENT)", n.Kind, base, strings.Join(PropNames(n.Kind), ", "))
	}
	if err := checkValue(pr, toks); err != nil {
		return fmt.Errorf("%s: %v", name, err)
	}
	if n.Props == nil {
		n.Props = map[string][]string{}
	}
	n.Props[name] = toks
	return nil
}

var varRe = regexp.MustCompile(`^var\(--[A-Za-z0-9_-]+\)$`)

// IsVar reports whether t is var(--name).
func IsVar(t string) bool { return varRe.MatchString(t) }

func checkValue(pr Prop, toks []string) error {
	one := func() error {
		if len(toks) != 1 {
			return fmt.Errorf("wants one value, got %d", len(toks))
		}
		return nil
	}
	switch pr.Type {
	case Length:
		if err := one(); err != nil {
			return err
		}
		if IsVar(toks[0]) {
			return nil
		}
		_, err := style.ParseLength(toks[0])
		return err
	case Lengths:
		if len(toks) > 4 {
			return fmt.Errorf("wants 1 to 4 lengths, got %d", len(toks))
		}
		for _, t := range toks {
			if IsVar(t) {
				continue
			}
			if _, err := style.ParseLength(t); err != nil {
				return err
			}
		}
	case Color:
		if err := one(); err != nil {
			return err
		}
		if IsVar(toks[0]) {
			return nil
		}
		_, err := style.ParseColor(toks[0])
		return err
	case String:
		if err := one(); err != nil {
			return err
		}
		if !quoted(toks[0]) {
			return fmt.Errorf("wants a quoted string, got %s", toks[0])
		}
	case Number:
		if err := one(); err != nil {
			return err
		}
		v, err := strconv.ParseFloat(toks[0], 64)
		if err != nil || v < 0 || v > 1e4 {
			return fmt.Errorf("%q isn't a number (0 to 10000)", toks[0])
		}
	case Word:
		if err := one(); err != nil {
			return err
		}
		if !contains(pr.Words, toks[0]) {
			return fmt.Errorf("%q isn't one of %s", toks[0], strings.Join(pr.Words, ", "))
		}
	case Duration:
		if err := one(); err != nil {
			return err
		}
		if _, err := ParseDuration(toks[0]); err != nil {
			return err
		}
	}
	return nil
}

// ParseDuration parses 150ms or 1.5s, at most 10s, into milliseconds.
func ParseDuration(s string) (float64, error) {
	num, mul := s, 1.0
	switch {
	case strings.HasSuffix(s, "ms"):
		num = s[:len(s)-2]
	case strings.HasSuffix(s, "s"):
		num, mul = s[:len(s)-1], 1000
	default:
		return 0, fmt.Errorf("%q isn't a duration (150ms, 1s)", s)
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || v < 0 || v*mul > 10000 || num != strings.TrimSpace(num) {
		return 0, fmt.Errorf("%q isn't a duration (150ms, 1s; at most 10s)", s)
	}
	return v * mul, nil
}

// Signals a node can bind to, and the fields each one has.
var Signals = map[string][]string{
	"clock":      nil,
	"battery":    {"percent", "charging"},
	"wifi":       {"ssid", "signal", "up"},
	"bluetooth":  {"on", "connected"},
	"workspaces": {"n", "label", "active", "occupied", "windows"},
	"tray":       {"id", "label", "alert"},
	"workspace":  {"n"},
	"focus":      {"title", "app"},
	"volume":     {"percent", "muted"},
	"brightness": {"percent"},
	"control":    nil, // the Control Center button's label: an icon when the font has it, else "CC"
	"search":     nil, // the search button's label: an icon when the font has it, else "Search"
	"menus":      {"id", "label", "active"}, // the mode's menus that have a place in the bar
	"app":        nil, // the name of the app in front
}

var (
	itemRe   = regexp.MustCompile(`^item\.([a-z]+)$`)
	signalRe = regexp.MustCompile(`^signal\(([a-z]+)\)(?:\.([a-z]+))?$`)
	sqlRe    = regexp.MustCompile(`^sql\("((?:[^"\\]|\\.)*)"\)$`)
)

// CheckBind checks a bind declaration: signal(NAME)[.FIELD], item.FIELD
// (a field of the list row the node is repeated for) or sql("SELECT …").
func CheckBind(toks []string) error {
	if len(toks) != 1 {
		return fmt.Errorf(`bind wants one source: signal(clock), signal(wifi).ssid, item.label or sql("SELECT …")`)
	}
	t := toks[0]
	if itemRe.MatchString(t) {
		return nil
	}
	if m := signalRe.FindStringSubmatch(t); m != nil {
		fields, ok := Signals[m[1]]
		if !ok {
			return fmt.Errorf("unknown signal %s (want one of %s)", m[1], strings.Join(signalNames(), ", "))
		}
		if m[2] != "" && !contains(fields, m[2]) {
			if len(fields) == 0 {
				return fmt.Errorf("signal %s has no fields", m[1])
			}
			return fmt.Errorf("signal %s has no field %s (want %s)", m[1], m[2], strings.Join(fields, ", "))
		}
		return nil
	}
	if m := sqlRe.FindStringSubmatch(t); m != nil {
		q := strings.ToUpper(strings.TrimSpace(m[1]))
		if !strings.HasPrefix(q, "SELECT ") && !strings.HasPrefix(q, "WITH ") {
			return fmt.Errorf("a sql bind only reads: SELECT or WITH")
		}
		return nil
	}
	return fmt.Errorf(`bind wants signal(NAME)[.FIELD], item.FIELD or sql("SELECT …"), got %s`, t)
}

func signalNames() []string {
	var out []string
	for k := range Signals {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !identByte(s[i]) {
			return false
		}
	}
	return true
}

func quoted(t string) bool { return len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' }

func unquote(t string) string {
	if s, err := strconv.Unquote(t); err == nil {
		return s
	}
	return t[1 : len(t)-1]
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if x == y {
			return true
		}
	}
	return false
}
