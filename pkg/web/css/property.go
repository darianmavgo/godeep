package css

import (
	"maps"
	"strconv"
	"strings"
)

// Property is a custom property that the page has registered with @property.
type Property struct {
	Syntax   string // what its values look like, "*" for anything
	Initial  string // what it is where nothing sets it, "" if there is no such value
	Inherits bool
}

// parseProperty reads the block of a @property rule. It reports false for one
// that a browser ignores: it needs a syntax and inherits, and an initial value
// unless anything goes.
func parseProperty(prelude, body string) (name string, p Property, ok bool) {
	d := ReadPropertyRule(prelude, body)
	if !strings.HasPrefix(d.Name, "--") || len(d.Name) < 3 || d.Syntax == nil || d.Inherits == "" {
		return d.Name, p, false
	}
	p, err := NewProperty(*d.Syntax, d.Inherits == "true", d.Initial)
	return d.Name, p, err == nil
}

// PropertyRule is what a @property rule says, which can be too little.
type PropertyRule struct {
	Name     string
	Syntax   *string
	Inherits string // "true", "false" or ""
	Initial  *string
}

func validSyntax(s string) bool {
	_, ok := ParseSyntax(s)
	return ok
}

// ReadPropertyRule reads a @property rule.
func ReadPropertyRule(prelude, body string) (r PropertyRule) {
	name, rest := syntaxWord(strings.TrimSpace(prelude))
	if rest == "" {
		r.Name = name
	}
	for _, d := range splitSemi(body) {
		k, v, _ := strings.Cut(d, ":")
		switch v = strings.TrimSpace(v); strings.ToLower(strings.TrimSpace(k)) {
		case "syntax":
			if len(v) > 1 && (v[0] == '"' || v[0] == '\'') && skipString(v, 0) == len(v) {
				if v = stringText(v); validSyntax(v) { // else an earlier one stays
					r.Syntax = &v
				}
			}
		case "inherits":
			if low := strings.ToLower(v); low == "true" || low == "false" {
				r.Inherits = low
			}
		case "initial-value":
			r.Initial = &v
		}
	}
	return r
}

// String is the rule as scripts read it.
func (r PropertyRule) String() string {
	s := "@property " + escapeName(r.Name) + " {"
	if r.Syntax != nil {
		s += " syntax: " + quoted(*r.Syntax) + ";"
	}
	if r.Inherits != "" {
		s += " inherits: " + r.Inherits + ";"
	}
	if r.Initial != nil && *r.Initial != "" {
		s += " initial-value: " + *r.Initial + ";"
	}
	return s + " }"
}

// escapeName writes a name (CSSOM, "serialize an identifier").
func escapeName(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case r == 0:
			b.WriteRune(0xfffd)
		case r < 0x20 || r == 0x7f || r >= '0' && r <= '9' && (i == 0 || i == 1 && name[0] == '-'):
			b.WriteString("\\" + strconv.FormatInt(int64(r), 16) + " ")
		case r >= 0x80 || r == '-' && name != "-" || r == '_' || r >= '0' && r <= '9' || r|0x20 >= 'a' && r|0x20 <= 'z':
			b.WriteRune(r)
		default:
			b.WriteString("\\" + string(r))
		}
	}
	return b.String()
}

// stringText is what a string with its quotes says.
func stringText(v string) string {
	v = v[1 : len(v)-1]
	if !strings.Contains(v, "\\") {
		return v
	}
	var b strings.Builder
	for v != "" {
		i := strings.IndexByte(v, '\\')
		if i < 0 {
			b.WriteString(v)
			break
		}
		b.WriteString(v[:i])
		v = v[i:]
		end := 2
		for end < len(v) && end < 7 && strings.IndexByte("0123456789abcdefABCDEF", v[end-1]) >= 0 && strings.IndexByte("0123456789abcdefABCDEF", v[end]) >= 0 {
			end++
		}
		if end < len(v) && v[end] == ' ' && strings.IndexByte("0123456789abcdefABCDEF", v[1]) >= 0 {
			end++
		}
		word, _ := syntaxWord(v[:min(end, len(v))])
		b.WriteString(word)
		v = v[min(end, len(v)):]
	}
	return b.String()
}

// Registered is what the custom property name is registered as, if it is.
func (s *Styler) Registered(name string) (p Property, ok bool) {
	if s.rs != nil {
		p, ok = s.rs.props[name]
	}
	return p, ok
}

// Fits reports whether v is a value for p.
func (p Property) Fits(v string) bool { return p.fits(v) }

// Register makes props the custom properties that scripts have registered, which
// win over the rules of sheets. props must not be modified afterwards.
func (s *Styler) Register(props map[string]Property) {
	if len(props) == 0 && len(s.registered) == 0 {
		return
	}
	s.registered = props
	s.rs.register(props)
	s.built = false
}

// pickProps finds the @property rules that count where on has which of
// rs.media match: the last one in the strongest layer.
func (rs *RuleSet) pickProps(on []bool) {
	if rs.props, rs.sheetProps = nil, nil; len(rs.registers) == 0 {
		return
	}
	rs.props = map[string]Property{}
	place := map[string]uint16{}
	for _, c := range rs.registers {
		if c.media >= 0 && !on[c.media] || c.r.place < place[c.r.prop] {
			continue
		}
		place[c.r.prop] = c.r.place
		rs.props[c.r.prop] = c.r.reg
	}
}

func (rs *RuleSet) register(props map[string]Property) {
	if rs.sheetProps == nil {
		rs.sheetProps = rs.props
	}
	if rs.props = rs.sheetProps; len(props) == 0 {
		return
	}
	rs.props = make(map[string]Property, len(rs.sheetProps)+len(props))
	maps.Copy(rs.props, rs.sheetProps)
	maps.Copy(rs.props, props)
}

// initial is what the root element inherits.
func (rs *RuleSet) initial(on *Screen) *Style {
	st := on.initial()
	if len(rs.props) > 0 {
		own := make(map[string]string, len(rs.props))
		props, cloned := rs.props, false
		for name, p := range rs.props {
			if p.typed() {
				if v := p.compute(p.Initial, st, on.toPx); v != p.Initial {
					if p.Initial = v; !cloned {
						props, cloned = maps.Clone(rs.props), true
					}
					props[name] = p
				}
			}
			own[name] = p.Initial
		}
		st.Vars = &Vars{own: own, props: props}
	}
	st.tries = rs.tries
	if len(rs.counts) > 0 {
		st.Numerals = &Numerals{rs.counts}
	}
	return st
}

// declare returns the custom properties of an element that declares own, whose
// parent has those of v. inherit are those it takes from the parent by name.
// compute gives a value of a registered one as others see it; nil leaves it as
// it is written.
func (v *Vars) declare(own map[string]string, inherit []string, compute func(name string, p Property, val string) string) *Vars {
	base := v.inherited()
	for _, name := range inherit {
		if val := v.Get(name); val != base.Get(name) {
			own[name] = val
		}
	}
	if base == nil || len(own) < manyVars || compute != nil {
		return base.put(own, v, compute)
	}
	key := varsKey(own)
	st, ok := base.over[key]
	if !ok {
		st = base.put(own, v, nil)
		if base.over == nil || len(base.over) >= maxOver {
			base.over = map[uint64]*Vars{}
		}
		base.over[key] = st
	}
	return st
}

// put returns base with what an element declares, whose parent has around.
func (base *Vars) put(own map[string]string, around *Vars, compute func(name string, p Property, val string) string) *Vars {
	var settle func(name, val string) string
	if base != nil && len(base.props) > 0 {
		settle = func(name, val string) string {
			p, ok := base.props[name]
			if !ok {
				return val
			}
			switch wide := parseWide(val); {
			case wide == wideInherit:
				return around.Get(name)
			case val == "" && !p.typed():
				return "" // others have the fallback of their var()
			case val == "" || wide != notWide || !p.fits(val): // needs something that isn't there, or is something else
				if p.Inherits && wide != wideInitial {
					return base.Get(name)
				}
				return p.Initial
			}
			if compute != nil && p.typed() {
				val = compute(name, p, val)
			}
			return val
		}
	}
	base.expand(own, settle)
	if settle == nil {
		return base.With(own)
	}
	var local map[string]string
	for name, val := range own {
		p, ok := base.props[name]
		if !ok {
			continue
		}
		if !p.Inherits {
			if val != p.Initial {
				if local == nil {
					local = map[string]string{}
				}
				local[name] = val
			}
			delete(own, name)
		}
	}
	st := base.With(own)
	if local != nil {
		st = &Vars{parent: st, own: local, local: true, props: base.props}
	}
	return st
}

// inherited is what the children of an element with v get.
func (v *Vars) inherited() *Vars {
	if v != nil && v.local {
		return v.parent
	}
	return v
}

// withEnv puts the values of env() into s. This is no phone: nothing covers a
// part of the window.
func withEnv(s string) string { return EnvIn(s, nil) }

// EnvIn puts the values of env() into s that are, by their names, or with nil those of
// a common window.
func EnvIn(s string, are map[string]string) string {
	for from := 0; ; {
		i := strings.Index(s[from:], "env(")
		if i < 0 {
			return s
		}
		i += from
		end, depth := i+4, 1
		for ; end < len(s) && depth > 0; end++ {
			switch s[end] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		if depth > 0 {
			return s
		}
		name, other, has := strings.Cut(s[i+4:end-1], ",")
		name = strings.TrimSpace(name)
		val := strings.TrimSpace(other)
		switch {
		case i > 0 && isNameByte(s[i-1]):
			from = i + 4
			continue
		case are != nil && are[name] == "":
			from = i + 4
			continue
		case are != nil:
			val = are[name]
		case name == "preferred-text-scale":
			val = "1"
		case strings.HasPrefix(name, "safe-area-") || strings.HasPrefix(name, "keyboard-inset-"):
			val = "0px"
		case !has:
			from = i + 4
			continue
		}
		s = s[:i] + val + s[end:]
		from = i
	}
}

// registered is what the page has registered name as, if it has.
func (v *Vars) registered(name string) (p Property) {
	if v != nil {
		p = v.props[name]
	}
	return p
}
