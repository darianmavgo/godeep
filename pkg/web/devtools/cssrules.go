package devtools

import (
	"cmp"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
)

// obj is an object of the protocol.
type obj = map[string]any

// styled is the node of a call that asks for the styles of an element, or of a
// pseudo-element, whose name is in part then.
func (a *styles) styled(id int) (n *dom.Node, part string, err error) {
	if n, err = a.nodes().Element(id); err != nil {
		return nil, "", err
	}
	if of, tag := PseudoOf(n); of != nil {
		n, part = of, strings.TrimPrefix(tag, "::")
	}
	a.p = a.pageOf(n)
	return n, part, nil
}

func (a *styles) node(c *Call) (n *dom.Node, part string, err error) {
	var in struct{ NodeID int }
	if err := c.Bind(&in); err != nil {
		return nil, "", err
	}
	return a.styled(in.NodeID)
}

// declaration is a CSSProperty.
type declaration struct {
	Name      string        `json:"name"`
	Value     string        `json:"value"`
	Important bool          `json:"important,omitempty"`
	Implicit  *bool         `json:"implicit,omitempty"`
	Text      string        `json:"text,omitempty"`
	ParsedOK  *bool         `json:"parsedOk,omitempty"`
	Disabled  *bool         `json:"disabled,omitempty"`
	Range     *sourceRange  `json:"range,omitempty"`
	Longhands []declaration `json:"longhandProperties,omitempty"`
}

var yes, no = true, false

// partsOfBorder are the shorthands that the longhands of border count for.
var partsOfBorder = []string{"border-width", "border-style", "border-color", "border-image"}

// wide are the keywords that any property takes.
var wide = []string{"inherit", "initial", "unset", "revert", "revert-layer"}

func plain(value string, important bool) string {
	if important {
		return value + " !important"
	}
	return value
}

// block is a CSSStyle with declarations as they are written, of which o is the sheet if
// they have places in one.
func block(o *openSheet, props []css.SourceProp) obj {
	list := []declaration{}
	var text strings.Builder
	from := map[string]string{} // longhand -> the shorthand that set it last
	strong := map[string]bool{}
	hidden := map[string]bool{}
	called := false
	for _, p := range props {
		meant := cmp.Or(p.Meant, p.Value)
		if !p.OK && js.KnownProperty(p.Name) {
			if v := asVar(meant); v != meant && (p.Important || css.WellFormed(meant)) {
				meant, p.OK, called = v, true, true
			}
		}
		value := meant
		if p.Important {
			value = strings.TrimSpace(value[:strings.LastIndexByte(value, '!')])
		}
		d := declaration{Name: p.Name, Value: p.Value}
		if o != nil {
			d.Important, d.Text, d.Range, d.Disabled = p.Important, p.At.Of(o.Text), o.at(p.At), &yes
			if !p.Off {
				d.Implicit, d.Disabled = &no, &no
			}
		}
		if !p.OK {
			d.ParsedOK = &no
		}
		for _, l := range js.Longhands(p.Name, beforeVar(value)) {
			if o == nil || slices.Contains(wide, strings.ToLower(value)) {
				break
			}
			d.Longhands = append(d.Longhands, declaration{Name: l.Name, Value: plain(l.Value, p.Important), Important: p.Important})
		}
		if o != nil {
			list = append(list, d)
		}
		if p.Off || !p.OK {
			continue
		}
		text.WriteString(p.Name + ":" + meant + ";")
		name := js.CanonicalProperty(p.Name)
		parts := js.ShorthandParts(name)
		if parts == nil {
			parts = []string{name}
		}
		for _, l := range parts {
			if strong[l] && !p.Important {
				continue
			}
			strong[l], hidden[l] = p.Important, false
			if from[l] = name; l == name {
				from[l] = ""
			} else if name == "border" && !hasVar(value) {
				for _, s := range partsOfBorder {
					if slices.Contains(js.ShorthandParts(s), l) {
						from[l] = s
					}
				}
				hidden[l] = strings.HasPrefix(l, "border-image")
			}
		}
	}
	set := js.Declarations(text.String())
	if called {
		for i := range set {
			set[i].Value = asCall(set[i].Value)
		}
	}
	slices.SortStableFunc(set, func(a, b js.Declared) int { // Chromium keeps them this way
		switch {
		case a.Important == b.Important:
			return 0
		case b.Important:
			return -1
		}
		return 1
	})
	shorts := []obj{}
	said := map[string]bool{}
	for i, d := range set {
		if d.Name == "font-family" {
			d.Value = plainFamilies(d.Value)
			set[i].Value = d.Value
		}
		one := declaration{Name: d.Name, Value: plain(d.Value, d.Important), Important: d.Important}
		if hidden[d.Name] {
			one.Implicit = &yes
		}
		list = append(list, one)
		if s := from[d.Name]; s != "" && !said[s] {
			said[s] = true
			v := js.ShorthandOf(s, set)
			if v == "" { // its parts, one by one
				var parts []string
				for _, l := range set {
					if from[l.Name] == s && !hidden[l.Name] && l.Value != "" && l.Value != "initial" {
						parts = append(parts, l.Value)
					}
				}
				v = strings.Join(parts, " ")
			}
			if called {
				v = asCall(v)
			}
			e := obj{"name": s, "value": plain(v, d.Important)}
			if d.Important {
				e["important"] = true
			}
			shorts = append(shorts, e)
		}
	}
	return obj{"cssProperties": list, "shorthandEntries": shorts}
}

// ruleStyle is the CSSStyle of a rule.
func ruleStyle(o *openSheet, r *css.SourceRule) obj {
	if o.origin == "user-agent" {
		return block(nil, r.Props)
	}
	b := block(o, r.Props)
	b["styleSheetId"], b["cssText"], b["range"] = o.id, r.Decls.Of(o.Text), o.at(r.Decls)
	return b
}

// inlineStyle is that of the attribute style of n.
func (a *styles) inlineStyle(n *dom.Node) obj {
	text := n.Get("style")
	o := &openSheet{id: a.inlineID(n), lines: lineStarts(text)}
	o.Text = text
	props := css.ReadDecls(text)
	if n.Quirks() {
		css.Quirks(props)
	}
	b := block(o, props)
	b["styleSheetId"], b["cssText"], b["range"] = o.id, text, o.at(css.Span{From: 0, To: len(text)})
	fitted(a.pageOf(n), b, n, "")
	return b
}

// hintStyle is that of the attributes of n that stand for styles, or nil.
func hintStyle(n *dom.Node) obj {
	var props []css.SourceProp
	for _, h := range css.Hints(n) {
		props = append(props, css.SourceProp{Name: h[0], Value: h[1], OK: true})
	}
	if props == nil {
		return nil
	}
	b := block(nil, props)
	b["shorthandEntries"] = []obj{}
	if n.NS != "" || slices.ContainsFunc(props, func(p css.SourceProp) bool { return p.Name == "aspect-ratio" || p.Name == "-webkit-locale" }) { // said twice, or known only here
		list, shorts := []declaration{}, []obj{}
		for _, p := range props {
			if parts := js.Longhands(p.Name, p.Value); parts != nil && n.NS != "" {
				for _, l := range parts {
					list = append(list, declaration{Name: l.Name, Value: l.Value})
				}
				shorts = append(shorts, obj{"name": p.Name, "value": p.Value})
				continue
			}
			list = append(list, declaration{Name: p.Name, Value: p.Value})
		}
		b["cssProperties"], b["shorthandEntries"] = list, shorts
	}
	return b
}

func selectorList(o *openSheet, r *css.SourceRule) obj {
	of := r
	for len(of.Selectors) == 0 && of.Up != nil {
		of = of.Up
	}
	l := []obj{}
	for i, at := range r.Selectors {
		all, parts := r.Specificity(i)
		each := []obj{}
		for _, p := range parts {
			each = append(each, obj{"text": p.Text, "a": p.Spec[0], "b": p.Spec[1], "c": p.Spec[2]})
		}
		s := obj{"text": strings.TrimSpace(comments.ReplaceAllString(at.Of(o.Text), "")), "specificity": obj{"a": all[0], "b": all[1], "c": all[2], "components": each}}
		if o.origin != "user-agent" {
			s["range"] = o.at(at)
		}
		l = append(l, s)
	}
	return obj{"selectors": l, "text": css.TwoColons(ruleSelector(o, of))}
}

// ruleSelector is the selectorText of a rule: those of a rule in a rule are of the one
// around it, also where they don't say so.
func ruleSelector(o *openSheet, r *css.SourceRule) string {
	text := css.SelectorText(r.Head.Of(o.Text))
	up := r.Up
	for up != nil && up.Kind != "style" && up.Kind != "scope" {
		up = up.Up
	}
	if up == nil || up.Kind == "scope" {
		return text
	}
	l := css.SplitTop(text, ',')
	for i, s := range l {
		if s = strings.TrimSpace(s); !strings.Contains(s, "&") {
			s = "& " + s
		}
		l[i] = s
	}
	return strings.Join(l, ", ")
}

// media is a CSSMedia.
func (a *styles) media(o *openSheet, text, source string, r *css.SourceRule) obj {
	m := obj{"text": css.MediaText(text), "source": source}
	list := []obj{}
	for _, q := range a.p.MediaAsks(text) {
		each := []obj{}
		for _, n := range q.Numbers {
			e := obj{"feature": n.Feature, "unit": n.Unit, "value": n.Value}
			if n.Length {
				e["computedLength"] = int(n.Px)
			}
			each = append(each, e)
		}
		if len(each) > 0 {
			list = append(list, obj{"active": q.Active, "expressions": each})
		}
	}
	if len(list) > 0 {
		m["mediaList"] = list
	}
	if o != nil {
		m["sourceURL"] = o.Address
		if source != "linkedSheet" {
			m["styleSheetId"] = o.id
		}
		if r != nil {
			m["range"] = o.at(r.Head)
		}
	}
	return m
}

// around puts in what a rule is in, the innermost first.
func (a *styles) around(o *openSheet, r *css.SourceRule, out obj) {
	media, supports, scopes, layers, containers, starts, types := []obj{}, []obj{}, []obj{}, []obj{}, []obj{}, []obj{}, []string{}
	var nesting []string
	for up := r.Up; up != nil; up = up.Up {
		text := strings.TrimSpace(css.WithoutComments(up.Head.Of(o.Text)))
		at := obj{"text": text, "range": o.at(up.Head), "styleSheetId": o.id}
		switch up.Kind {
		case "style":
			if len(up.Selectors) > 0 {
				nesting, types = append(nesting, ruleSelector(o, up)), append(types, "StyleRule")
			}
		case "media":
			media, types = append(media, a.media(o, text, "mediaRule", up)), append(types, "MediaRule")
		case "supports":
			at["active"] = css.Supports == nil || css.Supports(text)
			supports, types = append(supports, at), append(types, "SupportsRule")
		case "layer":
			layers, types = append(layers, at), append(types, "LayerRule")
		case "scope":
			scopes, types = append(scopes, at), append(types, "ScopeRule")
		case "starting-style":
			delete(at, "text")
			name := css.Span{From: up.Head.From, To: len(strings.TrimRight(o.Text[:up.Head.From], " \t\r\n\f"))} // as Chromium has it: to the end of the word
			at["range"] = o.at(name)
			starts, types = append(starts, at), append(types, "StartingStyleRule")
		case "container":
			containers, types = append(containers, container(at, text)), append(types, "ContainerRule")
		}
	}
	for in := o; in != nil; {
		up, by := a.importer(in)
		if by != nil {
			if l := in.In[len(in.In)-1].Layer; l != "" {
				if strings.HasPrefix(l, "-import-layer-") {
					l = ""
				}
				layers, types = append(layers, obj{"text": l, "range": up.at(by.Head), "styleSheetId": up.id}), append(types, "LayerRule")
			}
		}
		if m := a.sheetMedia(in); m != nil {
			media, types = append(media, m), append(types, "MediaRule")
		}
		in = up
	}
	slices.Reverse(layers)
	out["media"], out["supports"], out["scopes"], out["layers"], out["containerQueries"] = media, supports, scopes, layers, containers
	out["startingStyles"], out["navigations"], out["ruleTypes"] = starts, []obj{}, types
	if nesting != nil {
		out["nestingSelectors"] = nesting
	}
}

// importer is the sheet that imports o, and the rule that does.
func (a *styles) importer(o *openSheet) (*openSheet, *css.SourceRule) {
	up := a.by[o.Importer()]
	if up == nil || len(o.In) == 0 {
		return nil, nil
	}
	nth := 0
	for _, r := range up.src.Rules {
		if r.Kind == "import" {
			if nth == o.Nth {
				return up, r
			}
			nth++
		}
	}
	return nil, nil
}

// sheetMedia is the CSSMedia of a whole sheet, nil if it is for all.
func (a *styles) sheetMedia(o *openSheet) obj {
	if len(o.In) == 0 || o.In[len(o.In)-1].Media == "" {
		return nil
	}
	text := o.In[len(o.In)-1].Media
	if o.Importer() != nil {
		up, by := a.importer(o)
		if up == nil {
			return nil
		}
		return a.media(up, text, "importRule", by)
	}
	if o.Owner == nil {
		m := a.media(o, text, "inlineSheet", nil)
		m["sourceURL"] = o.p.Address()
		return m
	}
	m := a.media(o, text, "linkedSheet", nil)
	m["sourceURL"] = o.p.Address()
	return m
}

// container completes a CSSContainerQuery, whose text is that without the name.
func container(q obj, text string) obj {
	full, asks := css.ContainerText(text)
	q["conditionText"], q["text"] = full, text
	if len(asks) == 0 {
		return q
	}
	q["text"] = asks[0][1]
	if asks[0][0] != "" {
		q["name"] = asks[0][0]
	}
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(strings.ToLower(asks[0][1]), w) })
	}
	both := has("aspect-ratio", "orientation")
	if w, h := has("width"), has("height"); w && h || both {
		q["physicalAxes"] = "Both"
	} else if w {
		q["physicalAxes"] = "Horizontal"
	} else if h {
		q["physicalAxes"] = "Vertical"
	}
	if w, h := has("inline-size"), has("block-size"); w && h {
		q["logicalAxes"] = "Both"
	} else if w {
		q["logicalAxes"] = "Inline"
	} else if h {
		q["logicalAxes"] = "Block"
	}
	if has("scroll-state(") {
		q["queriesScrollState"] = true
	}
	return q
}

// rule is a CSSRule. root is the shadow root of the tree that it is for, or nil.
func (a *styles) rule(o *openSheet, r *css.SourceRule, root *dom.Node) obj {
	out := obj{"origin": o.origin, "selectorList": selectorList(o, r), "style": ruleStyle(o, r)}
	if o.origin != "user-agent" {
		out["styleSheetId"] = o.id
		if root == nil {
			root = o.p.Doc
		}
		out["originTreeScopeNodeId"] = a.nodes().Backend(root)
	}
	a.around(o, r, out)
	return out
}

func (a *styles) matches(l []css.Matched, n *dom.Node, part string) []obj {
	out := []obj{}
	for _, m := range l {
		o := a.sheetOf(m.Rule)
		if o == nil || len(m.Rule.Props) == 0 && len(m.Rule.Rules) == 0 && strings.TrimSpace(m.Rule.Body.Of(o.Text)) == "" && len(m.Rule.Selectors) == 0 {
			continue
		}
		r := a.rule(o, m.Rule, m.Scope)
		fitted(o.p, r["style"].(obj), n, part)
		out = append(out, obj{"rule": r, "matchingSelectors": m.Selectors})
	}
	return out
}

func (a *styles) sheetOf(r *css.SourceRule) *openSheet {
	for _, o := range a.ua {
		if o.src == r.Sheet {
			return o
		}
	}
	for _, o := range a.sheets {
		if o.src == r.Sheet {
			return o
		}
	}
	return nil
}

func (a *styles) inspector() *css.Inspector {
	l := []*css.Source{a.agent(a.p).src}
	for _, o := range a.inTrees {
		if !o.Disabled && o.p == a.p {
			l = append(l, o.src.For(o.root))
		}
	}
	return a.p.Inspector(l)
}

// pseudos are the pseudo-elements of the protocol in Chromium's order, with the names
// that selectors have for them.
var pseudos = [][2]string{
	{"first-line", "first-line"}, {"first-letter", "first-letter"}, {"checkmark", "checkmark"}, {"before", "before"}, {"after", "after"},
	{"picker-icon", "picker-icon"}, {"marker", "marker"}, {"backdrop", "backdrop"}, {"selection", "selection"}, {"scrollbar", "-webkit-scrollbar"},
	{"scroll-marker", "scroll-marker"}, {"scroll-marker-group", "scroll-marker-group"}, {"scroll-button", "scroll-button"}, {"column", "column"},
	{"search-text", "search-text"}, {"target-text", "target-text"}, {"highlight", "highlight"}, {"spelling-error", "spelling-error"}, {"grammar-error", "grammar-error"},
	{"scrollbar-thumb", "-webkit-scrollbar-thumb"}, {"scrollbar-button", "-webkit-scrollbar-button"},
	{"scrollbar-track", "-webkit-scrollbar-track"}, {"scrollbar-track-piece", "-webkit-scrollbar-track-piece"}, {"scrollbar-corner", "-webkit-scrollbar-corner"},
	{"resizer", "-webkit-resizer"}, {"placeholder", "placeholder"}, {"file-selector-button", "file-selector-button"}, {"details-content", "details-content"},
}

var highlights = []string{"selection", "search-text", "target-text", "highlight", "spelling-error", "grammar-error"}

func isAgent(m css.Matched) bool { return m.Rule.Sheet.Origin == css.OriginUA }

func (a *styles) matched(c *Call) (any, error) {
	n, part, err := a.node(c)
	if err != nil {
		return nil, err
	}
	p := a.p
	in := a.inspector()
	own, pseudo := in.For(n)
	own = append(slices.Clip(own), throughHost(in, n)...)
	out := obj{}
	keep := func(name string) []css.Matched {
		l := pseudo[name]
		if !p.HasPart(n, name) { // none is made: the browser's rules would stand at every element
			l = slices.DeleteFunc(slices.Clone(l), isAgent)
		}
		return l
	}
	above := n.Above()
	if part != "" {
		for _, x := range pseudos {
			if x[0] == part {
				own = pseudo[x[1]]
			}
		}
		above = n
	} else {
		if a.track {
			a.use(own)
		}
		out["inlineStyle"] = a.inlineStyle(n)
		if h := hintStyle(n); h != nil {
			out["attributesStyle"] = h
		}
	}
	out["matchedCSSRules"] = a.matches(own, n, selectorName(part))
	of := []obj{}
	if part == "" {
		for _, x := range pseudos {
			if l := keep(x[1]); len(l) > 0 {
				of = append(of, obj{"pseudoType": x[0], "matches": a.matches(l, n, x[1])})
			}
		}
	}
	inherited, inheritedParts := []obj{}, []obj{}
	for up := above; up != nil; up = up.Above() {
		if up.Type != dom.TypeElement {
			continue
		}
		l, pl := in.For(up)
		e := obj{"matchedCSSRules": a.matches(l, up, "")}
		if up.HasAttr("style") && len(js.Declarations(up.Get("style"))) > 0 {
			e["inlineStyle"] = a.inlineStyle(up)
		}
		inherited = append(inherited, e)
		hl := []obj{}
		for _, name := range highlights {
			if l := slices.DeleteFunc(slices.Clone(pl[name]), isAgent); len(l) > 0 {
				hl = append(hl, obj{"pseudoType": name, "matches": a.matches(l, up, name)})
			}
		}
		inheritedParts = append(inheritedParts, obj{"pseudoElements": hl})
	}
	out["inherited"] = inherited
	if part == "" {
		out["pseudoElements"], out["inheritedPseudoElements"] = of, inheritedParts
	}
	value := func(prop string) string {
		if part != "" {
			return p.ComputedPart(n, part, prop)
		}
		return p.ComputedStyle(n, prop)
	}
	out["cssKeyframesRules"] = a.keyframes(value("animation-name"), n, selectorName(part))
	out["cssPropertyRules"], out["cssPropertyRegistrations"] = a.properties()
	at := 0
	if part == "" {
		if at = p.PlaceOf(n); at > 0 {
			out["activePositionFallbackIndex"] = at - 1
		}
	}
	if tries := a.tries(value("position-try-fallbacks"), at); len(tries) > 0 {
		out["cssPositionTryRules"] = tries
	}
	fonts := []func(string) string{value}
	var called []css.Matched
	calls := func(l []css.Matched) { called = append(called, slices.DeleteFunc(slices.Clone(l), isAgent)...) }
	calls(own)
	if part == "" {
		for _, x := range pseudos {
			calls(pseudo[x[1]])
			if len(keep(x[1])) > 0 && p.HasPart(n, x[1]) {
				fonts = append(fonts, func(prop string) string { return p.ComputedPart(n, x[1], prop) })
			}
		}
	}
	for up := above; up != nil; up = up.Above() {
		if up.Type == dom.TypeElement {
			l, pl := in.For(up)
			calls(l)
			for _, name := range highlights {
				calls(pl[name])
			}
		}
	}
	if l := a.functions(called); len(l) > 0 {
		out["cssFunctionRules"] = l
	}
	out["cssAtRules"] = a.atRules(value, fonts)
	up := n.Above()
	for up != nil && (up.ShadowHost != nil || p.Styles[up] != nil && p.Styles[up].Display == "contents") { // which have no box
		up = up.Above()
	}
	if up != nil && up.Type == dom.TypeElement {
		if id := a.nodes().Known(up); id != 0 {
			out["parentLayoutNodeId"] = id
		}
	}
	return out, nil
}

// find is the last rule of a kind that takes, or nil.
func (a *styles) find(kind string, takes func(head string) bool) (o *openSheet, found *css.SourceRule) {
	for i := len(a.sheets) - 1; i >= 0 && found == nil; i-- {
		a.sheets[i].src.Walk(func(r *css.SourceRule) {
			if r.Kind == kind && takes(strings.TrimSpace(css.WithoutComments(r.Head.Of(r.Sheet.Text)))) {
				o, found = a.sheets[i], r
			}
		})
	}
	return o, found
}

func headValue(o *openSheet, r *css.SourceRule, text string) obj {
	return obj{"text": text, "range": o.at(r.Head)}
}

func (a *styles) keyframes(names string, n *dom.Node, part string) []obj {
	out := []obj{}
	for _, name := range strings.Split(names, ",") {
		if name = strings.TrimSpace(name); name == "" || name == "none" {
			continue
		}
		o, r := a.find("keyframes", func(head string) bool { return strings.Trim(head, `"'`) == strings.Trim(name, `"'`) })
		if r == nil {
			continue
		}
		keys := []obj{}
		for _, k := range r.Rules {
			key := a.keyframe(o, k)
			fitted(o.p, key["style"].(obj), n, part)
			keys = append(keys, key)
		}
		out = append(out, obj{"animationName": headValue(o, r, strings.Trim(name, `"'`)), "keyframes": keys})
	}
	return out
}

func (a *styles) keyframe(o *openSheet, k *css.SourceRule) obj {
	return obj{"origin": o.origin, "styleSheetId": o.id, "keyText": headValue(o, k, keyText(k.Head.Of(o.Text))), "style": ruleStyle(o, k)}
}

func keyText(head string) string {
	l := strings.Split(css.WithoutComments(head), ",")
	for i, k := range l {
		switch k = strings.TrimSpace(k); strings.ToLower(k) {
		case "from":
			k = "0%"
		case "to":
			k = "100%"
		}
		l[i] = k
	}
	return strings.Join(l, ", ")
}

// described is the style of an at-rule with descriptors, which aren't properties.
func described(o *openSheet, r *css.SourceRule) obj {
	list := []declaration{}
	for i, p := range r.Props {
		if r.Kind == "font-feature" { // Chromium counts up to the next one
			p.At.To = r.Body.To
			if i+1 < len(r.Props) {
				p.At.To = r.Props[i+1].At.From
			}
		}
		d := declaration{Name: p.Name, Value: p.Value, Text: p.At.Of(o.Text), Range: o.at(p.At), Disabled: &p.Off}
		if !p.Off {
			d.Implicit = &no
		}
		list = append(list, d)
	}
	for _, p := range r.Props {
		if !p.Off && r.Kind != "font-feature" {
			list = append(list, declaration{Name: p.Name, Value: descriptor(r.Kind, p.Name, p.Value)})
		}
	}
	return obj{"cssProperties": list, "shorthandEntries": []obj{}, "styleSheetId": o.id, "cssText": r.Decls.Of(o.Text), "range": o.at(r.Decls)}
}

var (
	comments    = regexp.MustCompile(`(?s)/\*.*?\*/`)
	inQuotes    = regexp.MustCompile(`'([^'"\\]*)'`)
	bareAddress = regexp.MustCompile(`(local|url)\(\s*([^"')]*[^"')\s])\s*\)`)
	fixedAlone  = regexp.MustCompile(`(?i)^fixed$`)
)

// descriptor is the value of a descriptor as scripts read it.
func descriptor(kind, name, value string) string {
	value = inQuotes.ReplaceAllString(value, `"$1"`)
	switch {
	case kind == "font-face" && name == "src":
		value = bareAddress.ReplaceAllString(value, `$1("$2")`)
	case kind == "counter-style" && name == "system":
		value = fixedAlone.ReplaceAllString(value, "fixed 1")
	}
	return value
}

var oneWord = regexp.MustCompile(`"(-?[_a-zA-Z][-\w]*)"`)

// plainFamilies is a font-family without the quotes that it doesn't need.
func plainFamilies(value string) string {
	return oneWord.ReplaceAllStringFunc(value, func(s string) string {
		if name := s[1 : len(s)-1]; !slices.Contains(wide, strings.ToLower(name)) && !slices.Contains(genericFonts, strings.ToLower(name)) {
			return name
		}
		return s
	})
}

var genericFonts = []string{"serif", "sans-serif", "cursive", "fantasy", "monospace", "system-ui", "math", "default"}

// fitted says of the declarations of a style for registered custom properties whether
// their values fit, which with variables in them is right only for n, or its part.
func fitted(p *content.Page, style obj, n *dom.Node, part string) {
	list, _ := style["cssProperties"].([]declaration)
	for i, d := range list {
		if d.Range == nil || !strings.HasPrefix(d.Name, "--") || p == nil {
			continue
		}
		value := strings.TrimSpace(strings.TrimSuffix(d.Value, "!important"))
		if right, fits := p.FitsRegistered(n, part, d.Name, value); !right {
			list[i].ParsedOK = &fits
		}
	}
}

func selectorName(part string) string {
	for _, x := range pseudos {
		if x[0] == part {
			return x[1]
		}
	}
	return part
}

// properties are the @property rules, and what scripts have registered.
func (a *styles) properties() (rules, made []obj) {
	rules, made = []obj{}, []obj{}
	found := map[string]obj{}
	for _, o := range a.sheets {
		if o.p != a.p {
			continue
		}
		o.src.Walk(func(r *css.SourceRule) {
			name := strings.TrimSpace(css.WithoutComments(r.Head.Of(o.Text)))
			if _, by, ok := a.p.RegisteredProperty(name); r.Kind == "property" && ok && !by {
				found[name] = a.property(o, r) // the last counts
			}
		})
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		rules = append(rules, found[name])
	}
	for _, name := range a.p.MadeProperties() {
		prop, _, _ := a.p.RegisteredProperty(name)
		e := obj{"propertyName": name, "inherits": prop.Inherits, "syntax": prop.Syntax}
		if prop.Initial != "" {
			e["initialValue"] = obj{"text": prop.Initial}
		}
		made = append(made, e)
	}
	return rules, made
}

func (a *styles) property(o *openSheet, r *css.SourceRule) obj {
	return obj{"origin": o.origin, "styleSheetId": o.id, "propertyName": headValue(o, r, r.Head.Of(o.Text)), "style": described(o, r)}
}

func (a *styles) tries(fallbacks string, at int) (out []obj) {
	for i, one := range strings.Split(fallbacks, ",") {
		words := strings.Fields(one)
		j := slices.IndexFunc(words, func(w string) bool { return strings.HasPrefix(w, "--") })
		if j < 0 {
			continue
		}
		name := words[j]
		if o, r := a.find("position-try", func(head string) bool { return head == name }); r != nil {
			out = append(out, obj{"origin": o.origin, "styleSheetId": o.id, "name": headValue(o, r, name), "style": ruleStyle(o, r), "active": i+1 == at})
		}
	}
	return out
}

// features are those that font-variant-alternates can name, in Chromium's order.
var features = strings.Fields("stylistic styleset character-variant swash ornaments annotation")

// atRules are the others that the styles of an element name. fonts are the values of the
// element and of its pseudo-elements.
func (a *styles) atRules(value func(string) string, fonts []func(string) string) []obj {
	out := []obj{}
	seen := map[*css.SourceRule]bool{}
	add := func(kind, name string, o *openSheet, r *css.SourceRule) {
		if r != nil && !seen[r] {
			seen[r] = true
			out = append(out, obj{"type": kind, "origin": o.origin, "styleSheetId": o.id, "name": headValue(o, r, name), "style": described(o, r)})
		}
	}
	for _, value := range fonts {
		a.fontRules(value, seen, add, &out)
	}
	if v := value("list-style-type"); v != "" && v != "none" {
		o, r := a.find("counter-style", func(head string) bool { return head == v })
		add("counter-style", v, o, r)
	}
	return out
}

func (a *styles) fontRules(value func(string) string, seen map[*css.SourceRule]bool, add func(kind, name string, o *openSheet, r *css.SourceRule), out *[]obj) {
	// They are for the first family of the element only.
	name := func(s string) string { return strings.ToLower(strings.Trim(strings.TrimSpace(s), `"'`)) }
	first, _, _ := strings.Cut(value("font-family"), ",")
	if v := value("font-palette"); strings.HasPrefix(v, "--") {
		var o *openSheet
		var found *css.SourceRule
		for _, s := range a.sheets {
			s.src.Walk(func(r *css.SourceRule) {
				if r.Kind != "font-palette-values" || strings.TrimSpace(css.WithoutComments(r.Head.Of(r.Sheet.Text))) != v {
					return
				}
				for _, p := range r.Props {
					if p.Off || p.Name != "font-family" {
						continue
					}
					for _, f := range strings.Split(p.Value, ",") {
						if name(f) == name(first) {
							o, found = s, r
						}
					}
				}
			})
		}
		add("font-palette-values", v, o, found)
	}
	if v := value("font-variant-alternates"); v != "" && v != "normal" {
		for _, s := range a.sheets {
			s.src.Walk(func(r *css.SourceRule) {
				family := strings.TrimSpace(css.WithoutComments(r.Head.Of(r.Sheet.Text)))
				if r.Kind != "font-feature-values" || !slices.ContainsFunc(strings.Split(family, ","), func(f string) bool { return name(f) == name(first) }) {
					return
				}
				for _, f := range features {
					if !strings.Contains(" "+v, " "+f+"(") {
						continue
					}
					for _, part := range r.Rules {
						if strings.EqualFold(part.Head.Of(s.Text), f) && !seen[part] {
							seen[part] = true
							*out = append(*out, obj{"type": r.Kind, "subsection": f, "origin": s.origin, "styleSheetId": s.id, "name": headValue(s, r, family), "style": described(s, part)})
						}
					}
				}
			})
		}
	}
	if o, r := a.fontFace(name(first)); r != nil && !seen[r] {
		seen[r] = true
		*out = append(*out, obj{"type": "font-face", "origin": o.origin, "styleSheetId": o.id, "style": described(o, r)})
	}
}

// fontFace is the first @font-face rule of a family.
func (a *styles) fontFace(family string) (o *openSheet, found *css.SourceRule) {
	for _, s := range a.sheets {
		s.src.Walk(func(r *css.SourceRule) {
			if r.Kind != "font-face" || found != nil {
				return
			}
			for _, p := range r.Props {
				if !p.Off && strings.EqualFold(p.Name, "font-family") && strings.ToLower(strings.Trim(p.Value, `"' `)) == family {
					o, found = s, r
				}
			}
		})
	}
	return o, found
}

var dashedCall = regexp.MustCompile(`--[-\w]+\(`)

// function is the @function rule that a call in the tree of root is for, and that tree.
func (a *styles) function(call string, root *dom.Node) (o *openSheet, f *css.SourceRule, in *dom.Node) {
	for in = root; ; {
		for _, s := range a.sheets {
			if s.Root != in || s.p != a.p {
				continue
			}
			s.src.Walk(func(r *css.SourceRule) {
				if r.Kind == "function" && strings.HasPrefix(r.Head.Of(s.Text), call) {
					o, f = s, r
				}
			})
		}
		if f != nil || in == nil {
			return o, f, in
		}
		host := in.ShadowHost
		for in = nil; host != nil && in == nil; host = host.Parent {
			if host.ShadowHost != nil {
				in = host
			}
		}
	}
}

// functions are the @function rules that the rules in l call, and those that these call.
func (a *styles) functions(l []css.Matched) []obj {
	out := []obj{}
	seen := map[*css.SourceRule]bool{}
	var from func(r *css.SourceRule, root *dom.Node)
	from = func(r *css.SourceRule, root *dom.Node) {
		for _, p := range r.Props {
			if p.Off {
				continue
			}
			for _, call := range dashedCall.FindAllString(p.Value, -1) {
				o, f, tree := a.function(call, root)
				if f == nil || seen[f] {
					continue
				}
				seen[f] = true
				at := cmp.Or(tree, o.p.Doc)
				out = append(out, obj{"name": headValue(o, f, strings.TrimSuffix(call, "(")), "origin": o.origin, "styleSheetId": o.id,
					"originTreeScopeNodeId": a.nodes().Backend(at), "parameters": parameters(f.Head.Of(o.Text)), "children": a.functionParts(o, f)})
				var in func(l []*css.SourceRule)
				in = func(l []*css.SourceRule) {
					for _, k := range l {
						from(k, tree)
						in(k.Rules)
					}
				}
				in(f.Rules)
			}
		}
	}
	for _, m := range l {
		from(m.Rule, m.Scope)
	}
	return out
}

// parameters are the CSSFunctionParameters in the head of a @function rule.
func parameters(head string) []obj {
	out := []obj{}
	open := strings.IndexByte(head, '(')
	end := strings.LastIndexByte(head, ')')
	if returns := regexp.MustCompile(`\)\s*returns\b`).FindStringIndex(head); returns != nil {
		end = returns[0]
	}
	if open < 0 || end < open {
		return out
	}
	for _, one := range css.SplitTop(css.WithoutComments(head[open+1:end]), ',') {
		one, _, _ = strings.Cut(one, ":") // what it is without an argument
		name, kind, _ := strings.Cut(strings.TrimSpace(one), " ")
		if kind = strings.TrimSpace(kind); kind == "" {
			kind = "*"
		} else if in, ok := strings.CutPrefix(kind, "type("); ok {
			kind = strings.TrimSpace(strings.TrimSuffix(in, ")"))
		}
		if name != "" {
			out = append(out, obj{"name": name, "type": kind})
		}
	}
	return out
}

// functionParts are the CSSFunctionNodes in a @function rule or a condition in it.
func (a *styles) functionParts(o *openSheet, r *css.SourceRule) []obj {
	out := []obj{}
	for _, k := range r.Rules {
		if k.Kind == "style" {
			out = append(out, obj{"style": described(o, k)})
			continue
		}
		text := strings.TrimSpace(css.WithoutComments(k.Head.Of(o.Text)))
		c := obj{"conditionText": text, "children": a.functionParts(o, k)}
		at := obj{"text": text, "range": o.at(k.Head), "styleSheetId": o.id}
		switch k.Kind {
		case "media":
			m := a.media(o, text, "mediaRule", k)
			c["media"], c["conditionText"] = m, m["text"]
		case "supports":
			at["active"] = css.Supports == nil || css.Supports(text)
			c["supports"] = at
		case "container":
			q := container(at, text)
			c["containerQueries"], c["conditionText"] = q, q["conditionText"]
		default:
			continue
		}
		out = append(out, obj{"condition": c})
	}
	return out
}

func (a *styles) inlineStyles(c *Call) (any, error) {
	n, part, err := a.node(c)
	if err != nil {
		return nil, err
	}
	out := obj{}
	if part == "" {
		out["inlineStyle"] = a.inlineStyle(n)
		if h := hintStyle(n); h != nil {
			out["attributesStyle"] = h
		}
	}
	return out, nil
}

// computedValue is a property with its value. There are some 400 for each element.
type computedValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// computedOf are the computed values of n or its pseudo-element.
func computedOf(p *content.Page, n *dom.Node, part string) []computedValue {
	value := func(name string) string { return p.ComputedStyle(n, name) }
	if part != "" {
		value = func(name string) string { return p.ComputedPart(n, part, name) }
	}
	out := make([]computedValue, 0, len(css.ComputedNames())+16)
	for _, name := range css.ComputedNames() {
		switch name { // shorthands that getComputedStyle has
		case "-webkit-mask-box-image", "contain-intrinsic-size", "font-variant", "text-decoration":
			continue
		case "background-position":
			out = append(out, computedValue{name + "-x", value(name + "-x")}, computedValue{name + "-y", value(name + "-y")})
			continue
		case "mask-position":
			continue
		}
		out = append(out, computedValue{name, value(name)})
	}
	// Chromium also lists what can't be computed.
	for _, name := range strings.Fields("-webkit-perspective-origin-x -webkit-perspective-origin-y -webkit-transform-origin-x -webkit-transform-origin-y -webkit-transform-origin-z all page-margin-safety page-orientation size") {
		out = append(out, computedValue{name, ""})
	}
	out = append(out, computedValue{"page", cmp.Or(value("page"), "auto")})
	for _, name := range strings.Fields(value("--*")) {
		out = append(out, computedValue{name, value(name)})
	}
	return out
}

func (a *styles) computed(c *Call) (any, error) {
	var in struct{ NodeID int }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	id := in.NodeID
	if n, err := a.nodes().Find(NodeRef{NodeID: &id}); err == nil && n.Type != dom.TypeElement { // a text has those of what it is in
		up := n.Above()
		if n.ShadowHost != nil || up == nil || up.Type != dom.TypeElement {
			return nil, errors.New("Node is not an element and does not have a parent element")
		}
		a.p = a.pageOf(up)
		return a.computedFor(up, "")
	}
	n, part, err := a.styled(id)
	if err != nil {
		return nil, err
	}
	return a.computedFor(n, part)
}

func (a *styles) computedFor(n *dom.Node, part string) (any, error) {
	base := false
	for up := n; up != nil && !base; up = up.Above() {
		if up == n || up.Tag == "select" {
			looks := a.p.ComputedStyle(up, "appearance")
			base = looks == "base" || looks == "base-select"
		}
		if up.Tag != "option" && up.Tag != "optgroup" && up.Tag != "legend" { // which go by the select that they are in
			break
		}
	}
	return obj{"computedStyle": computedOf(a.p, n, part), "extraFields": obj{"isAppearanceBase": base}}, nil
}

func (a *styles) mediaQueries(c *Call) (any, error) {
	out := []obj{}
	for _, o := range a.sheets {
		a.p = o.p
		if m := a.sheetMedia(o); m != nil {
			out = append(out, m)
		}
		o.src.Walk(func(r *css.SourceRule) {
			if r.Kind == "media" {
				m := a.media(o, r.Head.Of(o.Text), "mediaRule", r)
				if strayBracket(r.Head.Of(o.Text)) {
					m["text"] = "not all"
				}
				out = append(out, m)
			}
		})
	}
	return obj{"medias": out}, nil
}

// strayBracket reports whether text closes a bracket that isn't the last one open.
func strayBracket(text string) bool {
	var open []byte
	for _, c := range []byte(css.WithoutComments(text)) {
		switch i := strings.IndexByte("([{", c); {
		case i >= 0:
			open = append(open, ")]}"[i])
		case strings.IndexByte(")]}", c) >= 0:
			if len(open) == 0 || open[len(open)-1] != c {
				return true
			}
			open = open[:len(open)-1]
		}
	}
	return false
}

func (a *styles) layers(c *Call) (any, error) {
	n, _, err := a.node(c)
	if err != nil {
		return nil, err
	}
	type layer struct {
		Name  string   `json:"name"`
		Subs  []*layer `json:"subLayers,omitempty"`
		Order int      `json:"order"`
	}
	root := &layer{Name: "implicit outer layer"}
	by := map[string]*layer{"": root}
	names := a.inspector().Layers(n)
	for i := len(names) - 1; i >= 0; i-- { // those around others come after them
		up, name := "", names[i]
		if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
			up, name = name[:dot], name[dot+1:]
		}
		if strings.HasPrefix(name, " ") || strings.HasPrefix(name, "-import-layer-") {
			name = "<anonymous>"
		}
		l := &layer{Name: name, Order: i}
		by[names[i]] = l
		if in := cmp.Or(by[up], root); in != nil {
			in.Subs = append([]*layer{l}, in.Subs...)
		}
	}
	root.Order = len(names)
	return obj{"rootLayer": root}, nil
}

func (a *styles) longhands(c *Call) (any, error) {
	var in struct{ ShorthandName, Value string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if js.ShorthandParts(js.CanonicalProperty(in.ShorthandName)) == nil {
		return nil, errors.New("Invalid shorthandName")
	}
	out := []declaration{}
	for _, l := range js.Longhands(in.ShorthandName, in.Value) {
		out = append(out, declaration{Name: l.Name, Value: l.Value})
	}
	if len(out) == 0 {
		return nil, errors.New("Error parsing shorthand.")
	}
	return obj{"longhandProperties": out}, nil
}

func (a *styles) environment(*Call) (any, error) {
	return obj{"environmentVariables": a.s.Page().Env()}, nil
}

// asVar has a variable for each call of a function of the page in value, as both are known
// only when a value is computed. asCall is the way back.
func asVar(value string) string {
	return dashedCall.ReplaceAllStringFunc(value, func(s string) string { return "var(--call" + strings.TrimSuffix(s, "(") + "," })
}

func asCall(value string) string { return varOfCall.ReplaceAllString(value, "${1}(") }

var varOfCall = regexp.MustCompile(`var\(--call(--[-\w]+), ?`)

func hasVar(value string) bool { return strings.Contains(strings.ToLower(value), "var(") }

// beforeVar is what of a value comes before a variable: Chromium's list of what a
// shorthand sets reads no further. It is empty if the variable is within a function.
func beforeVar(value string) string {
	at := strings.Index(strings.ToLower(value), "var(")
	if at < 0 {
		return value
	}
	if at = strings.LastIndexAny(value[:at], " \t\n,/(") + 1; strings.Count(value[:at], "(") != strings.Count(value[:at], ")") {
		return ""
	}
	return strings.TrimSpace(value[:at])
}
