package css

import "strings"

// Style rules in style rules (CSS Nesting 1).

// parents are the selectors of the rule that others are in.
type parents struct {
	sels []Selector
	text []string // as written, or as they came out of the rules around them
	spec [][3]int
	// scoped: they are the root of a @scope, which a selector can also name
	// by :scope.
	scoped bool
}

func (p *parents) most() (m [3]int) {
	for _, s := range p.spec {
		if compareSpec(s, m) > 0 {
			m = s
		}
	}
	return m
}

func compareSpec(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

func (p *parents) add(text string, sel Selector, spec [3]int) {
	p.sels, p.text, p.spec = append(p.sels, sel), append(p.text, text), append(p.spec, spec)
}

func topParents(prelude string) *parents {
	p := &parents{}
	for _, t := range splitTop(prelude, ',') {
		if sel, err := parseSelector(t); err == nil {
			p.add(strings.TrimSpace(t), sel, sel.Spec())
		}
	}
	return p
}

// in resolves the prelude of a rule in p. & stands for all of p at once, with
// the specificity of the strongest. Where it comes first a selector for each
// of them does the same, and is found faster.
func (p *parents) in(prelude string) *parents {
	out := &parents{}
	if len(p.sels) == 0 {
		return out
	}
	most := p.most()
	for _, t := range splitTop(prelude, ',') {
		if t = strings.TrimSpace(t); t == "" {
			return &parents{}
		}
		at := ampersands(t)
		switch {
		case len(at) == 0 && p.scoped && strings.Contains(strings.ToLower(t), ":scope"):
			if sel, err := parseSelector(t); err == nil {
				out.add(t, sel, sel.Spec())
			}
			continue
		case len(at) == 0:
			t, at = "& "+t, []int{0}
		case strings.IndexByte(">+~", t[0]) >= 0:
			t = "& " + t
			for i := range at {
				at[i] += 2
			}
			at = append([]int{0}, at...)
		}
		rest := t[1:]
		if len(at) == 1 && at[0] == 0 && (rest == "" || strings.IndexByte(" \t\n>+~.#[:", rest[0]) >= 0) {
			for i, up := range p.text {
				sel, err := parseSelector(up + rest)
				if err != nil {
					continue
				}
				spec, own := sel.Spec(), p.sels[i].Spec()
				for j := range spec {
					spec[j] += most[j] - own[j]
				}
				out.add(up+rest, sel, spec)
			}
			continue
		}
		var b strings.Builder
		from, all := 0, ":is("+strings.Join(p.text, ",")+")"
		for _, i := range at {
			b.WriteString(t[from:i])
			b.WriteString(all)
			from = i + 1
		}
		b.WriteString(t[from:])
		if sel, err := parseSelector(b.String()); err == nil {
			out.add(b.String(), sel, sel.Spec())
		}
	}
	return out
}

// ampersands are where s has an & that isn't in a string or an attribute.
func ampersands(s string) (at []int) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '[':
			if n := strings.IndexByte(s[i:], ']'); n > 0 {
				i += n
			}
		case '&':
			at = append(at, i)
		}
	}
	return at
}

func (p *parents) rules(decls, rest []Decl, origin Origin, rules *[]Rule) {
	for i, sel := range p.sels {
		*rules = append(*rules, Rule{ruleText: &ruleText{Sel: sel, Decls: decls, Rest: rest, Spec: p.spec[i]}, Origin: origin})
	}
}

// parseNested reads the body of a rule with others in it.
func parseNested(body string, p *parents, origin Origin, order *int, rules *[]Rule) {
	own := 0 // where the declarations begin that aren't in a rule yet
	flush := func(to int) {
		if strings.TrimSpace(body[own:to]) != "" {
			if decls, rest := parseRule(body[own:to], order); len(decls)+len(rest) > 0 {
				p.rules(decls, rest, origin, rules)
			}
		}
	}
	for i := 0; i < len(body); {
		for i < len(body) && (isSpace(body[i]) || body[i] == ';') {
			i++
		}
		if i == len(body) {
			break
		}
		from, depth := i, 0
	scan:
		for ; i < len(body); i++ {
			switch body[i] {
			case '\\':
				i++
			case '"', '\'':
				i = skipString(body, i) - 1
			case '(':
				depth++
			case ')':
				depth = max(depth-1, 0)
			case ';':
				if depth == 0 {
					break scan
				}
			case '{':
				if strings.HasPrefix(body[from:], "--") { // a value with braces
					_, end := readBlock(body, i)
					i = end - 1
					continue
				}
				break scan
			}
		}
		if i >= len(body) || body[i] != '{' {
			continue
		}
		flush(from)
		if body[from] == '@' {
			i = consumeAt(body, from, p, origin, order, rules, func(inner string) []Rule {
				var out []Rule
				parseNested(inner, p, origin, order, &out)
				return out
			})
		} else {
			inner, after := readBlock(body, i)
			parseNested(inner, p.in(body[from:i]), origin, order, rules)
			i = after
		}
		own = i
	}
	flush(len(body))
}
