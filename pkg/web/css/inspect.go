package css

import (
	"cmp"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// What the developer tools ask about an element's styles: which rules of the
// sheets are for it, the strongest last.

// Inspector finds the rules of sheets for elements. It is for the sheets as they
// are, in the order of the page, and the screen as it is.
type Inspector struct {
	of    *Styler
	from  []*Source
	place map[*dom.Node]map[string]int // of layers, by tree
	names map[*dom.Node][]string
	media map[string]bool
}

// Inspect makes one for the sheets of s's page. The first may be the browser's own.
func (s *Styler) Inspect(from []*Source) *Inspector {
	in := &Inspector{of: s, from: from, place: map[*dom.Node]map[string]int{}, names: map[*dom.Node][]string{}, media: map[string]bool{}}
	trees := map[*dom.Node][]Rule{}
	for _, src := range from {
		if src.Origin == OriginUA {
			continue
		}
		var l []Rule
		around := ""
		for _, a := range src.in {
			if a.Layer != "" {
				if around != "" {
					around += "."
				}
				around += a.Layer
				l = append(l, Rule{ruleText: &ruleText{Layer: around}})
			}
		}
		src.Walk(func(r *SourceRule) {
			for _, name := range r.layers {
				l = append(l, Rule{ruleText: &ruleText{Layer: name, Media: r.media}})
			}
		})
		trees[src.Scope] = append(trees[src.Scope], l...)
	}
	for root, l := range trees {
		at := map[string]int{}
		names := orderLayers(l, s.on)
		for i, name := range names {
			at[name] = i
		}
		in.place[root], in.names[root] = at, names
	}
	return in
}

// Layers are the names of the layers of the tree that n is in, the weakest first. A
// layer in another is named a.b, and one without a name starts with a space.
func (in *Inspector) Layers(n *dom.Node) []string { return in.names[shadowRootOf(n)] }

func shadowRootOf(n *dom.Node) *dom.Node {
	if root := n.Root(); root != nil && root.ShadowHost != nil {
		return root
	}
	return nil
}

// Matched is a rule that is for an element.
type Matched struct {
	Scope     *dom.Node // of the Source that has it: sheets can be for several trees
	Rule      *SourceRule
	Selectors []int // of Rule.Selectors, those that match
}

type hit struct {
	r                 *SourceRule
	scope             *dom.Node
	of                int
	tree, layer, near int
	spec              [3]int
	seq               int
}

// For are the rules for n, and those for its pseudo-elements by their names, as
// "before" or "-webkit-scrollbar". The strongest are last.
func (in *Inspector) For(n *dom.Node) (own []Matched, pseudo map[string][]Matched) {
	hits := map[string][]hit{}
	seq := 0
	root := shadowRootOf(n)
	slots := map[*dom.Node]bool{}
	for at := n; at != nil && at.Parent != nil && at.Parent.ShadowRoot != nil; at = at.AssignedSlot() {
		slots[at.Parent.ShadowRoot] = true
	}
	var outer *dom.Node
	part := root != nil && n.Get("part") != ""
	if part {
		outer = shadowRootOf(root.ShadowHost)
	}
	for _, src := range in.from {
		all := src.Origin == OriginUA || src.Scope == root
		if !all && (n.ShadowRoot == nil || src.Scope != n.ShadowRoot) && !slots[src.Scope] && !(part && src.Scope == outer) {
			continue
		}
		src.Walk(func(r *SourceRule) {
			for i := range r.sels {
				seq++
				k := &r.sels[i]
				tree, scope := 0, src.Scope
				if src.Origin != OriginUA {
					switch kind := aimed(&k.r.Sel); kind {
					case 'h', combSlotted:
						if tree = 1; src.Scope == root && kind == 'h' || src.Scope == nil {
							continue
						}
					case combPart:
						tree = 3
					case 'o':
						tree = 2
						if !all {
							continue
						}
					default:
						if tree = 2; !all {
							continue
						}
						scope = nil
					}
				}
				if m := k.r.Media; m != "" {
					yes, ok := in.media[m]
					if !ok {
						yes = in.of.on.Matches(m)
						in.media[m] = yes
					}
					if !yes {
						continue
					}
				}
				if k.r.starts && !n.StartsIn(k.r.Sel.PseudoElem) {
					continue
				}
				near, ok := k.r.matches(n, scope)
				if !ok || k.r.In != nil && !holdsFor(k.r.In, n, k.r.Sel.PseudoElem != "") {
					continue
				}
				layer := unlayered
				if k.r.Layer != "" {
					layer = in.place[src.Scope][k.r.Layer]
				}
				name, _, _ := strings.Cut(k.r.Sel.PseudoElem, "(") // of ::highlight(NAME)
				name, _, _ = strings.Cut(name, ":")
				hits[name] = append(hits[name], hit{r, src.Scope, k.of, tree, layer, int(near), k.r.Spec, seq})
			}
		})
	}
	pseudo = map[string][]Matched{}
	for name, l := range hits {
		if name == "" {
			own = inOrder(l)
		} else {
			pseudo[name] = inOrder(l)
		}
	}
	return own, pseudo
}

// aimed tells which elements a selector is for: 0 for those of the sheet's tree, 'h'
// for the host, combSlotted, combPart, and 'o' for the tree's own parts through the host.
func aimed(sel *Selector) byte {
	last := len(sel.Parts) - 1
	switch {
	case last > 0 && sel.Combs[last-1] == combSlotted:
		return combSlotted
	case last > 0 && sel.Combs[last-1] == combPart && asksHost(&sel.Parts[last-1]):
		return 'o'
	case last > 0 && sel.Combs[last-1] == combPart:
		return combPart
	case last >= 0 && asksHost(&sel.Parts[last]):
		return 'h'
	}
	return 0
}

// holdsFor reports whether the container queries hold for n, or for its
// pseudo-elements, for which n itself may be the container. No container remembers it.
func holdsFor(qs []containerQuery, n *dom.Node, pseudo bool) bool {
	at := n
	if !pseudo {
		at = n.Above()
	}
	for i := range qs {
		yes := false
		for _, q := range append([]containerQuery{qs[i]}, qs[i].or...) {
			if q.bad {
				continue
			}
			if of, rec := containerFor(at, &q); rec != nil {
				yes = yes || q.holds(of, rec)
			}
		}
		if !yes {
			return false
		}
	}
	return true
}

func inOrder(l []hit) (out []Matched) {
	slices.SortFunc(l, func(a, b hit) int {
		if c := cmp.Or(cmp.Compare(a.tree, b.tree), cmp.Compare(a.layer, b.layer), compareSpec(a.spec, b.spec), cmp.Compare(a.near, b.near)); c != 0 {
			return c
		}
		return cmp.Compare(a.seq, b.seq)
	})
	type key struct {
		r     *SourceRule
		scope *dom.Node
	}
	at := map[key]int{}
	for i := len(l) - 1; i >= 0; i-- { // a rule stands where its strongest selector does
		k, ok := at[key{l[i].r, l[i].scope}]
		if !ok {
			k = len(out)
			at[key{l[i].r, l[i].scope}] = k
			out = append(out, Matched{Rule: l[i].r, Scope: l[i].scope})
		}
		if !slices.Contains(out[k].Selectors, l[i].of) {
			out[k].Selectors = append(out[k].Selectors, l[i].of)
		}
	}
	slices.Reverse(out)
	for i := range out {
		slices.Sort(out[i].Selectors)
	}
	return out
}

// Hints are the declarations that attributes of n stand for, as width in a table, in
// the order of the attributes. As in Chromium they are without the edges that a table
// has of several attributes, or gives its cells.
func Hints(n *dom.Node) (out [][2]string) {
	for _, name := range n.AttrNames() {
		if name == "xml:lang" || name == "lang" && !(n.NS != "" && n.HasAttr("xml:lang")) {
			if l := n.Attr[name]; l != "" {
				out = append(out, [2]string{"-webkit-locale", strconv.Quote(l)})
			} else {
				out = append(out, [2]string{"-webkit-locale", "auto"})
			}
			continue
		}
		if n.NS != "" {
			if prop, val, ok := svgHint(n, name); ok {
				out = append(out, [2]string{prop, val})
			}
			continue
		}
		one := *n
		one.Attr = map[string]string{name: n.Attr[name]}
		for _, k := range []string{"type", "href"} { // what some others count for
			if v, ok := n.Attr[k]; ok {
				one.Attr[k] = v
			}
		}
		l := hintsOf(&one)
		if n.Tag == "table" && name == "border" {
			for i, side := range []string{"top", "bottom", "left", "right"} { // as Chromium has them
				if i < len(l) {
					l[i] = [2]string{"border-" + side + "-width", l[i][1]}
				}
			}
		}
		if name == "width" || name == "height" {
			if v := ratioHint(n); v != "" {
				l = append(l, [2]string{"aspect-ratio", v})
			}
		}
		for _, h := range l {
			switch n.Tag {
			case "table", "td", "th":
				if strings.HasPrefix(h[0], "border-") && h[0] != "border-spacing" && !(name == "border" && n.Tag == "table" && strings.HasSuffix(h[0], "-width")) {
					continue
				}
			}
			if h[0] == "aspect-ratio" || !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	return out
}

func hintsOf(n *dom.Node) (out [][2]string) {
	hint := func(prop, val string) {
		if ValueText != nil {
			if v, ok := ValueText(prop, val); ok {
				val = v
			}
		}
		if c, current, ok := ParseColor(val); ok && !current && strings.HasSuffix(prop, "color") {
			val = cssColor(c)
		}
		out = append(out, [2]string{prop, val})
	}
	length := func(attr string, props ...string) {
		if l := htmlLength(n.Get(attr), true); n.HasAttr(attr) && l != "" {
			for _, p := range props {
				hint(p, l)
			}
		}
	}
	edges := func(suffix, val string) {
		for _, side := range [4]string{"top", "right", "bottom", "left"} {
			hint("border-"+side+suffix, val)
		}
	}
	switch n.Tag {
	case "table", "td", "th":
		length("width", "width")
		length("height", "height")
	case "tr":
		length("height", "height")
	}
	switch n.Tag {
	case "body", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "col", "colgroup", "marquee":
		if c, ok := legacyColor(n.Get("bgcolor")); ok {
			hint("background-color", c)
		}
	}
	switch n.Tag {
	case "table":
		length("cellspacing", "border-spacing")
		if strings.EqualFold(strings.TrimSpace(n.Get("align")), "center") {
			hint("margin-inline-start", "auto")
			hint("margin-inline-end", "auto")
		}
	case "td", "th", "tr":
		switch v := strings.ToLower(strings.TrimSpace(n.Get("valign"))); v {
		case "top", "middle", "bottom", "baseline":
			hint("vertical-align", v)
		}
	case "hr":
		if v, err := strconv.Atoi(strings.TrimSpace(n.Get("size"))); err == nil && v > 1 {
			hint("height", strconv.Itoa(v-2)+"px")
		}
	}
	if w, _, _ := tableBorder(n); w != "" && n.Tag == "table" {
		edges("-width", w)
	}
	if n.Tag == "img" || n.Tag == "input" && n.Get("type") == "image" {
		imgHints(n, hint)
	}
	if sized(n) {
		length("width", "width")
		length("height", "height")
	}
	if n.HasAttr("dir") {
		if strings.EqualFold(n.Get("dir"), "auto") {
			if n.Tag != "bdo" && n.Tag != "textarea" && n.Tag != "pre" {
				hint("unicode-bidi", isolation(n))
			}
		} else if d := dirOf(n); d != "" {
			hint("direction", d)
		}
	}
	hints(n, hint)
	return out
}

// Quirks reads s as in quirks mode: the names of classes and ids are the same in small and
// capital letters, and some values need no unit.
func (s *Source) Quirks() {
	s.Walk(func(r *SourceRule) {
		Quirks(r.Props)
		for i := range r.sels {
			one := []Rule{r.sels[i].r.own()}
			foldNames(one)
			r.sels[i].r = one[0]
		}
	})
}

// MediaNumber is a feature with a number in a media query.
type MediaNumber struct {
	Feature, Unit string
	Value         float64
	Px            float64 // what a length comes to
	Length        bool
}

// MediaAsk is one query of a list.
type MediaAsk struct {
	Active  bool
	Numbers []MediaNumber
}

// MediaAsks takes a list of media queries apart for the screen of s.
func (s *Styler) MediaAsks(text string) (out []MediaAsk) {
	for _, q := range parseMedia(text) {
		a := MediaAsk{Active: q.on(s.on)}
		var walk func(c *mediaCond)
		walk = func(c *mediaCond) {
			if c == nil {
				return
			}
			for _, k := range c.kids {
				walk(k)
			}
			if c.op != 'f' || c.high.op == "" {
				return
			}
			i := strings.LastIndexAny(c.high.val, "0123456789.") + 1
			v, err := strconv.ParseFloat(c.high.val[:i], 64)
			if err != nil {
				return
			}
			n := MediaNumber{Feature: c.name, Unit: c.high.val[i:], Value: v}
			if n.Unit != "" {
				n.Px, n.Length = s.on.mediaLength(c.high.val)
			}
			a.Numbers = append(a.Numbers, n)
		}
		walk(q.cond)
		out = append(out, a)
	}
	return out
}

// SplitTop splits on sep outside of quotes, brackets, and parentheses.
func SplitTop(s string, sep byte) []string { return splitTop(s, sep) }

// SelectorText is a list of selectors as scripts read it.
func SelectorText(s string) string {
	var out []string
	for _, t := range splitTop(stripComments(s), ',') {
		var b strings.Builder
		for i := 0; i < len(t); i++ {
			c := t[i]
			end := i + 1
			switch {
			case c == '\\':
				end = i + 2
			case c == '"' || c == '\'':
				end = skipString(t, i)
			case c == '[':
				end = min(closeAt(t, i, ']')+1, len(t))
				b.WriteString(attrText(t[i:end]))
				i = end - 1
				continue
			case c == '(':
				end = closeAt(t, i, ')') + 1
			case isSpace(c) || strings.IndexByte(">+~", c) >= 0:
				comb := byte(' ')
				for end = i; end < len(t) && (isSpace(t[end]) || strings.IndexByte(">+~", t[end]) >= 0); end++ {
					if !isSpace(t[end]) {
						comb = t[end]
					}
				}
				switch {
				case comb != ' ' && b.Len() > 0:
					b.WriteString(" " + string(comb) + " ")
				case comb != ' ':
					b.WriteString(string(comb) + " ")
				case b.Len() > 0 && end < len(t):
					b.WriteByte(' ')
				}
				i = end - 1
				continue
			}
			end = min(end, len(t))
			b.WriteString(t[i:end])
			i = end - 1
		}
		out = append(out, b.String())
	}
	return strings.Join(out, ", ")
}

// WithVars is a value with the variables of an element with the style st in it.
func WithVars(v string, st *Style) string { return strings.TrimSpace(resolveVars(v, st.Vars, 0)) }

// PxText is a length as scripts read it.
func PxText(px float64) string { return cssPx(px) }

// GradientColors are the colors in the gradients of a computed background-image.
func GradientColors(v string) (out []color.NRGBA) {
	for i := 0; i < len(v); i++ {
		if !strings.HasPrefix(v[i:], "rgb") {
			continue
		}
		open := strings.IndexByte(v[i:], '(')
		if open < 0 {
			break
		}
		end := min(closeAt(v, i+open, ')')+1, len(v))
		if c, _, ok := ParseColor(v[i:end]); ok {
			out = append(out, c)
		}
		i = end - 1
	}
	return out
}

// RGBText is a color as scripts read it.
func RGBText(c color.NRGBA) string { return cssColor(c) }

// WithRules is the text of a sheet whose rules were was, and now are rules, as Chromium
// tells it: the text as it came, with what scripts put in after the rule before it. What
// they took out stays, and gone says where. write gives the text of a rule as scripts read
// it: rules with the same are the same.
func WithRules(text string, was, rules []string, write func(string) string) (out string, gone []Span) {
	var b strings.Builder
	at, next := 0, 0
	each := func(l []string) []string {
		out := make([]string, len(l))
		for i, r := range l {
			out[i] = write(r)
		}
		return out
	}
	kept := inBoth(each(was), each(rules))
	take := func(to int, held bool) {
		for ; next < to; next++ {
			if k := strings.Index(text[at:], was[next]); k >= 0 {
				b.WriteString(text[at : at+k+len(was[next])])
				at += k + len(was[next])
				if !held || next < to-1 {
					gone = append(gone, Span{b.Len() - len(was[next]), b.Len()})
				}
			}
		}
	}
	for i, r := range rules {
		if kept[i] < 0 {
			b.WriteString(write(r))
			continue
		}
		take(kept[i]+1, true)
	}
	take(len(was), false)
	return b.String() + text[at:], gone
}

// inBoth says for each of now which of was it is, or -1: as many as can be in their order.
func inBoth(was, now []string) []int {
	out := make([]int, len(now))
	for i := range out {
		out[i] = -1
	}
	from := 0
	for from < len(was) && from < len(now) && was[from] == now[from] {
		out[from] = from
		from++
	}
	w, n := len(was), len(now)
	for w > from && n > from && was[w-1] == now[n-1] {
		w, n = w-1, n-1
		out[n] = w
	}
	if (w-from)*(n-from) > 4_000_000 {
		for i, at := from, from; i < n; i++ {
			if k := slices.Index(was[at:w], now[i]); k >= 0 {
				out[i] = at + k
				at += k + 1
			}
		}
		return out
	}
	was, now = was[from:w], now[from:n]
	wide := len(now) + 1
	most := make([]int32, (len(was)+1)*wide) // that the ends of both have in common
	for i := len(was) - 1; i >= 0; i-- {
		for j := len(now) - 1; j >= 0; j-- {
			if was[i] == now[j] {
				most[i*wide+j] = most[(i+1)*wide+j+1] + 1
			} else {
				most[i*wide+j] = max(most[(i+1)*wide+j], most[i*wide+j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(was) && j < len(now); {
		switch {
		case was[i] == now[j]:
			out[from+j] = from + i
			i, j = i+1, j+1
		case most[(i+1)*wide+j] >= most[i*wide+j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

// TwoColons writes the pseudo-elements of selectors that may have one colon with two, as
// Chromium does.
func TwoColons(s string) string {
	if !strings.Contains(s, ":") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		end := i + 1
		switch c := s[i]; {
		case c == '\\':
			end = i + 2
		case c == '"' || c == '\'':
			end = skipString(s, i)
		case c == '[':
			end = closeAt(s, i, ']') + 1
		case c == ':':
			for end < len(s) && (s[end] == ':' || inPseudoName(s[end])) {
				end++
			}
			switch name := strings.ToLower(s[i:end]); name {
			case ":before", ":after", ":first-line", ":first-letter":
				b.WriteString(":" + name)
				i = end
				continue
			}
		}
		end = min(max(end, i+1), len(s))
		b.WriteString(s[i:end])
		i = end
	}
	return b.String()
}

// Asks reports whether a rule that is for n goes by the size of container.
func (in *Inspector) Asks(n, container *dom.Node) bool {
	own, _ := in.For(n)
	for _, m := range own {
		for i := range m.Rule.sels {
			for _, q := range m.Rule.sels[i].r.In {
				if of, _ := containerFor(n.Above(), &q); of == container { // of a list Chromium takes the first
					return true
				}
			}
		}
	}
	return false
}

// OwnedBy says which element has the sheet s, or the one that imports it: as that of a Block.
func (s *Source) OwnedBy(owner *dom.Node) {
	var rules []Rule
	each := func(fn func(*Rule)) {
		s.Walk(func(r *SourceRule) {
			for i := range r.sels {
				fn(&r.sels[i].r)
			}
		})
	}
	each(func(r *Rule) { rules = append(rules, *r) })
	if !ownedBy(rules, owner) {
		return
	}
	i := 0
	each(func(r *Rule) { *r, i = rules[i], i+1 })
}

// attrText is an attribute selector, with its brackets, as scripts read it.
func attrText(s string) string {
	in := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"))
	at := strings.IndexByte(in, '=')
	if at < 0 || !strings.HasSuffix(s, "]") {
		return "[" + in + "]"
	}
	op := at
	if at > 0 && strings.IndexByte("~|^$*", in[at-1]) >= 0 {
		op--
	}
	name, val, flag := strings.TrimSpace(in[:op]), strings.TrimSpace(in[at+1:]), ""
	if val == "" {
		return s
	}
	end := len(val)
	if val[0] == '"' || val[0] == '\'' {
		end = min(skipString(val, 0), len(val))
	} else if i := strings.IndexFunc(val, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }); i >= 0 {
		end = i
	}
	if f := strings.TrimSpace(val[end:]); f != "" {
		flag = " " + strings.ToLower(f)
	}
	if val = val[:end]; val[0] == '\'' && !strings.ContainsAny(val, `"\`) {
		val = `"` + strings.Trim(val, "'") + `"`
	} else if val[0] != '"' && !strings.Contains(val, `\`) {
		val = `"` + val + `"`
	}
	return "[" + name + in[op:at+1] + val + flag + "]"
}
