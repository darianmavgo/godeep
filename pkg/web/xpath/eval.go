package xpath

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"godeep/pkg/web/dom"
)

// Item is a node, or if Attr isn't "" the attribute of that name of the
// element Node. An attribute without an element has only its Value.
type Item struct {
	Node  *dom.Node
	Attr  string
	Value string
}

func (i Item) isAttr() bool { return i.Attr != "" }

// Nodes is a set of nodes in the order they were found.
type Nodes struct {
	Items  []Item
	sorted bool // in the order of the document
}

// Env is what an expression is evaluated for.
type Env struct {
	// Namespaces are those of Expr.Prefixes; "" is that there is none.
	Namespaces []string
	// ByID finds an element in the tree of n.
	ByID func(n *dom.Node, id string) *dom.Node
	// Stop ends a long search, if it isn't nil.
	Stop func() bool

	wrong bool // something that isn't a node set was used as one
	steps int
}

// expr is one of the types in parse.go.
type expr interface {
	eval(env *Env, c context) any // a float64, string, bool or *Nodes
}

type context struct {
	node       Item
	at, length int
}

type stopped struct{}

// Evaluate returns a float64, a string, a bool or a *Nodes. It is false if
// something was used as a node set that isn't one, or if Stop said so.
func (e *Expr) Evaluate(env *Env, node Item) (v any, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, is := r.(stopped); !is {
				panic(r)
			}
			v, ok = nil, false
		}
	}()
	v = e.top.eval(env, context{node, 1, 1})
	return v, !env.wrong
}

func (env *Env) tick() {
	if env.steps++; env.steps&0xfff == 0 && env.Stop != nil && env.Stop() {
		panic(stopped{})
	}
}

func (env *Env) nodes(v any) *Nodes {
	if n, ok := v.(*Nodes); ok {
		return n
	}
	env.wrong = true
	return &Nodes{sorted: true}
}

func (e number) eval(*Env, context) any   { return float64(e) }
func (e literal) eval(*Env, context) any  { return string(e) }
func (e variable) eval(*Env, context) any { return "" }

func (e negative) eval(env *Env, c context) any { return -env.Number(e.of.eval(env, c)) }

func (e filter) eval(env *Env, c context) any {
	n := env.nodes(e.of.eval(env, c))
	env.Sort(n)
	items := n.Items
	for _, p := range e.preds {
		items = env.keep(items, p)
	}
	return &Nodes{items, true}
}

// keep is the items for which the predicate p holds.
func (env *Env) keep(items []Item, p expr) (out []Item) {
	for i, it := range items {
		env.tick()
		if env.holds(p, context{it, i + 1, len(items)}) {
			out = append(out, it)
		}
	}
	return out
}

func (env *Env) holds(p expr, c context) bool {
	v := p.eval(env, c)
	if f, ok := v.(float64); ok {
		return f == float64(c.at)
	}
	return Boolean(v)
}

func (e path) eval(env *Env, c context) any {
	var n *Nodes
	switch {
	case e.from != nil:
		n = env.nodes(e.from.eval(env, c))
	case e.root && c.node.isAttr():
		// Chromium has an attribute as the root of itself.
		n = &Nodes{[]Item{c.node}, true}
	case e.root:
		top := c.node.Node
		for top.Parent != nil {
			top = top.Parent
		}
		n = &Nodes{[]Item{{Node: top}}, true}
	default:
		n = &Nodes{[]Item{c.node}, true}
	}
	sorted, disjoint := n.sorted, e.from == nil
	items := n.Items
	for i := range e.steps {
		s := &e.steps[i]
		down := s.axis == child || s.axis == self || s.axis == descendant || s.axis == descendantOrSelf || s.axis == attribute
		unique := len(items) < 2 || disjoint && down
		if !unique {
			sorted = false
		} else if s.axis == ancestor || s.axis == ancestorOrSelf || s.axis == preceding || s.axis == precedingSibling {
			sorted = false
		}
		disjoint = (disjoint || len(items) < 2) && (s.axis == child || s.axis == self || s.axis == attribute)
		var out []Item
		var seen map[Item]bool
		if !unique {
			seen = map[Item]bool{}
		}
		for _, it := range items {
			env.tick()
			found := env.along(s, it)
			for _, p := range s.preds {
				found = env.keep(found, p)
			}
			if unique {
				out = append(out, found...)
				continue
			}
			for _, f := range found {
				if !seen[f] {
					seen[f] = true
					out = append(out, f)
				}
			}
		}
		items = out
	}
	return &Nodes{items, sorted}
}

// along is what the step s finds from it, in the order of the axis.
func (env *Env) along(s *step, it Item) (out []Item) {
	add := func(n *dom.Node) {
		env.tick()
		if n != nil && env.matches(s, n) {
			out = append(out, Item{Node: n})
		}
	}
	var below func(n *dom.Node)
	below = func(n *dom.Node) {
		for _, c := range n.Children {
			add(c)
			below(c)
		}
	}
	back := func(n *dom.Node) {}
	back = func(n *dom.Node) { // what is in n, and n, backwards
		for i := len(n.Children) - 1; i >= 0; i-- {
			back(n.Children[i])
		}
		add(n)
	}
	n := it.Node
	switch s.axis {
	case child:
		if !it.isAttr() {
			for _, c := range n.Children {
				add(c)
			}
		}
	case descendantOrSelf, self:
		if it.isAttr() {
			if env.matchesAttr(s, it, false) {
				out = append(out, it)
			}
			return out
		}
		if add(n); s.axis == descendantOrSelf {
			below(n)
		}
	case descendant:
		if !it.isAttr() {
			below(n)
		}
	case parent:
		if it.isAttr() {
			add(n)
		} else {
			add(n.Parent)
		}
	case ancestor, ancestorOrSelf:
		if it.isAttr() {
			if s.axis == ancestorOrSelf && env.matchesAttr(s, it, false) {
				out = append(out, it)
			}
			add(n)
		} else if s.axis == ancestorOrSelf {
			add(n)
		}
		if n != nil {
			for n = n.Parent; n != nil; n = n.Parent {
				add(n)
			}
		}
	case followingSibling, precedingSibling:
		if it.isAttr() || n.Parent == nil {
			return nil
		}
		all, i := n.Parent.Children, slices.Index(n.Parent.Children, n)
		if s.axis == followingSibling {
			for _, c := range all[i+1:] {
				add(c)
			}
		} else {
			for i--; i >= 0; i-- {
				add(all[i])
			}
		}
	case following, preceding:
		if n == nil {
			return nil
		}
		if s.axis == following && it.isAttr() {
			below(n)
		}
		for ; n.Parent != nil; n = n.Parent {
			all, i := n.Parent.Children, slices.Index(n.Parent.Children, n)
			if s.axis == following {
				for _, c := range all[i+1:] {
					add(c)
					below(c)
				}
			} else {
				for i--; i >= 0; i-- {
					back(all[i])
				}
			}
		}
	case attribute:
		if it.isAttr() || n.Type != dom.TypeElement {
			return nil
		}
		for _, k := range n.AttrNames() {
			if a := (Item{Node: n, Attr: k}); env.matchesAttr(s, a, true) {
				out = append(out, a)
			}
		}
	}
	return out
}

// document is what n belongs to, nil if that isn't known.
func document(n *dom.Node) *dom.Node {
	for n.Parent != nil {
		n = n.Parent
	}
	if n.Type != dom.TypeDocument && n.Owner != nil {
		return n.Owner
	}
	return n
}

func inHTML(n *dom.Node) bool {
	d := document(n)
	return d.Type != dom.TypeDocument || d.NS != "xml"
}

const (
	htmlNS  = "http://www.w3.org/1999/xhtml"
	xmlnsNS = "http://www.w3.org/2000/xmlns/"
)

// Name is the prefix, the local name and the namespace of a node, which are ""
// if it has none.
func (i Item) Name() (prefix, local, space string) {
	n := i.Node
	if i.isAttr() {
		if space, name, ok := dom.SplitKey(i.Attr); ok {
			if p, l, ok := strings.Cut(name, ":"); ok {
				return p, l, space
			}
			return "", name, space
		}
		if n != nil && n.NS == "" && !strings.HasPrefix(i.Attr, "xmlns:") && inHTML(n) && i.Attr != "xmlns" {
			if p, l, ok := strings.Cut(i.Attr, ":"); ok {
				if at, ok := n.Namespace(p); ok {
					return p, l, at
				}
			}
			return "", i.Attr, ""
		}
		p, l, ok := strings.Cut(i.Attr, ":")
		if !ok {
			if i.Attr == "xmlns" {
				return "", i.Attr, xmlnsNS
			}
			return "", i.Attr, ""
		}
		if n != nil {
			space, _ = n.Namespace(p)
		}
		return p, l, space
	}
	if n != nil && n.Type == dom.TypeComment {
		return "", n.Tag, "" // of a processing instruction
	}
	if n == nil || n.Type != dom.TypeElement {
		return "", "", ""
	}
	switch n.NS {
	case "":
		return "", n.Tag, htmlNS
	case "svg":
		space = "http://www.w3.org/2000/svg"
	case "math":
		space = "http://www.w3.org/1998/Math/MathML"
	case "none":
	default:
		space = n.NS
	}
	if p, l, ok := strings.Cut(n.Tag, ":"); ok {
		return p, l, space
	}
	return "", n.Tag, space
}

func (env *Env) space(s *step) string {
	if s.prefix < 0 || s.prefix >= len(env.Namespaces) {
		return ""
	}
	return env.Namespaces[s.prefix]
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

func (env *Env) matches(s *step, n *dom.Node) bool {
	switch s.test {
	case anyNode:
		return true
	case anyText:
		return n.Type == dom.TypeText
	case anyComment:
		return n.Type == dom.TypeComment && n.Tag == ""
	case anyInstruction:
		return n.Type == dom.TypeComment && n.Tag != "" && (s.name == "" || s.name == n.Tag)
	}
	if n.Type != dom.TypeElement {
		return false
	}
	want := env.space(s)
	if s.name != "*" && n.NS == "" && !equalFold(n.Tag, s.name) { // most are not it
		return false
	}
	_, local, space := Item{Node: n}.Name()
	if s.name == "*" {
		return want == "" || want == space
	}
	if inHTML(n) {
		if n.NS == "" { // names without a prefix are for these, whatever the namespace
			return s.prefix < 0 || want == space
		}
		return local == s.name && want == space && s.prefix >= 0
	}
	return local == s.name && want == space
}

func (env *Env) matchesAttr(s *step, it Item, axis bool) bool {
	if s.test != named {
		return s.test == anyNode
	}
	if !axis {
		return false // the principal type of other axes is the element
	}
	_, local, space := it.Name()
	if space == xmlnsNS {
		return false
	}
	want := env.space(s)
	if s.name == "*" {
		return want == "" || want == space
	}
	if s.prefix < 0 && space == "" && it.Node.NS == "" && inHTML(it.Node) {
		return equalFold(local, s.name)
	}
	return local == s.name && space == want
}

// Sort puts nodes in the order of their document.
func (env *Env) Sort(n *Nodes) {
	if n.sorted || len(n.Items) < 2 {
		n.sorted = true
		return
	}
	root := func(i Item) *dom.Node {
		r := i.Node
		for r != nil && r.Parent != nil {
			r = r.Parent
		}
		return r
	}
	rank := func(r *dom.Node) int {
		switch {
		case r == nil:
			return 9
		case r.Type == dom.TypeDocument:
			return 0
		case r.ShadowHost != nil:
			return 1
		}
		return 2 + int(r.Type)
	}
	var roots []*dom.Node
	in := map[*dom.Node]map[*dom.Node][]Item{} // of each root, by node
	for _, i := range n.Items {
		r := root(i)
		if in[r] == nil {
			in[r] = map[*dom.Node][]Item{}
			roots = append(roots, r)
		}
		in[r][i.Node] = append(in[r][i.Node], i)
	}
	slices.SortStableFunc(roots, func(a, b *dom.Node) int { return rank(a) - rank(b) })
	out := make([]Item, 0, len(n.Items))
	for _, r := range roots {
		want := in[r]
		if r == nil {
			out = append(out, want[nil]...)
			continue
		}
		left := len(want)
		var walk func(n *dom.Node)
		walk = func(n *dom.Node) {
			env.tick()
			if of := want[n]; of != nil {
				left--
				if len(of) > 1 {
					names := n.AttrNames()
					slices.SortStableFunc(of, func(a, b Item) int { return slices.Index(names, a.Attr) - slices.Index(names, b.Attr) })
				}
				out = append(out, of...)
			}
			for _, c := range n.Children {
				if left == 0 {
					return
				}
				walk(c)
			}
		}
		walk(r)
	}
	n.Items, n.sorted = out, true
}

// First is the first of n in the document.
func (env *Env) First(n *Nodes) (Item, bool) {
	if len(n.Items) == 0 {
		return Item{}, false
	}
	env.Sort(n)
	return n.Items[0], true
}

// Text is the string value of a node.
func (i Item) Text() string {
	if i.isAttr() {
		if i.Node == nil {
			return i.Value
		}
		return i.Node.Attr[i.Attr]
	}
	switch n := i.Node; n.Type {
	case dom.TypeText, dom.TypeComment:
		return n.Text
	case dom.TypeElement, dom.TypeDocument, dom.TypeFragment:
		if len(n.Children) == 1 && n.Children[0].Type == dom.TypeText {
			return n.Children[0].Text
		}
		var b strings.Builder
		var walk func(n *dom.Node)
		walk = func(n *dom.Node) {
			for _, c := range n.Children {
				if c.Type == dom.TypeText {
					b.WriteString(c.Text)
				}
				walk(c)
			}
		}
		walk(n)
		return b.String()
	}
	return ""
}

// Boolean, Number and String are the functions of these names.
func Boolean(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case float64:
		return v != 0 && !math.IsNaN(v)
	case string:
		return v != ""
	case *Nodes:
		return len(v.Items) > 0
	}
	return false
}

func (env *Env) Number(v any) float64 {
	switch v := v.(type) {
	case bool:
		if v {
			return 1
		}
		return 0
	case float64:
		return v
	case string:
		return toNumber(v)
	}
	return toNumber(env.String(v))
}

func toNumber(s string) float64 {
	s = strings.Trim(s, " \t\n\r\f\v")
	for i := range len(s) {
		if !digit(s[i]) && s[i] != '.' && s[i] != '-' {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !math.IsInf(f, 0) {
		return math.NaN()
	}
	return f
}

func (env *Env) String(v any) string {
	switch v := v.(type) {
	case bool:
		return strconv.FormatBool(v)
	case string:
		return v
	case float64:
		return formatNumber(v)
	case *Nodes:
		if i, ok := env.First(v); ok {
			return i.Text()
		}
	}
	return ""
}

// formatNumber has six digits, as Chromium does: XPath wants all of them.
func formatNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	s := strconv.FormatFloat(f, 'e', 5, 64)
	digits, exp, _ := strings.Cut(s, "e")
	n, _ := strconv.Atoi(exp)
	if n < -6 || n >= 21 || n >= 6 {
		return digits + "e" + string(exp[0]) + strconv.Itoa(max(n, -n))
	}
	s = strconv.FormatFloat(f, 'f', 5-n, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func (e binary) eval(env *Env, c context) any {
	l := e.l.eval(env, c)
	switch e.op {
	case "or":
		return Boolean(l) || Boolean(e.r.eval(env, c))
	case "and":
		return Boolean(l) && Boolean(e.r.eval(env, c))
	}
	r := e.r.eval(env, c)
	switch e.op {
	case "|":
		a, b := env.nodes(l), env.nodes(r)
		out := &Nodes{Items: slices.Clone(a.Items)}
		seen := map[Item]bool{}
		for _, i := range a.Items {
			seen[i] = true
		}
		for _, i := range b.Items {
			if !seen[i] {
				seen[i] = true
				out.Items = append(out.Items, i)
			}
		}
		return out
	case "+":
		return env.Number(l) + env.Number(r)
	case "-":
		return env.Number(l) - env.Number(r)
	case "*":
		return env.Number(l) * env.Number(r)
	case "div":
		return env.Number(l) / env.Number(r)
	case "mod":
		return math.Mod(env.Number(l), env.Number(r))
	}
	return env.compare(e.op, l, r)
}

func (env *Env) compare(op string, l, r any) bool {
	a, isA := l.(*Nodes)
	b, isB := r.(*Nodes)
	switch {
	case isA:
		if y, ok := r.(bool); ok {
			return env.compare(op, Boolean(a), y)
		}
		for _, i := range a.Items {
			env.tick()
			var x any = i.Text()
			if _, ok := r.(float64); ok {
				x = env.Number(x)
			}
			if env.compare(op, x, r) {
				return true
			}
		}
		return false
	case isB:
		if x, ok := l.(bool); ok {
			return env.compare(op, x, Boolean(b))
		}
		for _, i := range b.Items {
			env.tick()
			var y any = i.Text()
			if _, ok := l.(float64); ok {
				y = env.Number(y)
			}
			if env.compare(op, l, y) {
				return true
			}
		}
		return false
	}
	switch op {
	case "=", "!=":
		_, bl := l.(bool)
		_, br := r.(bool)
		_, nl := l.(float64)
		_, nr := r.(float64)
		same := false
		switch {
		case bl || br:
			same = Boolean(l) == Boolean(r)
		case nl || nr:
			same = env.Number(l) == env.Number(r)
		default:
			same = env.String(l) == env.String(r)
		}
		return same == (op == "=")
	case "<":
		return env.Number(l) < env.Number(r)
	case "<=":
		return env.Number(l) <= env.Number(r)
	case ">":
		return env.Number(l) > env.Number(r)
	}
	return env.Number(l) >= env.Number(r)
}

func round(f float64) float64 {
	switch {
	case math.IsNaN(f) || math.IsInf(f, 0):
		return f
	case math.Signbit(f) && f >= -0.5:
		return math.Copysign(0, -1)
	}
	return math.Floor(f + 0.5)
}

func (e call) eval(env *Env, c context) any {
	var args []any
	if e.name != "position" && e.name != "last" {
		args = make([]any, len(e.args))
		for i, a := range e.args {
			args[i] = a.eval(env, c)
		}
	}
	// str is argument i, or without that the context node.
	str := func(i int) string {
		if i >= len(args) {
			return c.node.Text()
		}
		return env.String(args[i])
	}
	num := func(i int) float64 {
		if i >= len(args) {
			return toNumber(c.node.Text())
		}
		return env.Number(args[i])
	}
	switch e.name {
	case "last":
		return float64(c.length)
	case "position":
		return float64(c.at)
	case "count":
		return float64(len(env.nodes(args[0]).Items))
	case "id":
		return env.byID(c, args[0])
	case "local-name", "name", "namespace-uri":
		it := c.node
		if len(args) > 0 {
			n, ok := args[0].(*Nodes)
			if !ok {
				return ""
			}
			if it, ok = env.First(n); !ok {
				return ""
			}
		}
		prefix, local, space := it.Name()
		switch {
		case e.name == "namespace-uri":
			return space
		case e.name == "name" && prefix != "":
			return prefix + ":" + local
		}
		return local
	case "string":
		return str(0)
	case "concat":
		var b strings.Builder
		for i := range args {
			b.WriteString(str(i))
		}
		return b.String()
	case "starts-with":
		return strings.HasPrefix(str(0), str(1))
	case "contains":
		return strings.Contains(str(0), str(1))
	case "substring-before":
		if s, _, ok := strings.Cut(str(0), str(1)); ok {
			return s
		}
		return ""
	case "substring-after":
		_, s, _ := strings.Cut(str(0), str(1))
		return s
	case "substring":
		s := utf16.Encode([]rune(str(0)))
		from, n := round(num(1)), math.Inf(1)
		if len(args) == 3 {
			n = round(num(2))
		}
		to, most := from+n, float64(len(s)+1)
		if math.IsNaN(from) || math.IsNaN(to) {
			return ""
		}
		from = min(max(from, 1), most)
		to = min(max(to, from), most)
		return string(utf16.Decode(s[int(from)-1 : int(to)-1]))
	case "string-length":
		n := 0
		for _, r := range str(0) {
			n += utf16.RuneLen(r)
		}
		return float64(n)
	case "normalize-space":
		return strings.Join(strings.FieldsFunc(str(0), func(r rune) bool { return r < 0x80 && isSpace(byte(r)) }), " ")
	case "translate":
		from, to := []rune(str(1)), []rune(str(2))
		return strings.Map(func(r rune) rune {
			switch i := slices.Index(from, r); {
			case i < 0:
				return r
			case i < len(to):
				return to[i]
			}
			return -1
		}, str(0))
	case "boolean":
		return Boolean(args[0])
	case "not":
		return !Boolean(args[0])
	case "true":
		return true
	case "false":
		return false
	case "lang":
		return lang(c.node.Node, str(0))
	case "number":
		return num(0)
	case "sum":
		n, ok := args[0].(*Nodes)
		if !ok {
			return 0.0
		}
		sum := 0.0
		for _, i := range n.Items {
			sum += toNumber(i.Text())
		}
		return sum
	case "floor":
		return math.Floor(num(0))
	case "ceiling":
		return math.Ceil(num(0))
	}
	return round(num(0))
}

func (env *Env) byID(c context, arg any) *Nodes {
	ids := ""
	if n, ok := arg.(*Nodes); ok {
		for _, i := range n.Items {
			ids += i.Text() + " "
		}
	} else {
		ids = env.String(arg)
	}
	out, seen := &Nodes{}, map[*dom.Node]bool{}
	if env.ByID == nil || c.node.Node == nil {
		return out
	}
	for _, id := range strings.FieldsFunc(ids, func(r rune) bool { return r < 0x80 && isSpace(byte(r)) }) {
		if n := env.ByID(c.node.Node, id); n != nil && !seen[n] {
			seen[n] = true
			out.Items = append(out.Items, Item{Node: n})
		}
	}
	return out
}

func lang(n *dom.Node, want string) bool {
	for ; n != nil; n = n.Parent {
		has, ok := n.Attr["xml:lang"]
		if n.Type != dom.TypeElement || !ok {
			continue
		}
		return len(has) >= len(want) && equalFold(has[:len(want)], want) && (len(has) == len(want) || has[len(want)] == '-')
	}
	return false
}
