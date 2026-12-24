package css

import "strings"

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
	name = strings.TrimSpace(prelude)
	syntax, inherits, initial := "", "", ""
	for _, d := range splitSemi(body) {
		k, v, _ := strings.Cut(d, ":")
		switch v = strings.TrimSpace(v); strings.ToLower(strings.TrimSpace(k)) {
		case "syntax":
			syntax = strings.Trim(v, `"'`)
		case "inherits":
			inherits = strings.ToLower(v)
		case "initial-value":
			initial = v
			if v == "" {
				initial = " " // empty, which isn't the same as not there
			}
		}
	}
	ok = strings.HasPrefix(name, "--") && syntax != "" && (inherits == "true" || inherits == "false") && (syntax == "*" || initial != "")
	return name, Property{Syntax: syntax, Initial: withEnv(initial), Inherits: inherits == "true"}, ok
}

// initial is what the root element inherits.
func (rs *RuleSet) initial(on *Screen) *Style {
	st := on.initial()
	if len(rs.props) > 0 {
		own := make(map[string]string, len(rs.props))
		for name, p := range rs.props {
			own[name] = p.Initial
		}
		st.Vars = &Vars{own: own, props: rs.props}
	}
	st.tries = rs.tries
	if len(rs.counts) > 0 {
		st.Numerals = &Numerals{rs.counts}
	}
	return st
}

// declare returns the custom properties of an element that declares own, whose
// parent has those of v. inherit are those it takes from the parent by name.
func (v *Vars) declare(own map[string]string, inherit []string) *Vars {
	base := v.inherited()
	for _, name := range inherit {
		if val := v.Get(name); val != base.Get(name) {
			own[name] = val
		}
	}
	if base == nil || len(own) < manyVars {
		return base.put(own)
	}
	key := varsKey(own)
	st, ok := base.over[key]
	if !ok {
		st = base.put(own)
		if base.over == nil || len(base.over) >= maxOver {
			base.over = map[uint64]*Vars{}
		}
		base.over[key] = st
	}
	return st
}

// put returns base with what an element declares.
func (base *Vars) put(own map[string]string) *Vars {
	base.expand(own)
	if base == nil || len(base.props) == 0 {
		return base.With(own)
	}
	var local map[string]string
	for name, val := range own {
		p, ok := base.props[name]
		if !ok {
			continue
		}
		if val == "" { // needs something that isn't there
			val = p.Initial
			if p.Inherits {
				val = base.Get(name)
			}
			own[name] = val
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
func withEnv(s string) string {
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
