package css

import (
	"slices"
	"sort"
	"strings"

	"godeep/pkg/web/dom"
)

// Style sheets as they are written, for the developer tools: every rule and
// declaration with its place in the text, also what is commented out or wrong. A
// page's own styles come from Parse, which keeps none of this.

// Span is a part of a text, in bytes.
type Span struct{ From, To int }

// Of is that part of text.
func (s Span) Of(text string) string { return text[s.From:s.To] }

// Source is a sheet.
type Source struct {
	Text   string
	Rules  []*SourceRule
	Origin Origin
	Scope  *dom.Node // the shadow root that it is in, or nil
	Wrong  []WrongRule
	in     []Around
}

// SourceRule is a rule of a sheet.
type SourceRule struct {
	Kind  string // "style", or the name of an at-rule, or "keyframe"
	Up    *SourceRule
	Sheet *Source
	Head  Span // what stands before the block, without the name of an at-rule
	Body  Span // between the braces
	Decls Span // the part of Body with the declarations
	// Selectors are the parts of the Head of a style rule. Bare declarations behind a
	// rule in a rule are a style rule without them.
	Selectors []Span
	Props     []SourceProp
	Rules     []*SourceRule

	layers  []string // that a @layer rule names, with those around it
	media   string   // around it
	sels    []sourceSel
	parents *parents
	from    []int // which of Selectors each one there comes from
}

// sourceSel is what one written selector comes to, with those around it.
type sourceSel struct {
	r  Rule
	of int // in SourceRule.Selectors
}

// SourceProp is a declaration.
type SourceProp struct {
	Name, Value string // as written; Value has the !important
	Important   bool
	Off         bool   // it is commented out
	OK          bool   // the property exists and takes the value
	At          Span   // with the semicolon, or the comment's marks
	Meant       string // the value in quirks mode, if that is another
}

// Quirks reads the declarations of l as in quirks mode.
func Quirks(l []SourceProp) {
	for i, p := range l {
		if v := QuirkyValue(strings.ToLower(p.Name), p.Value); !p.Off && v != p.Value {
			val := v
			if p.Important {
				val = strings.TrimSpace(v[:strings.LastIndexByte(v, '!')])
			}
			l[i].Meant, l[i].OK = v, Supports == nil || Supports("("+p.Name+": "+val+")")
		}
	}
}

// NewSource reads a sheet that is in others, as in NewBlockIn. scope is the shadow
// root of its tree, or nil.
func NewSource(text string, origin Origin, in []Around, scope *dom.Node) *Source {
	s := &Source{Text: text, Origin: origin, Scope: scope, in: in}
	r := &sourceReader{s: text, sheet: s}
	top := &SourceRule{Sheet: s}
	r.rules(top, len(text))
	for _, k := range top.Rules {
		k.Up = nil
	}
	s.Rules = top.Rules
	base := Rule{ruleText: &ruleText{}}
	for i := len(in) - 1; i >= 0; i-- {
		base = base.within(in[i].Media, in[i].Layer)
	}
	for _, k := range s.Rules {
		k.settle(base, nil)
	}
	return s
}

// ReadDecls reads declarations alone, as those of a style attribute.
func ReadDecls(text string) []SourceProp {
	r := &sourceReader{s: text, sheet: &Source{Text: text}}
	rule := &SourceRule{Kind: "style", Body: Span{0, len(text)}}
	r.body(rule)
	return rule.Props
}

// Walk calls fn for all rules, each before those in it.
func (s *Source) Walk(fn func(*SourceRule)) { walkRules(s.Rules, fn) }

func walkRules(l []*SourceRule, fn func(*SourceRule)) {
	for _, r := range l {
		fn(r)
		walkRules(r.Rules, fn)
	}
}

// within is r in a media query and a layer, where they aren't "".
func (r Rule) within(media, layer string) Rule {
	if media == "" && layer == "" {
		return r
	}
	r = r.own()
	if layer != "" {
		if r.Layer != "" {
			layer += "." + r.Layer
		}
		r.Layer = layer
	}
	if media != "" {
		if r.Media != "" {
			media += mediaWithin + r.Media
		}
		r.Media = media
	}
	return r
}

// settle finds what the rule and those in it are for. in has the conditions around
// it and p the rule.
func (r *SourceRule) settle(in Rule, p *parents) {
	head := strings.TrimSpace(stripComments(r.Head.Of(r.Sheet.Text)))
	in = in.own()
	in.Origin = r.Sheet.Origin
	switch r.Kind {
	case "style":
		if len(r.Selectors) == 0 { // as the rule around it
			if p != nil {
				r.take(in, p, 0)
				up := r.Up
				for up != nil && up.parents != p {
					up = up.Up
				}
				if up != nil {
					for i := range r.sels {
						r.sels[i].of = up.from[i]
					}
				}
			}
			return
		}
		all := &parents{}
		for i, at := range r.Selectors {
			text := strings.TrimSpace(stripComments(at.Of(r.Sheet.Text)))
			var of *parents
			read := func(text string) *parents {
				if p == nil {
					return topParents(text)
				}
				return p.in(text)
			}
			if of = read(text); len(of.sels) == 0 {
				if host, name := insideControl(text); name != "" {
					of = read(host)
					for i := range of.sels {
						of.sels[i].PseudoElem = name
						of.spec[i] = of.sels[i].Spec()
					}
				}
			}
			r.take(in, of, i)
			for range of.sels {
				r.from = append(r.from, i)
			}
			all.sels, all.text, all.spec = append(all.sels, of.sels...), append(all.text, of.text...), append(all.spec, of.spec...)
		}
		r.parents, p = all, all
	case "media":
		if head != "" {
			if in.Media != "" {
				head = in.Media + mediaWithin + head
			}
			in.Media = head
		}
	case "supports":
		if Supports != nil && !Supports(head) {
			return
		}
	case "container":
		in.In = append(slices.Clone(in.In), parseContainerQuery(head))
	case "layer":
		name := unnamedLayer()
		if names := layerNames(head); len(names) > 0 {
			name = names[0]
		}
		if in.Layer != "" {
			name = in.Layer + "." + name
		}
		in.Layer, r.layers, r.media = name, []string{name}, in.Media
	case "layer-order":
		for _, name := range layerNames(head) {
			if in.Layer != "" {
				name = in.Layer + "." + name
			}
			r.layers = append(r.layers, name)
		}
		r.media = in.Media
		return
	case "starting-style":
		if head != "" {
			return
		}
		in.starts = true
	case "scope":
		sc, ok := newScoping(head, p)
		if !ok {
			return
		}
		in.scopes, p = append(slices.Clone(in.scopes), sc), scopeParents()
	default:
		return
	}
	for _, k := range r.Rules {
		k.settle(in, p)
	}
}

func (r *SourceRule) take(in Rule, p *parents, of int) {
	for i, sel := range p.sels {
		in = in.own()
		in.Sel, in.Spec = sel, p.spec[i]
		r.sels = append(r.sels, sourceSel{in, of})
	}
}

// Drop takes out the rules that stand in one of the places gone.
func (s *Source) Drop(gone []Span) {
	if len(gone) == 0 {
		return
	}
	s.Rules = slices.DeleteFunc(s.Rules, func(r *SourceRule) bool {
		i := sort.Search(len(gone), func(i int) bool { return gone[i].To > r.Head.From })
		return i < len(gone) && gone[i].From <= r.Head.From
	})
}

// Specificity is that of the selector i of a style rule, and of the simple ones it
// is made of, with their texts.
func (r *SourceRule) Specificity(i int) (all [3]int, of []SelectorPart) {
	text := strings.TrimSpace(stripComments(r.Selectors[i].Of(r.Sheet.Text)))
	var around [3]int
	for up := r.Up; up != nil; up = up.Up {
		if up.parents != nil {
			around = up.parents.most()
			break
		}
	}
	for _, t := range simpleSelectors(text) {
		var spec [3]int
		if t == "&" {
			spec = around
		} else if sel, err := parseSelector(t); err == nil {
			spec = sel.Spec()
		} else if t[0] == ':' {
			spec[2] = 1
			if !strings.HasPrefix(t, "::") {
				spec = [3]int{0, 1, 0}
			}
		}
		if spec == [3]int{} {
			continue
		}
		for k := range all {
			all[k] += spec[k]
		}
		if t[0] == '[' {
			t = attrText(t)
		}
		of = append(of, SelectorPart{TwoColons(t), spec})
	}
	return all, of
}

// SelectorPart is a simple selector and its specificity.
type SelectorPart struct {
	Text string
	Spec [3]int
}

// simpleSelectors takes a selector apart, without what combines them.
func simpleSelectors(s string) (out []string) {
	for i := 0; i < len(s); {
		from := i
		switch c := s[i]; {
		case isSpace(c) || strings.IndexByte(">+~|", c) >= 0:
			i++
			continue
		case c == '[':
			i = min(closeAt(s, i, ']')+1, len(s))
		case c == '*' || c == '&':
			i++
		default:
			for i < len(s) && strings.IndexByte(".#:", s[i]) >= 0 {
				i++
			}
			for i < len(s) && (inPseudoName(s[i]) || s[i] == '\\' || s[i] >= 0x80) {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			i = min(i, len(s))
			if i < len(s) && s[i] == '(' {
				i = min(closeAt(s, i, ')')+1, len(s))
			}
			if i == from {
				i++
			}
		}
		out = append(out, s[from:i])
	}
	return out
}

// sourceReader reads a sheet with its comments.
type sourceReader struct {
	s     string
	i     int
	sheet *Source

	imported, begun bool // there was an @import; or a rule that none comes after
}

// comment is where the comment at i ends, or i if none starts there.
func (r *sourceReader) comment(i int) int {
	if !strings.HasPrefix(r.s[i:], "/*") {
		return i
	}
	if n := strings.Index(r.s[i+2:], "*/"); n >= 0 {
		return i + 2 + n + 2
	}
	return len(r.s)
}

// blank moves past white space and comments.
func (r *sourceReader) blank(to int) {
	for r.i < to {
		if isSpace(r.s[r.i]) || r.s[r.i] == '\f' {
			r.i++
		} else if n := r.comment(r.i); n > r.i {
			r.i = min(n, to)
		} else {
			return
		}
	}
}

// find is the first of the bytes ends from i on that is in no string, comment or
// bracket, or to.
func (r *sourceReader) find(i, to int, ends string) int {
	depth := 0
	for i < to {
		c := r.s[i]
		if n := r.comment(i); n > i {
			i = n
			continue
		}
		if depth == 0 && strings.IndexByte(ends, c) >= 0 {
			return i
		}
		switch c {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(r.s, i) - 1
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth = max(depth-1, 0)
		}
		i++
	}
	return to
}

// trimmed is the span without white space at its end.
func (r *sourceReader) trimmed(from, to int) Span {
	for to > from && (isSpace(r.s[to-1]) || r.s[to-1] == '\f') {
		to--
	}
	return Span{from, to}
}

// rules reads the rules of a sheet, or in an at-rule that isn't in a style rule.
func (r *sourceReader) rules(up *SourceRule, to int) {
	for r.i < to {
		r.blank(to)
		if r.i >= to {
			return
		}
		switch {
		case r.s[r.i] == '@':
			r.at(up, to)
		case strings.HasPrefix(r.s[r.i:], "<!--"):
			r.i += 4
		case strings.HasPrefix(r.s[r.i:], "-->"):
			r.i += 3
		default:
			open := r.find(r.i, to, "{")
			if open == to {
				r.i = to
				return
			}
			r.style(up, open, to)
		}
	}
}

// style reads a rule whose selectors start at r.i.
func (r *sourceReader) style(up *SourceRule, open, to int) {
	k := &SourceRule{Kind: "style", Up: up, Sheet: r.sheet, Head: r.trimmed(r.i, open)}
	if up.Kind == "keyframes" {
		k.Kind = "keyframe"
	}
	end := r.find(open+1, to, "}")
	k.Body = Span{open + 1, end}
	good := k.Kind == "keyframe" || r.selectors(k)
	if k.Kind != "style" || good {
		r.i = open + 1
		r.body(k)
	}
	r.i = min(end+1, to)
	if good {
		up.Rules = append(up.Rules, k)
		r.begun = r.begun || up.Kind == ""
	}
}

// selectors finds the parts of k.Head. It reports whether they are all right.
func (r *sourceReader) selectors(k *SourceRule) bool {
	nested := false
	for up := k.Up; up != nil; up = up.Up {
		nested = nested || up.Kind == "style" || up.Kind == "scope"
	}
	for i := k.Head.From; ; {
		end := r.find(i, k.Head.To, ",")
		at := r.trimmed(i, end)
		if end < k.Head.To {
			at.To = end // as Chromium has it
		}
		for at.From < at.To {
			if isSpace(r.s[at.From]) {
				at.From++
			} else if n := r.comment(at.From); n > at.From {
				at.From = min(n, at.To)
			} else {
				break
			}
		}
		text := strings.TrimSpace(stripComments(at.Of(r.s)))
		if text == "" || !knownPseudos(text) {
			return false
		}
		if host, name := insideControl(text); name != "" {
			text = host
		}
		if nested {
			p := scopeParents()
			if len(p.in(text).sels) == 0 {
				return false
			}
		} else if _, err := parseSelector(strings.ReplaceAll(text, "&", ":scope")); err != nil {
			return false
		}
		k.Selectors = append(k.Selectors, at)
		if end >= k.Head.To {
			return true
		}
		i = end + 1
	}
}

// at reads the at-rule at r.i.
func (r *sourceReader) at(up *SourceRule, to int) {
	name, n := ident(r.s[r.i+1:])
	name = strings.TrimPrefix(strings.ToLower(name), "-webkit-")
	i := r.i + 1 + n
	open := r.find(i, to, "{;}")
	for i < open && isSpace(r.s[i]) {
		i++
	}
	k := &SourceRule{Kind: name, Up: up, Sheet: r.sheet, Head: r.trimmed(i, open)}
	if open == to || r.s[open] != '{' {
		k.Body = Span{open, open}
		if name == "layer" {
			k.Kind = "layer-order"
		}
		switch {
		case name == "import" && (r.begun || up.Kind != ""):
			r.wrong(WrongRule{Import: true, At: r.written(k.Head)})
		case name == "import":
			r.imported = true
		case name == "property":
			r.wrong(WrongRule{Of: "name", At: open})
		case name == "namespace" || name == "layer" && r.imported:
			r.begun = true
		}
		if name == "import" && k.Head.From < k.Head.To { // Chromium counts from behind the address
			at := k.Head.From
			switch r.s[at] {
			case '"', '\'':
				at = skipString(r.s, at)
			default:
				at = r.find(at, k.Head.To, " \t\r\n\f")
			}
			for at < k.Head.To && isSpace(r.s[at]) {
				at++
			}
			k.Head.From = min(at, k.Head.To)
		}
		up.Rules = append(up.Rules, k)
		r.i = min(open+1, to)
		return
	}
	end := r.find(open+1, to, "}")
	k.Body, k.Decls = Span{open + 1, end}, Span{open + 1, end}
	r.i = open + 1
	inStyle := name == "scope"
	for u := up; u != nil; u = u.Up {
		inStyle = inStyle || u.Kind == "style" || u.Kind == "scope" || u.Kind == "function"
	}
	known := true
	switch name {
	case "media", "supports", "container", "layer", "scope", "starting-style":
		if known = name != "container" || knownContainer(k.Head.Of(r.s)); known && inStyle {
			r.body(k)
		} else if known {
			r.rules(k, end)
		}
	case "keyframes":
		r.rules(k, end)
	case "property", "font-face", "position-try", "counter-style", "font-palette-values", "page":
		r.body(k)
		if name == "property" {
			_, _, known = parseProperty(stripComments(k.Head.Of(r.s)), stripComments(k.Body.Of(r.s)))
			r.wrongProperty(k)
		}
	case "function":
		r.body(k)
	case "font-feature-values":
		r.features(k)
	case "view-transition", "namespace":
	default:
		known = false
	}
	if known {
		up.Rules = append(up.Rules, k)
		r.begun = r.begun || up.Kind == ""
	}
	r.i = min(end+1, to)
}

// features reads the parts of a @font-feature-values rule: rules of the kind
// "font-feature" with the name of the feature as the Head.
func (r *sourceReader) features(k *SourceRule) {
	for to := k.Body.To; r.i < to; {
		if r.blank(to); r.i >= to {
			return
		}
		open := r.find(r.i, to, "{;")
		if r.s[r.i] != '@' || open == to || r.s[open] == ';' {
			r.i = min(open+1, to)
			continue
		}
		_, n := ident(r.s[r.i+1:])
		part := &SourceRule{Kind: "font-feature", Up: k, Sheet: r.sheet, Head: Span{r.i + 1, r.i + 1 + n}}
		part.Body = Span{open + 1, r.find(open+1, to, "}")}
		r.i = open + 1
		r.body(part)
		k.Rules = append(k.Rules, part)
		r.i = min(part.Body.To+1, to)
	}
}

func (r *SourceRule) inFunction() bool {
	for ; r != nil; r = r.Up {
		if r.Kind == "function" {
			return true
		}
	}
	return false
}

// body reads declarations, with rules among them, up to the end of k.Body.
func (r *sourceReader) body(k *SourceRule) {
	to := k.Body.To
	r.i = max(r.i, k.Body.From)
	k.Decls = k.Body
	var props []SourceProp // since the last rule
	group := slices.Contains([]string{"media", "supports", "container", "layer", "scope", "starting-style", "function"}, k.Kind)
	inFunction := k.inFunction()
	// Chromium's tools show bare declarations also where none of them counts.
	all := !inFunction && (k.Kind == "style" || k.Up != nil && k.Up.Kind == "style")
	flush := func() {
		if len(k.Rules) == 0 && !group {
			k.Props = props
		} else if all && len(props) > 0 || slices.ContainsFunc(props, func(p SourceProp) bool { return p.OK && !p.Off }) {
			at := Span{props[0].At.From, props[len(props)-1].At.To}
			k.Rules = append(k.Rules, &SourceRule{Kind: "style", Up: k, Sheet: k.Sheet, Head: Span{at.From, at.From}, Body: at, Decls: at, Props: props})
		}
		props = nil
	}
	among := func(rule func()) {
		n, kept := len(k.Rules), props
		flush()
		at := len(k.Rules)
		if rule(); len(k.Rules) == at { // it was none
			k.Rules, props = k.Rules[:n], kept
		}
	}
	for r.i < to {
		if c := r.s[r.i]; isSpace(c) || c == '\f' || c == ';' {
			r.i++
			continue
		}
		if n := r.comment(r.i); n > r.i {
			if p, ok := commentedOut(r.s[r.i:n]); ok {
				p.At = Span{r.i, n}
				props = append(props, p)
			}
			r.i = min(n, to)
			continue
		}
		if r.s[r.i] == '@' {
			among(func() { r.at(k, to) })
			continue
		}
		stop := r.find(r.i, to, "{;")
		if stop < to && r.s[stop] == '{' && !strings.HasPrefix(r.s[r.i:], "--") && k.Kind != "font-face" && k.Kind != "property" {
			among(func() { r.style(k, stop, to) })
			continue
		}
		end := r.find(r.i, to, ";")
		if p, ok := r.declaration(r.i, end); ok {
			p.OK = p.OK || inFunction && strings.EqualFold(p.Name, "result") || k.Kind != "style" && k.Kind != "keyframe" && !group && k.Kind != "position-try"
			if p.At.To = end; end < to {
				p.At.To++
			}
			props = append(props, p)
		}
		r.i = min(end+1, to)
	}
	flush()
	if len(k.Rules) > 0 && len(k.Props) > 0 {
		k.Decls.To = k.Props[len(k.Props)-1].At.To
	}
}

func (r *sourceReader) declaration(from, to int) (p SourceProp, ok bool) {
	colon := r.find(from, to, ":")
	if colon == to {
		return p, false
	}
	p = SourceProp{Name: strings.TrimSpace(r.s[from:colon]), Value: strings.TrimSpace(r.s[colon+1 : to]), At: Span{from, to}}
	p.Value = strings.TrimSuffix(p.Value, ";") // in a comment without an end
	bare := strings.TrimSpace(stripComments(p.Name))
	name, n := ident(bare)
	if n != len(bare) || name == "" {
		return p, false
	}
	val := strings.TrimSpace(stripComments(p.Value))
	if i := strings.LastIndexByte(val, '!'); i >= 0 && strings.EqualFold(strings.TrimSpace(val[i+1:]), "important") {
		p.Important, val = true, strings.TrimSpace(val[:i])
	}
	p.OK = strings.HasPrefix(name, "--") || Supports == nil || val != "" && Supports("("+name+": "+val+")")
	return p, true
}

// commentedOut is the declaration that a comment has, if there is nothing else in it.
func commentedOut(comment string) (SourceProp, bool) {
	text, ok := strings.CutSuffix(comment[2:], "*/")
	text = strings.TrimSpace(text)
	if !ok || text == "" {
		return SourceProp{}, false
	}
	r := &sourceReader{s: text}
	end := r.find(0, len(text), ";")
	if end < len(text)-1 {
		return SourceProp{}, false
	}
	p, ok := r.declaration(0, end)
	if !ok || !p.OK && !strings.HasPrefix(p.Name, "-moz-") && !strings.HasPrefix(p.Name, "-o-") && !strings.HasPrefix(p.Name, "-webkit-") && !strings.HasPrefix(p.Name, "-ms-") {
		return p, false
	}
	p.Off, p.Important, p.OK = true, false, true
	return p, true
}

// For is s for the tree of another shadow root, or for the document if that's nil: scripts
// give several trees one sheet. The rules are the same ones.
func (s *Source) For(scope *dom.Node) *Source {
	if s.Scope == scope {
		return s
	}
	c := *s
	c.Scope = scope
	return &c
}

// insideControl splits a selector for something in one of the browser's own controls, as
// input::-webkit-datetime-edit. Pages are styled without these, as layout draws a control
// as a whole, but the tools show what is in it and the rules for that.
// Those for ::before::marker are read too, for the others in their list.
func insideControl(sel string) (host, name string) {
	at := strings.LastIndex(sel, "::")
	if at < 0 {
		return "", ""
	}
	name = strings.ToLower(sel[at+2:])
	if from := strings.ToLower(sel[:at]); name == "marker" && (strings.HasSuffix(from, "::before") || strings.HasSuffix(from, "::after")) { // the marker of a part, which pages don't have
		at = strings.LastIndex(from, "::")
		name = from[at+2:] + "-marker"
	} else if name != "details-content" && !strings.HasPrefix(name, "-webkit-") || strings.ContainsAny(name, " :()[],>+~") {
		return "", ""
	}
	if host = sel[:at]; host == "" || strings.ContainsAny(host[len(host)-1:], " >+~") {
		host += "*"
	}
	return host, name
}
