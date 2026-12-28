package content

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// The accessibility tree of a page: what a screen reader is told of it, by the rules
// of Chromium (third_party/blink/renderer/modules/accessibility: ax_node_object.cc,
// ax_object.cc). Only developer tools ask for it so far. A tree is of one moment: it
// is made anew each time. Left out: the parts inside of date and media
// controls, image maps, menus that a select shows, focus groups, columns of
// tabs made by scroll markers, and tables told from their colors and borders.

// AXNode is an object of the tree: a node of the page, a ::before, ::after or
// ::marker, the text in one of those, or a line of a text.
type AXNode struct {
	Node     *dom.Node // nil for a pseudo-element, text in one and a line
	Host     *dom.Node // the element that such a pseudo-element is of
	Part     string    // ::before and so on, "text" for what is in it, "line"
	At       int       // which of those
	Role     string
	Ignored  bool
	Reasons  []AXReason
	Parent   *AXNode
	Children []*AXNode

	tree     *axTree
	st       *css.Style
	text     string // of what isn't a node, and of text as it shows
	native   string // the role it would have without its role attribute
	aria     string // the role that asks for
	shown    bool   // it and what it is in have a display
	boxed    bool   // it has a box, or text that layout knows
	hidden   *AXNode
	inert    bool
	kids     []*AXNode // all of them, also those that the tree leaves out
	up       *AXNode
	included bool
	owns     bool // others by aria-owns, or is so owned
	gone     bool // Chromium has no object for it
}

// AXReason is why a node isn't told of, by the protocol's names, and what is to blame.
type AXReason struct {
	Name string
	By   *AXNode
}

type axTree struct {
	p     *Page
	of    map[*dom.Node]*AXNode
	boxes map[*dom.Node]*layout.Box
	flows map[*dom.Node]bool // blocks with lines of their own
	lines map[*dom.Node][]axLine
	parts map[*dom.Node]map[string]string
	mouse map[*dom.Node]bool
	focus *dom.Node
	modal *dom.Node
	named map[*dom.Node]bool // what labels and descriptions are taken from
	root  *AXNode
}

type axLine struct {
	ln   *layout.Line
	text string
}

// Accessibility is the root of the tree, and finds the object of a node, nil for one
// that has none.
func (p *Page) Accessibility() (*AXNode, func(*dom.Node) *AXNode) {
	t := &axTree{p: p, of: map[*dom.Node]*AXNode{}, boxes: map[*dom.Node]*layout.Box{}, flows: map[*dom.Node]bool{}, lines: map[*dom.Node][]axLine{},
		parts: map[*dom.Node]map[string]string{}, mouse: map[*dom.Node]bool{}, named: map[*dom.Node]bool{}, focus: p.FocusedByScript(), modal: p.modal()}
	t.place(p.ensureBox(), nil)
	if p.Runtime != nil && p.JSDOM != nil {
		if v, err := p.Runtime.Call("__ofMouse"); err == nil {
			for _, id := range strings.Fields(axString(v)) {
				if i, err := strconv.Atoi(id); err == nil {
					t.mouse[p.JSDOM.Node(i)] = true
				}
			}
		}
	}
	p.Doc.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement {
			return
		}
		for _, a := range [...]string{"aria-labelledby", "aria-labeledby", "aria-describedby"} {
			for _, e := range axRefs(n, a) {
				t.named[e] = true
			}
		}
		if n.Tag == "label" && n.NS == "" {
			t.named[n] = true
		}
	})
	t.root = t.grow(p.Doc, nil)
	t.own()
	t.gather()
	t.judge(t.root)
	t.settle(t.root, nil)
	return t.root, func(n *dom.Node) *AXNode { return t.of[n] }
}

func axString(v any) string { s, _ := v.(string); return s }

// Plain reports whether there is only text, pictures and what holds them in o
// (AXObject::IsPlainContent).
func (o *AXNode) Plain() bool {
	switch cmp.Or(o.aria, o.native) {
	case "StaticText", "LineBreak", "InlineTextBox", "Canvas", "DocCover", "GraphicsSymbol", "image", "Image", "SvgRoot", "GenericContainer", "None", "none", "group", "Group", "paragraph", "Paragraph", "tooltip", "Tooltip":
	default:
		return false
	}
	return !slices.ContainsFunc(o.kids, func(k *AXNode) bool { return !k.Plain() })
}

func (t *axTree) place(b *layout.Box, in *layout.Line) {
	if b == nil {
		return
	}
	if b.Node != nil && !b.Anon {
		if t.boxes[b.Node] == nil {
			t.boxes[b.Node] = b
		}
		if len(b.Lines) > 0 {
			t.flows[b.Node] = true
		}
	}
	for i := range b.Lines {
		ln := &b.Lines[i]
		for j := range ln.Runs {
			r := &ln.Runs[j]
			if r.Box != nil {
				t.place(r.Box, ln)
				continue
			}
			n := r.Node
			if n == nil || r.Face == nil {
				continue
			}
			if strings.HasPrefix(n.Tag, "::") && n.Parent != nil {
				t.part(n, r.Text)
				continue
			}
			t.lines[n] = append(t.lines[n], axLine{ln, r.Text})
		}
	}
	if b.Node != nil && b.Node.Tag == "::marker" && len(b.Lines) == 0 {
		t.part(b.Node, "")
	}
	for _, c := range b.Children {
		t.place(c, nil)
	}
	t.place(b.Legend, nil)
}

// undrawn reports whether what is in o isn't drawn: content-visibility leaves it out, for
// good or, with auto, as long as it is far from what the window shows.
func (t *axTree) undrawn(o *AXNode) bool {
	if o.element() == nil || !o.boxed {
		return false
	}
	if o.st.Contains(css.SeenNever) {
		return true
	}
	b := t.boxes[o.Node]
	if b == nil || !o.st.Contains(css.SeenAuto) || o.Node == t.focus {
		return false
	}
	_, y, _, h, ok := t.p.Rect(o.Node)
	_, seen, _, _ := t.p.Viewport()
	return ok && (y+h < -1.5*seen || y > 2.5*seen)
}

// own moves elements into those that own them by aria-owns.
func (t *axTree) own() {
	t.p.Doc.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || !n.HasAttr("aria-owns") {
			return
		}
		o := t.of[n]
		if o == nil || !o.seen() || o.hidden != nil || !axHolds(n) || EditHost(n) == n {
			return
		}
		for _, e := range axRefs(n, "aria-owns") {
			c := t.of[e]
			if c == nil || !c.boxed || c.owns && c.up.owns || c.hidden != nil || e.Tag == "option" || e.Tag == "optgroup" || e.Contains(n) || c == o || o.above(func(a *AXNode) bool { return a == c }) != nil {
				continue
			}
			c.up.kids = slices.DeleteFunc(c.up.kids, func(k *AXNode) bool { return k == c })
			o.kids = append(o.kids, c)
			c.up, c.owns, o.owns = o, true, true
		}
	})
}

func (t *axTree) part(n *dom.Node, text string) {
	m := t.parts[n.Parent]
	if m == nil {
		m = map[string]string{}
		t.parts[n.Parent] = m
	}
	m[n.Tag] += text
}

// axPruned are the elements that no object is made for, nor for what is in them.
var axPruned = axNames("head style script noframes title map colgroup col template")

// grow makes the objects of n and what is in it, in the order it shows.
func (t *axTree) grow(n *dom.Node, up *AXNode) *AXNode {
	switch n.Type {
	case dom.TypeElement:
		if axPruned[n.Tag] && n.NS != "math" || n.Tag == "area" {
			return nil
		}
	case dom.TypeText:
		if up == nil || strings.TrimSpace(n.Text) == "" && (!up.shown || up.Part != "" && (up.Host.Tag == "select" || up.Host.Tag == "optgroup")) {
			return nil
		}
	default:
		if up != nil {
			return nil
		}
	}
	o := &AXNode{Node: n, tree: t, up: up, shown: up == nil || up.shown}
	if n.Type == dom.TypeElement {
		o.st = t.p.Styles[n]
		o.shown = o.shown && o.st != nil && o.st.Display != "none"
		o.boxed = o.shown && o.st.Display != "contents"
	} else if up != nil {
		o.st = up.st
		o.boxed = up.shown
	}
	if up != nil {
		o.hidden, o.inert = up.hidden, up.inert
	}
	if n.Type == dom.TypeElement {
		if o.hidden == nil && strings.EqualFold(n.Get("aria-hidden"), "true") && n.Tag != "body" && n.Tag != "html" {
			o.hidden = o
		}
		o.inert = o.inert || n.HasAttr("inert")
		if t.modal != nil && !o.inert {
			o.inert = !n.Contains(t.modal) && !t.modal.Contains(n)
		}
	}
	t.of[n] = o
	if n.Type != dom.TypeElement && up != nil {
		return o
	}
	made := 0
	put := func(up *AXNode, part, role, text string) *AXNode {
		e := &AXNode{Host: n, Part: part, Role: role, tree: t, up: up, st: o.st, text: text, shown: o.shown, boxed: true, hidden: o.hidden, inert: o.inert}
		e.At = made
		made++
		up.kids = append(up.kids, e)
		return e
	}
	if n.Type == dom.TypeElement && n.NS == "" {
		switch text, field := t.inside(n); {
		case field:
			in := o
			if typ := forms.Type(n); n.Tag == "input" && (typ == "search" || typ == "number" || n.HasAttr("list")) {
				if in = put(o, "wrap", "None", ""); n.HasAttr("list") {
					in = put(in, "wrap", "None", "")
				}
			}
			if text == "" && n.Get("placeholder") != "" {
				put(o, "wrap", "None", "")
			}
			e := put(in, "editor", "GenericContainer", "")
			if text != "" {
				put(e, "editor text", "StaticText", text)
			}
		case text != "":
			put(o, "label text", "StaticText", text)
		}
		if alt, broken := axInstead(n); broken && o.shown {
			in := put(o, "slot", "None", "")
			put(in, "picture", "Image", "")
			if alt != "" {
				put(in, "label text", "StaticText", alt)
			}
		}
	}
	if !axHolds(n) || t.undrawn(o) {
		return o
	}
	pseudo := func(tag string) {
		text, ok := t.parts[n][tag]
		if !ok {
			return
		}
		st := o.st
		e := &AXNode{Host: n, Part: tag, tree: t, up: o, st: st, shown: true, boxed: true, hidden: o.hidden, inert: o.inert}
		if tag == "::marker" {
			text = axMarker(st, text)
		}
		e.text = text
		if text != "" {
			if n.Tag == "q" { // quotes are in a box of their own
				e = put(e, "slot", "None", "")
			}
			c := &AXNode{Host: n, Part: tag + " text", tree: t, up: e, st: st, text: text, shown: true, boxed: true, hidden: o.hidden, inert: o.inert}
			e.kids = []*AXNode{c}
		}
		if e.up != o {
			e = e.up
		}
		o.kids = append(o.kids, e)
	}
	if n.Type == dom.TypeElement {
		pseudo("::marker")
		pseudo("::before")
	}
	in := n.Children
	if n.ShadowRoot != nil {
		in = n.ShadowRoot.Children
	} else if n.Tag == "slot" {
		if l := n.AssignedNodes(); len(l) > 0 {
			in = l
		}
	}
	if len(n.Children) == 0 && n.Tag == "textarea" {
		in = nil
	}
	// The parts that Chromium has in its own shadow trees.
	to, rest := o, o
	if n.NS == "" && (o.shown || n.Tag == "optgroup") {
		switch n.Tag {
		case "details":
			to = put(o, "slot", "None", "")
			more := slices.ContainsFunc(in, func(c *dom.Node) bool {
				return c.Tag != "summary" && (c.Type == dom.TypeElement || c.Type == dom.TypeText && strings.TrimSpace(c.Text) != "")
			})
			if !more {
				rest = to
				break
			}
			rest = put(o, "content", "GenericContainer", "")
			if n.HasAttr("open") {
				for _, c := range in {
					if c.Type == dom.TypeText && strings.TrimSpace(c.Text) != "" {
						rest.Part = "lines"
					}
				}
			}
		case "select":
			if to = put(o, "slot", "None", ""); axDrops(n) {
				to.Role, to.Part = "MenuListPopup", "popup"
				for a := up; a != nil; a = a.up {
					if a.Node != nil && t.named[a.Node] {
						to = put(to, "slot", "None", "")
						break
					}
				}
			}
			rest = to
		case "optgroup":
			to = put(o, "slot", "None", "")
			rest = to
		}
	}
	for _, c := range in {
		if to != rest && c.Tag != "summary" {
			if k := t.grow(c, rest); k != nil && k.shown {
				rest.kids = append(rest.kids, k)
			}
			continue
		}
		if k := t.grow(c, to); k != nil {
			to.kids = append(to.kids, k)
		}
	}
	if to != rest && !n.HasAttr("open") {
		rest.Part, rest.kids = "slot", nil
	}
	if n.Type == dom.TypeElement {
		pseudo("::after")
	}
	return o
}

// inside is the text that Chromium has in a control, and whether it can be edited.
func (t *axTree) inside(n *dom.Node) (text string, field bool) {
	switch {
	case n.Tag == "textarea":
		return nodeValue(n), true
	case n.Tag != "input":
		return "", false
	}
	typ := forms.Type(n)
	switch typ {
	case "submit", "reset", "button":
		if n.HasAttr("value") {
			return n.Get("value"), false
		}
		return map[string]string{"submit": "Submit", "reset": "Reset"}[typ], false
	case "password":
		return strings.Repeat("•", len16(nodeValue(n))), true
	}
	if css2TextType(typ) {
		return nodeValue(n), true
	}
	return "", false
}

// axHolds reports whether objects may be in that of n.
func axHolds(n *dom.Node) bool {
	if n.Type != dom.TypeElement || n.NS != "" {
		return true
	}
	switch n.Tag {
	case "img", "hr", "progress", "option", "br", "iframe", "frame", "input", "textarea", "audio", "video":
		return false
	}
	return true
}

func axMarker(st *css.Style, text string) string {
	if text != "" {
		return text
	}
	switch st.ListType {
	case "circle":
		return "◦ "
	case "square":
		return "■ "
	case "disclosure-closed":
		return "▸ "
	case "disclosure-open":
		return "▾ "
	}
	return "• "
}

// gather finds the text of each text node as it shows: white space is one space, and
// none at the ends of a block.
func (t *axTree) gather() {
	var last *AXNode // whose text ended with a space that may be too much
	open := true     // nothing is on the line yet, or a space
	end := func() {
		if last != nil {
			last.text = strings.TrimSuffix(last.text, " ")
		}
		last, open = nil, true
	}
	var walk func(*AXNode)
	walk = func(o *AXNode) {
		if o.Node == nil {
			switch o.Part {
			case "slot", "content", "lines", "popup":
				end()
				for _, c := range o.kids {
					walk(c)
				}
				end()
			default:
				open, last = false, nil
			}
			return
		}
		if o.Node.Type == dom.TypeText {
			if !o.shown {
				o.text = o.Node.Text
				return
			}
			keep, lines := t.p.keepsSpace(o.up.home())
			text := o.Node.Text
			if o.st != nil {
				switch o.st.TextTransform {
				case "uppercase":
					text = strings.ToUpper(text)
				case "lowercase":
					text = strings.ToLower(text)
				}
			}
			if keep {
				o.text = text
				if text != "" {
					open, last = false, nil
				}
				return
			}
			var b strings.Builder
			for _, r := range text {
				switch {
				case r == '\n' && lines:
					b.WriteByte('\n')
					open = true
				case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f':
					if !open {
						b.WriteByte(' ')
						open = true
					}
				default:
					b.WriteRune(r)
					open = false
				}
			}
			o.text = b.String()
			if o.text != "" {
				last = nil
				if strings.HasSuffix(o.text, " ") {
					last = o
				}
			}
			return
		}
		block := o.st != nil && o.shown && !(strings.HasPrefix(o.st.Display, "inline") || o.st.Display == "contents" || strings.HasPrefix(o.st.Display, "ruby")) || o.up == nil
		atom := o.boxed && o.st != nil && (strings.HasPrefix(o.st.Display, "inline-") || !axHolds(o.Node))
		if o.Node.Tag == "br" && o.Node.NS == "" {
			end()
			return
		}
		if !o.shown && o.up != nil {
			for _, c := range o.kids {
				walk(c)
			}
			return
		}
		if block {
			end()
		} else if atom {
			was := last
			last, open = nil, true
			for _, c := range o.kids {
				walk(c)
			}
			end()
			last, open = nil, false
			_ = was
			return
		}
		for _, c := range o.kids {
			walk(c)
		}
		if block {
			end()
		}
	}
	walk(t.root)
	for _, o := range t.of {
		if o.isText() && o.shown && o.text == " " && !t.spaces(o) {
			o.gone = true
		}
	}
}

// home is the element that o is, or is a part of.
func (o *AXNode) home() *dom.Node {
	if o.Node != nil {
		return o.Node
	}
	return o.Host
}

// spaces reports whether a space between two nodes is told of: not if they are read
// apart from each other anyway (CanIgnoreSpace, which says the opposite of its name).
func (t *axTree) spaces(o *AXNode) bool {
	near := func(d int) *AXNode {
		for n := o.Node; n != nil; n = n.Parent {
			if s := n.Sibling(d); s != nil {
				return t.of[s]
			}
		}
		return nil
	}
	a, b := near(-1), near(1)
	return !t.apartFrom(a, -1, 0) && !t.apartFrom(b, 1, 0) &&
		(!a.isText() || t.block(a) == t.block(o)) && (!b.isText() || t.block(b) == t.block(o))
}

func (t *axTree) apartFrom(o *AXNode, d, depth int) bool {
	switch {
	case o == nil || !o.shown:
		return true
	case depth > 3:
		return false
	case o.isText():
		if o.text == "" {
			return strings.TrimSpace(o.Node.Text) == "" && o.Node.Text != ""
		}
		c := o.text[0]
		if d < 0 {
			c = o.text[len(o.text)-1]
		}
		return axSpace(rune(c))
	case o.is("br"):
		return d < 0 || !o.Node.HasAttr("role")
	case o.is("img"), o.is("input") && forms.Type(o.Node) == "image":
		return false
	case o.st.Display != "inline" && o.st.Display != "contents" || !axHolds(o.Node) || o.Node.NS == "" && slices.Contains([]string{"canvas", "select", "button", "meter", "object"}, o.Node.Tag) || o.Node.Tag == "svg" || o.Node.Tag == "math":
		return true
	}
	switch strings.ToLower(o.Node.Get("role")) {
	case "gridcell", "cell", "columnheader", "rowheader":
		return true
	}
	if len(o.kids) == 0 {
		s := o.Node.Sibling(d)
		return s != nil && t.apartFrom(t.of[s], d, depth+1)
	}
	k := o.kids[0]
	if d < 0 {
		k = o.kids[len(o.kids)-1]
	}
	if k.Node == nil {
		return false
	}
	return t.apartFrom(k, d, depth+1)
}

func (o *AXNode) is(tag string) bool {
	return o != nil && o.Node != nil && o.Node.Type == dom.TypeElement && o.Node.NS == "" && o.Node.Tag == tag
}

func (o *AXNode) element() *dom.Node {
	if o != nil && o.Node != nil && o.Node.Type == dom.TypeElement {
		return o.Node
	}
	return nil
}

func (o *AXNode) isText() bool { return o.Node != nil && o.Node.Type == dom.TypeText }

// seen reports whether the style shows it.
func (o *AXNode) seen() bool {
	return o.shown && (o.st == nil || o.st.Visibility != "hidden" && o.st.Visibility != "collapse")
}

func (o *AXNode) focusable() bool {
	n := o.element()
	return n != nil && takesFocus(n) && o.shown && !o.inert
}

func (o *AXNode) disabled() bool {
	for a := o; a != nil; a = a.up {
		n := a.element()
		if n == nil {
			continue
		}
		if a == o && css.Disabled(n) {
			return true
		}
		if strings.EqualFold(n.Get("aria-disabled"), "true") && (a == o || !o.focusable() || true) {
			return true
		}
	}
	return false
}

// attr is an ARIA attribute, or what a custom element has said by ElementInternals.
func (o *AXNode) attr(name string) (string, bool) {
	n := o.element()
	if n == nil {
		return "", false
	}
	if n.HasAttr(name) {
		return n.Get(name), true
	}
	return "", false
}

// token is an attribute whose empty value and "undefined" are as none.
func (o *AXNode) token(name string) (string, bool) {
	v, ok := o.attr(name)
	v = strings.ToLower(strings.TrimSpace(v))
	if !ok || v == "" || v == "undefined" {
		return "", false
	}
	return v, true
}

func (o *AXNode) whether(name string) (on, said bool) {
	v, ok := o.token(name)
	return v != "false", ok
}

func axRefs(n *dom.Node, attr string) (l []*dom.Node) {
	if !n.HasAttr(attr) {
		return nil
	}
	root := n.Root()
	for _, id := range strings.Fields(n.Get(attr)) {
		if e := root.ByID(id); e != nil && !slices.Contains(l, e) {
			l = append(l, e)
		}
	}
	return l
}

func axAriaNamed(n *dom.Node) bool {
	return strings.TrimSpace(n.Get("aria-label")) != "" || len(axRefs(n, "aria-labelledby")) > 0 || len(axRefs(n, "aria-labeledby")) > 0
}

// ---- roles -----------------------------------------------------------------

// details is what o, a summary, is that of, or nil.
func (o *AXNode) details() *dom.Node {
	if o.up != nil && o.up.Part == "slot" && o.up.Host.Tag == "details" {
		return o.up.Host
	}
	return nil
}

func (o *AXNode) askedRole(asked string, plain bool) string {
	for _, r := range strings.Fields(strings.ToLower(asked)) {
		l := axAria[r]
		if l == nil || plain && (r == "form" || r == "region") {
			continue
		}
		in := func(roles ...string) bool {
			for a := o.up; a != nil; a = a.up {
				if slices.Contains(roles, a.Role) {
					return true
				}
				if a.Role != "GenericContainer" && a.Role != "None" && a.Role != "Group" {
					return false
				}
			}
			return false
		}
		switch l[0] {
		case "ListItem":
			if !in("List") {
				continue
			}
		case "ListBoxOption":
			if !in("ListBox") {
				continue
			}
		case "TreeItem":
			if !in("Tree", "TreeItem") {
				continue
			}
		}
		return l[0]
	}
	return ""
}

func (o *AXNode) roleByAria() string {
	n := o.element()
	if n == nil {
		return ""
	}
	r := o.askedRole(n.Get("role"), false)
	if (r == "Form" || r == "Region") && !axAriaNamed(n) && !n.HasAttr("title") && !n.HasAttr("aria-roledescription") {
		return o.askedRole(n.Get("role"), true)
	}
	switch r {
	case "None":
		if n.Tag == "iframe" || n.Tag == "frame" {
			return "IframePresentational"
		}
		if o.focusable() {
			return ""
		}
		for a := range n.Attr {
			if axUndoes[a] {
				return ""
			}
		}
	case "Button":
		return o.button()
	case "ComboBoxGrouping":
		if isEditableNode(n) || n.Tag == "input" || n.Tag == "textarea" {
			return "TextFieldWithComboBox"
		}
		if n.Tag == "select" && axDrops(n) {
			return ""
		}
		if !TakesText(n) {
			var field, any bool
			n.Walk(func(c *dom.Node) {
				field, any = field || c != n && TakesText(c), any || c != n && c.Type == dom.TypeElement
			})
			if !field && any {
				return "ComboBoxMenuButton"
			}
		}
	}
	return r
}

func (o *AXNode) button() string {
	if _, ok := o.token("aria-pressed"); ok {
		return "ToggleButton"
	}
	if v, ok := o.token("aria-haspopup"); ok && v != "false" && v != "dialog" {
		return "PopUpButton"
	}
	return "Button"
}

// axDrops reports whether a select shows its options as a menu.
func axDrops(n *dom.Node) bool {
	size, _ := strconv.Atoi(strings.TrimSpace(n.Get("size")))
	return !n.HasAttr("multiple") && size <= 1
}

func (o *AXNode) above(ok func(*AXNode) bool) *AXNode {
	for a := o.up; a != nil; a = a.up {
		if ok(a) {
			return a
		}
	}
	return nil
}

func (o *AXNode) roleByTag() string {
	if o.Node == nil {
		switch {
		case o.Role != "":
			return o.Role
		case o.Part == "::marker":
			return "ListMarker"
		case strings.HasSuffix(o.Part, " text"):
			return "StaticText"
		}
		return "GenericContainer"
	}
	n := o.Node
	switch n.Type {
	case dom.TypeText:
		return "StaticText"
	case dom.TypeElement:
	default:
		return "RootWebArea"
	}
	switch n.NS {
	case "math":
		if r := axMath[n.Tag]; r != "" {
			return r
		}
		return "GenericContainer"
	case "svg":
		switch n.Tag {
		case "svg":
			if o.up.element() != nil && o.up.Node.NS == "svg" {
				return "Group"
			}
			return "SvgRoot"
		case "a":
			if n.HasAttr("href") || n.HasAttr("xlink:href") || o.tree.mouse[n] {
				return "Link"
			}
			return "Group"
		case "g", "foreignObject":
			return "Group"
		case "image":
			return "Image"
		case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
			return "GraphicsSymbol"
		case "use":
			return "GraphicsObject"
		}
		return "GenericContainer"
	case "":
	default:
		return "GenericContainer"
	}
	switch n.Tag {
	case "a":
		if n.HasAttr("href") || o.tree.mouse[n] {
			return "Link"
		}
		return "GenericContainer"
	case "br":
		return "LineBreak"
	case "button":
		return o.button()
	case "summary":
		if d := o.details(); d != nil {
			if d.Get("name") != "" {
				return "DisclosureTriangleGrouped"
			}
			return "DisclosureTriangle"
		}
		return "GenericContainer"
	case "table":
		if o.dataTable() {
			return "Table"
		}
		return "LayoutTable"
	case "thead", "tbody", "tfoot":
		if in := o.above(func(a *AXNode) bool { return a.is("table") }); in != nil && in.Role != "LayoutTable" && axTable[in.Role] {
			return "RowGroup"
		}
		return "GenericContainer"
	case "tr":
		in := o.above(func(a *AXNode) bool { return a.is("table") })
		if in == nil || !axTable[in.Role] {
			return "GenericContainer"
		}
		if in.Role == "LayoutTable" {
			return "LayoutTableRow"
		}
		return "Row"
	case "td", "th":
		row := o.above(func(a *AXNode) bool { return a.is("tr") })
		if row == nil || !axRow[row.Role] {
			return "GenericContainer"
		}
		if row.Role == "LayoutTableRow" {
			return "LayoutTableCell"
		}
		if n.Tag == "td" {
			return "Cell"
		}
		switch strings.ToLower(n.Get("scope")) {
		case "row", "rowgroup":
			return "RowHeader"
		case "col", "colgroup":
			return "ColumnHeader"
		}
		return axHeaderBySiblings(n)
	case "input":
		if n.HasAttr("list") && forms.Type(n) != "color" && forms.Type(n) != "range" && n.Root().ByID(n.Get("list")) != nil {
			return "TextFieldWithComboBox"
		}
		r := axInput[forms.Type(n)]
		switch r {
		case "Button":
			if forms.Type(n) != "file" && forms.Type(n) != "image" {
				return o.button()
			}
		case "":
			return "TextField"
		}
		return r
	case "select":
		if axDrops(n) {
			return "ComboBoxSelect"
		}
		return "ListBox"
	case "option":
		if s := o.above(func(a *AXNode) bool { return a.is("select") }); s != nil && axDrops(s.Node) {
			return "MenuListOption"
		}
		return "ListBoxOption"
	case "li":
		if o.up != nil && o.up.aria != "" && o.up.Role == "None" {
			return "None"
		}
		return "ListItem"
	}
	if r := axTag[n.Tag]; r != "" {
		return r
	}
	if o.boxed {
		switch o.st.Display {
		case "list-item":
			return "ListItem"
		case "table", "inline-table":
			return "LayoutTable"
		case "table-row":
			if o.up != nil && o.up.Role == "LayoutTable" {
				return "LayoutTableRow"
			}
		}
		if n.HasAttr("popover") || n.HasAttr("autofocus") || n.HasAttr("draggable") {
			return "Group"
		}
	}
	return "GenericContainer"
}

func axHeaderBySiblings(n *dom.Node) string {
	near := func(d int) *dom.Node {
		for s := n.Sibling(d); s != nil; s = s.Sibling(d) {
			if s.Type == dom.TypeElement {
				return s
			}
		}
		return nil
	}
	next, before := near(1), near(-1)
	switch {
	case next == nil && before == nil:
		return "ColumnHeader"
	case next != nil && next.Tag == "th", before != nil && before.Tag == "th":
		return "ColumnHeader"
	}
	return "RowHeader"
}

// dataTable reports whether a table is one of data, by what it says of itself; Chromium
// also looks at its colors.
func (o *AXNode) dataTable() bool {
	n := o.Node
	if !o.boxed || n.HasAttr("role") || n.Get("summary") != "" || n.Get("rules") != "" || EditHost(n) != nil {
		return true
	}
	yes := false
	rows, cells, bordered := 0, 0, 0
	for _, c := range n.Children {
		switch c.Tag {
		case "thead", "tfoot", "caption", "col", "colgroup":
			return true
		}
	}
	n.Walk(func(c *dom.Node) {
		switch c.Tag {
		case "tr":
			rows++
		case "th":
			yes = true
		case "td":
			yes = yes || c.Get("headers") != "" || c.Get("abbr") != "" || c.Get("axis") != "" || c.Get("scope") != ""
			if b := o.tree.boxes[c]; b != nil && b.W >= 1 && b.H >= 1 {
				cells++
				if b.BorderW[0] > 0 || b.BorderW[1] > 0 || b.BorderW[2] > 0 || b.BorderW[3] > 0 {
					bordered++
				}
			}
		}
	})
	return yes || rows >= 20 || cells > 1 && bordered >= cells/2
}

// ---- what is left out ------------------------------------------------------

// judge gives o and what is in it their roles, and says what is ignored.
func (t *axTree) judge(o *AXNode) {
	o.native = o.roleByTag()
	o.aria = o.roleByAria()
	if o.Role = o.aria; o.Role == "" {
		o.Role = o.native
	}
	o.Ignored = o.ignore()
	for _, c := range o.kids {
		t.judge(c)
	}
	o.included = !o.gone && (!o.Ignored || o.includedAnyway())
}

// settle links what the tree has.
func (t *axTree) settle(o, up *AXNode) {
	o.Parent = up
	if o.isText() || strings.HasSuffix(o.Part, " text") {
		if !o.Ignored {
			t.lineUp(o)
		}
		return
	}
	var add func(*AXNode)
	add = func(in *AXNode) {
		for _, c := range in.kids {
			if c.included {
				o.Children = append(o.Children, c)
				t.settle(c, o)
			} else {
				add(c)
				c.Parent = o
			}
		}
	}
	add(o)
	if o.is("br") && !o.Ignored {
		o.text = "\n"
		t.lineUp(o)
	}
	switch o.Role {
	case "Section":
		if n := o.element(); axAriaNamed(n) || n.HasAttr("title") {
			o.Role = "Region"
		} else {
			o.Role = "SectionWithoutName"
		}
	case "SvgRoot":
		if !slices.ContainsFunc(o.Children, func(c *AXNode) bool { return !c.Ignored }) {
			o.Role = "Image"
		}
	case "Cell":
		if in := o.above(func(a *AXNode) bool { return !a.Ignored && axTable[a.Role] }); in != nil && (in.Role == "Grid" || in.Role == "TreeGrid") {
			o.Role = "GridCell"
		}
	case "Header", "Footer", "Complementary":
		if in := o.above(func(a *AXNode) bool {
			return slices.Contains([]string{"Article", "Complementary", "Main", "Navigation", "Section", "SectionWithoutName", "Region"}, a.Role)
		}); in != nil {
			switch {
			case o.Role != "Complementary":
				o.Role = "Section" + o.Role
			case o.aria == "" && !axAriaNamed(o.Node) && !o.Node.HasAttr("title"):
				o.Role = "GenericContainer"
			}
		}
	}
}

// lineUp gives text the lines it shows in.
func (t *axTree) lineUp(o *AXNode) {
	keep, lines := t.p.keepsSpace(o.up.home())
	var add func(string)
	add = func(s string) {
		if n := len(s); lines && n > 1 && s[n-1] == '\n' {
			add(s[:n-1])
			s = "\n"
		}
		o.Children = append(o.Children, &AXNode{Host: o.home(), Part: "line", At: len(o.Children), Role: "InlineTextBox", tree: t, st: o.st, text: s, Parent: o, up: o, shown: true, boxed: true, included: true})
	}
	if o.text == "" || o.up.is("canvas") {
		return
	}
	if o.Node == nil {
		add(o.text)
		return
	}
	// The lines are of all text right in the element: this one's begins after that
	// before it.
	before := 0
	for _, c := range o.up.kids {
		if c == o {
			break
		}
		if c.isText() {
			before += axSolid(c.text)
		}
	}
	at, from := 0, 0
	rest := o.text
	var ln *layout.Line
	for _, l := range t.lines[o.up.home()] {
		if l.ln != ln && ln != nil && at > before && at < before+axSolid(o.text) {
			i := axAfter(rest, at-before-from)
			add(rest[:i])
			rest, from = rest[i:], at-before
		}
		ln = l.ln
		at += axSolid(l.text)
	}
	if keep || lines {
		for i := strings.IndexByte(rest, '\n'); i >= 0; i = strings.IndexByte(rest, '\n') {
			if i > 0 {
				add(rest[:i])
			}
			add("\n")
			rest = rest[i+1:]
		}
	}
	if rest != "" {
		add(rest)
	}
}

func axSolid(s string) (n int) {
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

// axAfter is where s goes on after n characters and the white space behind them.
func axAfter(s string, n int) int {
	for i, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

func (o *AXNode) because(name string, by *AXNode) bool {
	o.Reasons = append(o.Reasons, AXReason{name, by})
	return true
}

// ignore says whether screen readers aren't told of o, and why.
func (o *AXNode) ignore() bool {
	n := o.element()
	if o.up == nil {
		return false
	}
	switch {
	case o.hidden == o:
		return o.because("ariaHiddenElement", nil)
	case o.hidden != nil:
		return o.because("ariaHiddenSubtree", o.hidden)
	case o.inert:
		if m := o.tree.modal; m != nil && (n == nil || !m.Contains(n)) {
			if in := o.tree.of[m]; in != nil {
				return o.because("activeModalDialog", in)
			}
		}
		return o.because("inertElement", nil) // of what is in it too, as its style is handed down
	}
	switch o.Part {
	case "wrap":
		return true
	case "slot", "content":
		return o.because("uninteresting", nil)
	case "editor", "editor text", "label text", "lines", "picture":
		return !o.seen()
	}
	if s := o.above(func(a *AXNode) bool { return a.is("select") }); s != nil && axDrops(s.Node) && s.shown { // the options have no box until the menu opens
		return s.Ignored
	}
	if !o.shown && !o.is("option") {
		return o.because("notRendered", nil)
	}
	if !o.seen() {
		return o.because("notVisible", nil)
	}
	if o.Role == "None" {
		return o.because("presentationalRole", nil)
	}
	if o.Role == "RubyAnnotation" || o.Role == "StaticText" && o.up.Role == "RubyAnnotation" {
		return true
	}
	if n != nil {
		if show, sure := o.means(n); sure {
			return !show
		}
	}
	if !o.boxed {
		return o.because("uninteresting", nil)
	}
	if o.Node == nil {
		switch {
		case o.Part == "::marker text":
			return o.up.up.Role != "None" && o.because("presentationalRole", nil)
		case o.Part == "::marker":
			if o.up.is("summary") || o.up.Role == "None" {
				return o.because("presentationalRole", nil)
			}
			return false
		case strings.HasSuffix(o.Part, " text"):
			return false
		}
		if o.text != "" && !strings.HasPrefix(o.st.Part(o.Part).Display, "inline") {
			return false
		}
		return o.because("uninteresting", nil)
	}
	if o.isText() {
		if o.text == "" {
			return o.because("uninteresting", nil)
		}
		for a := o.up; a != nil && a.Ignored; a = a.up {
			if a.Role == "LabelText" {
				return o.because("presentationalRole", nil)
			}
		}
		return false
	}
	if o.Role == "Canvas" {
		if len(n.Children) > 0 {
			return false
		}
		if w, h, _, _, _ := o.tree.p.BoxOf(n); o.boxed && min(w, h) < 10 { // with AccessibilityCanvas, which Chromium is trying out: too small for text
			return o.because("probablyPresentational", nil)
		}
		return false
	}
	if n.Tag == "br" {
		return false
	}
	if b := o.tree.boxes[n]; b != nil && o.st.Overflow != "visible" && o.st.Overflow != "clip" && o.st.Overflow != "" && p2(o.st) {
		return false
	}
	if o.st.Position != "" && o.st.Position != "static" {
		return false
	}
	if o.tree.flows[n] && !o.tree.undrawn(o) {
		return false
	}
	return o.because("uninteresting", nil)
}

// p2 reports whether a box can be scrolled by the person.
func p2(st *css.Style) bool {
	for _, v := range []string{st.OverflowX, st.OverflowY} {
		if v == "auto" || v == "scroll" {
			return true
		}
	}
	return false
}

// means says whether o is told of for what it is, if that alone decides it.
func (o *AXNode) means(n *dom.Node) (show, sure bool) {
	if n.NS == "svg" {
		for a := n; a != nil; a = a.Parent {
			if a.Tag == "symbol" || a.Tag == "defs" {
				return false, true
			}
		}
		if n.Tag == "svg" && o.native == "SvgRoot" {
			for _, c := range n.Children {
				if c.Type == dom.TypeElement {
					return true, true
				}
			}
		}
		for _, c := range n.Children {
			if c.Type == dom.TypeElement && (c.Tag == "title" || c.Tag == "desc") {
				return true, true
			}
		}
	}
	switch {
	case axTable[o.Role], axRow[o.Role], axCell[o.Role], n.NS == "" && (n.Tag == "thead" || n.Tag == "tfoot"):
		return true, true
	case n.Tag == "html":
		return !o.because("uninteresting", nil), true
	case n.Tag != "body" && o.focusable(), o.Role == "Link", !o.disabled() && (axClickable[o.native] || o.tree.mouse[n] || n.HasAttr("onclick") || n.HasAttr("onmousedown") || n.HasAttr("onmouseup") || n.HasAttr("contenteditable")),
		o.Role == "Heading", n.Tag == "header", n.Tag == "footer", axControl[o.Role], n.Tag == "optgroup", o.askedRole(n.Get("role"), false) != "", EditHost(n) == n:
		return true, true
	case n.NS == "" && (n.Tag == "legend" || n.Tag == "fieldset" || n.Tag == "output"), axShown[o.Role], n.Tag == "hgroup":
		return true, true
	}
	for a := range n.Attr {
		if strings.HasPrefix(a, "aria-") {
			return true, true
		}
	}
	if n.Get("title") != "" {
		return true, true
	}
	if o.Role == "Image" && n.NS == "" {
		if n.HasAttr("alt") && strings.TrimSpace(n.Get("alt")) == "" {
			return !o.because("emptyAlt", nil), true
		}
		return true, true
	}
	if n.NS != "svg" && n.Root().Type == dom.TypeDocument && (n.Tag == "a" && n.Get("name") != "" || n.Get("id") != "" && n.Tag != "label" && n.Tag != "optgroup") {
		return true, true // a link may lead to it
	}
	if n.NS == "" && o.boxed && n.Tag != "br" && n.Tag != "canvas" && strings.HasPrefix(o.st.Display, "inline-") && n.Parent != nil { // an atom on the line, among others
		elements := 0
		for _, c := range n.Parent.Children {
			if c.Type == dom.TypeElement {
				elements++
			}
		}
		if elements > 1 {
			return true, true
		}
	}
	switch {
	case n.Tag == "span" && n.NS == "":
		return !o.because("uninteresting", nil), true
	case n.Tag == "label" && n.NS == "":
		if c := axRedundant(o.tree, n); c != nil {
			return !o.because("labelFor", c), true
		}
		return true, true
	case n.Tag == "foreignObject":
		return !o.because("presentationalRole", nil), true
	}
	return false, false
}

// axRedundant is the check box or radio button that a label says no more than the name
// of, or nil.
func axRedundant(t *axTree, label *dom.Node) *AXNode {
	c := fieldOfLabel(label)
	if c == nil || c.Tag != "input" || forms.Type(c) != "checkbox" && forms.Type(c) != "radio" || axAriaNamed(c) {
		return nil
	}
	o := t.of[c]
	if o == nil || !o.seen() {
		return nil
	}
	var in []*dom.Node
	for _, k := range label.Children {
		if k.Type == dom.TypeElement {
			in = append(in, k)
		}
	}
	if len(in) == 0 || len(in) == 1 && in[0] == c {
		return o
	}
	return nil
}

func fieldOfLabel(label *dom.Node) *dom.Node {
	if label.HasAttr("for") {
		return label.Root().ByID(label.Get("for"))
	}
	var found *dom.Node
	label.Walk(func(n *dom.Node) {
		if found == nil && n != label && slices.Contains(n.Labels(), label) {
			found = n
		}
	})
	return found
}

// includedAnyway reports whether the tree has o though it is ignored: others need it.
func (o *AXNode) includedAnyway() bool {
	if o.owns {
		return true
	}
	if o.Node == nil {
		return o.hidden == nil && !o.inert || strings.HasPrefix(o.Part, "::") && !strings.HasSuffix(o.Part, " text")
	}
	n := o.Node
	if n.NS == "" && n.Tag == "label" {
		return true
	}
	if up := o.up.element(); up != nil {
		if up.Tag == "label" && up.NS == "" && n.Tag != "span" || up.Tag == "rt" {
			return true
		}
	}
	if n.Parent == nil || o.up.Node != n.Parent { // it is in a slot, or right in a shadow tree
		return true
	}
	if n.Type != dom.TypeElement {
		return o.usedAsName() && (!o.seen() || o.hidden != nil)
	}
	for _, c := range o.kids {
		if c.Node == nil {
			return true
		}
	}
	if o.usedAsName() && (!o.shown && n.Tag != "datalist" && n.Tag != "option" || o.shown && (!o.seen() || o.hidden != nil && n.Tag != "iframe")) {
		return true
	}
	switch o.Role {
	case "Video", "Audio", "Menu":
		return true
	}
	if n.NS == "" {
		switch n.Tag {
		case "html", "rt", "table", "tbody", "tr", "td", "th":
			return true
		}
	}
	if o.Role != "None" && o.hidden == nil && !o.inert && o.seen() && o.boxed && o.breaks() {
		return true
	}
	return n.HasAttr("lang")
}

// breaks reports whether a new line begins with o.
func (o *AXNode) breaks() bool {
	d := o.st.Display
	if up := o.up; up.st != nil && (strings.HasSuffix(up.st.Display, "flex") || strings.HasSuffix(up.st.Display, "grid")) && d != "contents" {
		return true
	}
	return !(strings.HasPrefix(d, "inline") || d == "contents" || strings.HasPrefix(d, "ruby") || d == "table-cell")
}

func (o *AXNode) usedAsName() bool {
	for a := o; a != nil; a = a.up {
		if a.Node != nil && o.tree.named[a.Node] {
			return true
		}
	}
	return false
}

// Renders reports whether n has a box of its own in the page: Chromium's console tells
// the names and roles of those elements only.
func (p *Page) Renders(n *dom.Node) bool {
	p.ensureBox()
	if st := p.Styles[n]; st == nil || st.Display == "contents" {
		return false
	}
	if n.NS == "" && (n.Tag == "option" || n.Tag == "optgroup") {
		for s := n; s != nil; s = s.Parent {
			if s.Tag == "select" && axDrops(s) {
				return false
			}
		}
	}
	for at := n; at != nil && at.Type == dom.TypeElement; at = at.Up() {
		if st := p.Styles[at]; st == nil || st.Display == "none" {
			return false
		}
	}
	return true
}
