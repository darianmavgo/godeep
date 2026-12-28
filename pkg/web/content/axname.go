package content

import (
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// Names, descriptions, values and states of the accessibility tree, by Chromium's
// rules (AXNodeObject::TextAlternative, Description and
// inspector_type_builder_helper.cc). Names from interestfor and popovers are
// left out.

// AXSource is a place that a name may come from, with what is there.
type AXSource struct {
	Type       string // of AXValueSourceType
	Attribute  string
	Native     string // of AXValueNativeSourceType
	Text       *string
	Said       *string // the attribute's value
	Nodes      []AXRelated
	Superseded bool
	Invalid    bool
}

// AXRelated is a node that a name or a state is about.
type AXRelated struct {
	Node *AXNode
	Text *string
}

// AXState is a property of a node: Type is the protocol's of its value.
type AXState struct {
	Name, Type string
	Value      any
	Nodes      []AXRelated
}

// axNaming is one search for a name.
type axNaming struct {
	seen    map[*AXNode]bool
	sources *[]AXSource // nil if nobody asks
	found   bool
}

// Name is what o is called, where that is from, and all places looked at.
func (o *AXNode) Name() (name, from string, sources []AXSource) {
	name, from = o.naming(&axNaming{seen: map[*AXNode]bool{}, sources: &sources}, false, nil)
	if o.Part == "line" {
		return name, from, nil
	} else if o.ofText() || o.Part == "::marker" || o.is("br") {
		return name, from, sources
	}
	return strings.Join(strings.FieldsFunc(name, axSpace), " "), from, sources
}

// nameOnly is the name without the search for all sources.
func (o *AXNode) nameOnly() (string, string) {
	return o.naming(&axNaming{seen: map[*AXNode]bool{}}, false, nil)
}

func axSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }

func (o *AXNode) ofText() bool {
	return o.isText() || o.Part == "line" || strings.HasSuffix(o.Part, " text")
}

// look notes a place, and reports whether the search is over with text.
func (s *axNaming) look(src AXSource) bool {
	if s.sources == nil {
		return src.Text != nil
	}
	src.Superseded = s.found
	s.found = s.found || src.Text != nil
	*s.sources = append(*s.sources, src)
	return false
}

// first is the text of the first source that has any.
func (s *axNaming) first() (string, string) {
	if s.sources != nil {
		for _, src := range *s.sources {
			if src.Text != nil && !src.Superseded {
				from := src.Type
				switch {
				case src.Attribute == "title":
					from = "title"
				case src.Native == "tablecaption":
					from = "caption"
				case src.Attribute == "value":
					from = "value"
				}
				return *src.Text, from
			}
		}
	}
	return "", ""
}

func axText(s string) *string { return &s }

// naming is the text for o. inner is that it is asked for as a part of another's, and
// root the element that aria-labelledby or aria-describedby has led to.
func (o *AXNode) naming(s *axNaming, inner bool, root *AXNode) (string, string) {
	if o.ofText() {
		s.seen[o] = true
		text := o.text
		if o.up.is("canvas") {
			s.look(AXSource{Type: "relatedElement", Attribute: "aria-labelledby"})
			s.look(AXSource{Type: "attribute", Attribute: "aria-label"})
		}
		s.look(AXSource{Type: "contents", Text: &text})
		return text, "contents"
	}
	n := o.element()
	if o.Part == "::marker" {
		if inner {
			return "", ""
		}
		text := o.text
		s.look(AXSource{Type: "contents", Text: &text})
		return text, "contents"
	}
	if o.is("br") {
		s.look(AXSource{Type: "contents", Text: axText("\n")})
		return "\n", "contents"
	}
	if inner && !s.seen[o] {
		if v, ok := o.valueInName(); ok {
			s.look(AXSource{Type: "attribute", Text: &v})
			return v, "value"
		}
	}
	been := s.seen[o]
	s.seen[o] = true
	if n != nil && n.Tag != "slot" && o.unread(root) {
		return "", ""
	}
	if n != nil && n.Tag != "slot" {
		if root == nil && !been {
			attr := "aria-labelledby"
			if !n.HasAttr(attr) && n.HasAttr("aria-labeledby") {
				attr = "aria-labeledby"
			}
			src := AXSource{Type: "relatedElement", Attribute: attr}
			if n.HasAttr(attr) {
				src.Said = axText(n.Get(attr))
				if text, l, ok := o.textOf(s, axRefs(n, attr), true); ok && strings.TrimSpace(text) != "" {
					src.Text, src.Nodes = &text, l
				} else {
					src.Invalid = true
				}
			}
			if s.look(src) {
				return *src.Text, "relatedElement"
			}
		}
		src := AXSource{Type: "attribute", Attribute: "aria-label"}
		if v := n.Get("aria-label"); strings.TrimSpace(v) != "" {
			src.Text, src.Said = &v, &v
		}
		if s.look(src) {
			return *src.Text, "attribute"
		}
	}
	if s.sources != nil && n == nil && (o.Part == "editor" || o.Part == "popup" || strings.HasPrefix(o.Part, "::")) {
		s.look(AXSource{Type: "relatedElement", Attribute: "aria-labelledby"})
		s.look(AXSource{Type: "attribute", Attribute: "aria-label"})
		if o.Part == "popup" {
			s.look(AXSource{Type: "attribute", Attribute: "title"})
		}
	}
	if s.sources != nil && o.Part == "picture" {
		s.look(AXSource{Type: "relatedElement", Attribute: "aria-labelledby"})
		s.look(AXSource{Type: "attribute", Attribute: "aria-label"})
		s.look(AXSource{Type: "attribute", Attribute: "alt"})
		s.look(AXSource{Type: "attribute", Attribute: "title"})
	}
	text, from := o.nativeName(s)
	if text != "" && s.sources == nil {
		return text, from
	}
	empty := from == "explicitlyEmpty"
	if alt, broken := axInstead(n); s.sources != nil && broken {
		src := AXSource{Type: "contents"}
		if alt != "" {
			src.Text = &alt
		}
		s.look(src)
	} else if o.contentsCount(inner, root) && !(from == "contents" && o.is("input") && forms.Type(n) != "file") {
		text := o.inside(s, root)
		src := AXSource{Type: "contents"}
		if text != "" {
			src.Text = &text
		}
		if s.look(src) {
			return text, "contents"
		}
	}
	if n != nil && (root != nil || !axNameless[o.Role] || dom.CustomName(n.Tag) || o.Ignored || o.focusable()) && !(empty && (n.Tag == "img" || n.Tag == "area")) {
		if s.title(n) {
			return n.Get("title"), "title"
		}
	}
	if text, from := s.first(); from != "" {
		return text, from
	}
	if empty {
		return "", from
	}
	return "", ""
}

// axInstead is what shows in the place of the picture of a button that has none.
func axInstead(n *dom.Node) (string, bool) {
	if n == nil || n.Tag != "input" || !n.IsPicture() || n.State&dom.Broken == 0 {
		return "", false
	}
	for _, a := range [...]string{"alt", "title", "value"} {
		if n.HasAttr(a) {
			return n.Get(a), true
		}
	}
	return "Submit", true
}

func (s *axNaming) title(n *dom.Node) bool {
	src := AXSource{Type: "attribute", Attribute: "title"}
	if v := n.Get("title"); v != "" {
		src.Text, src.Said = &v, &v
	}
	return s.look(src)
}

// unread reports whether what o says is left out of names, for it doesn't show.
func (o *AXNode) unread(root *AXNode) bool {
	if o.Node == nil {
		return false
	}
	if o.is("noscript") {
		return true
	}
	if o.up == nil || o.isText() {
		return false
	}
	if root != nil && (!root.seen() || root.hidden != nil) {
		return false
	}
	if o.hidden == o {
		return true
	}
	if s := o.above(func(a *AXNode) bool { return a.is("select") }); s != nil {
		return false
	}
	return !o.seen()
}

// contentsCount reports whether what is in o names it.
func (o *AXNode) contentsCount(inner bool, root *AXNode) bool {
	if o.is("select") || o.up == nil {
		return false
	}
	if axTextField[o.Role] && root != o {
		return false
	}
	if root != nil {
		return true
	}
	switch {
	case o.Role == "MenuListOption":
		return !axOneText(o.Node)
	case axFromContents[o.Role]:
		return true
	case o.Role == "Row":
		in := o.above(func(a *AXNode) bool { return !a.Ignored && a.Role != "RowGroup" && a.Role != "Group" })
		return in != nil && (in.Role == "Grid" || in.Role == "TreeGrid")
	case o.Role == "RubyAnnotation":
		return !inner
	case o.Role == "Group":
		if n := o.element(); n == nil || n.Tag != "address" && n.NS != "svg" {
			return false
		}
	case !axInName[o.Role]:
		return false
	}
	if n := o.element(); n != nil && (n.Tag == "body" || n.Tag == "html") {
		return false
	}
	if inner {
		return true
	}
	return o.Node != nil && o.Node == o.tree.focus && o.Role != "List" && o.Role != "DescriptionList" && EditHost(o.Node) == nil && o.Node.Get("aria-activedescendant") == ""
}

func axOneText(n *dom.Node) bool { return len(n.Children) == 1 && n.Children[0].Type == dom.TypeText }

// inside is the text of what is in o.
func (o *AXNode) inside(s *axNaming, root *AXNode) string {
	if n := o.element(); n != nil && !axHolds(n) && len(o.kids) == 0 {
		if n.Tag == "option" {
			return n.TextContent()
		}
		return ""
	}
	var b strings.Builder
	var last *AXNode
	lastFrom := ""
	between := false // there is a block that isn't read
	var each func(in *AXNode)
	each = func(in *AXNode) {
		for _, c := range in.kids {
			if !c.included {
				if !c.unread(root) {
					each(c)
				} else if c.element() != nil && o.tree.block(c) == c {
					between = true
				}
				continue
			}
			if len(s.seen) > 100 {
				return
			}
			if s.seen[c] || c.unread(root) {
				between = between || c.element() != nil && o.tree.block(c) == c
				continue
			}
			text, from := "", ""
			quiet := &axNaming{seen: s.seen}
			if c.Role == "None" && c.element() != nil {
				if axHolds(c.Node) {
					text = c.inside(quiet, root)
				}
			} else {
				text, from = c.naming(quiet, true, root)
			}
			if text != "" && last != nil && b.Len() > 0 && !axSpace(rune(b.String()[b.Len()-1])) && !axSpace(rune(text[0])) && (between || o.tree.apart(last, c, lastFrom, from)) {
				b.WriteByte(' ')
			}
			b.WriteString(text)
			last, between = c, false
			if text != "" {
				lastFrom = from
			}
		}
	}
	each(o)
	return b.String()
}

// apart reports whether the texts of a and b, which follow each other, are two words.
func (t *axTree) apart(a, b *AXNode, fromA, fromB string) bool {
	if t.block(a) != t.block(b) || !a.boxed || !b.boxed {
		return true
	}
	atom := func(o *AXNode) bool {
		n := o.element()
		return n != nil && (strings.HasPrefix(o.st.Display, "inline-") || n.NS == "" && slices.Contains([]string{"img", "input", "select", "textarea", "button", "video", "canvas", "iframe"}, n.Tag))
	}
	if atom(a) || atom(b) {
		return true
	}
	told := func(from string) bool { return from != "" && from != "contents" && from != "explicitlyEmpty" }
	return told(fromA) || told(fromB) || axControl[a.Role] || axControl[b.Role]
}

// block is the block that o is or is in.
func (t *axTree) block(o *AXNode) *AXNode {
	for ; o != nil; o = o.up {
		if o.Node == nil || o.isText() {
			if strings.HasPrefix(o.Part, "::") && !strings.HasSuffix(o.Part, " text") && o.st != nil {
				if p := o.st.Part(o.Part); p != nil && !strings.HasPrefix(p.Display, "inline") {
					return o
				}
			}
			continue
		}
		if o.st == nil || !strings.HasPrefix(o.st.Display, "inline") && o.st.Display != "contents" {
			return o
		}
	}
	return nil
}

// textOf is the text of elements that name or describe o. byARIA is that an attribute
// leads to them.
func (o *AXNode) textOf(s *axNaming, l []*dom.Node, byARIA bool) (text string, by []AXRelated, any bool) {
	var parts []string
	for _, e := range l {
		a := o.tree.of[e]
		if a == nil {
			continue
		}
		var root *AXNode
		if byARIA {
			root = a
		}
		got, _ := a.naming(&axNaming{seen: s.seen}, true, root)
		s.seen[a] = true
		by = append(by, AXRelated{a, &got})
		if got != "" {
			parts = append(parts, got)
		}
	}
	return strings.Join(parts, " "), by, len(by) > 0
}

// nativeName is the name that HTML gives o.
func (o *AXNode) nativeName(s *axNaming) (string, string) {
	if o.up == nil {
		s.look(AXSource{Type: "relatedElement", Attribute: "aria-labelledby"})
		s.look(AXSource{Type: "attribute", Attribute: "aria-label"})
		src := AXSource{Type: "attribute", Attribute: "aria-label"}
		root := o.tree.p.Doc.First("html")
		if root != nil && root.Get("aria-label") != "" {
			src.Text, src.Said = axText(root.Get("aria-label")), axText(root.Get("aria-label"))
		}
		if s.look(src) {
			return *src.Text, "attribute"
		}
		if s.sources != nil && src.Text == nil {
			(*s.sources)[len(*s.sources)-1].Superseded = true // so says Chromium
		}
		t := o.tree.p.Doc.First("title")
		if t == nil {
			s.look(AXSource{Type: "relatedElement", Native: "title"})
			return "", "relatedElement"
		}
		title := strings.Join(strings.FieldsFunc(t.TextContent(), axSpace), " ")
		src = AXSource{Type: "relatedElement", Native: "title", Text: &title}
		if title == "" {
			src.Type, src.Text = "attribute", nil // so says Chromium of a title that is empty
		}
		s.look(src)
		return title, "relatedElement"
	}
	n := o.element()
	if n == nil {
		return "", ""
	}
	if n.NS == "svg" {
		src := AXSource{Type: "relatedElement", Native: "title"}
		for _, c := range n.Children {
			if c.Tag == "title" && c.TextContent() != "" {
				src.Text = axText(strings.TrimSpace(c.TextContent()))
				break
			}
		}
		if s.look(src) {
			return *src.Text, "relatedElement"
		}
		return "", ""
	}
	if n.NS != "" {
		return "", ""
	}
	related := func(native string, by *AXNode) (string, bool) {
		src := AXSource{Type: "relatedElement", Native: native}
		if by != nil {
			text, _ := by.naming(&axNaming{seen: s.seen}, true, nil)
			src.Text, src.Nodes = &text, []AXRelated{{by, &text}}
		}
		if s.look(src) {
			return *src.Text, true
		}
		return "", false
	}
	switch n.Tag {
	case "option":
		text := strings.Join(strings.FieldsFunc(dom.OptionText(n), axSpace), " ")
		if l := n.Get("label"); l != "" {
			text = l
		}
		if text != "" {
			s.look(AXSource{Type: "contents", Text: &text})
			return text, "contents"
		}
	case "optgroup":
		if l := n.Get("label"); l != "" {
			s.look(AXSource{Type: "attribute", Text: &l})
			return l, "attribute"
		}
	}
	if axLabelable(n) {
		src := AXSource{Type: "relatedElement", Native: "label"}
		if l := n.Labels(); len(l) > 0 {
			src.Native = "labelwrapped"
			if last := l[len(l)-1]; last.Get("for") != "" && last.Get("for") == n.Get("id") {
				src.Native = "labelfor"
			}
			if text, by, ok := o.textOf(s, l, false); ok {
				text = strings.TrimFunc(text, axSpace)
				src.Text, src.Nodes = &text, by
			} else {
				src.Invalid = true
			}
		}
		if s.look(src) {
			return *src.Text, "relatedElement"
		}
	}
	typ := ""
	if n.Tag == "input" {
		typ = forms.Type(n)
	}
	switch typ {
	case "button", "submit", "reset":
		src := AXSource{Type: "attribute", Attribute: "value"}
		if n.HasAttr("value") {
			src.Text = axText(n.Get("value"))
		}
		if s.look(src) {
			return *src.Text, "value"
		}
		if label := map[string]string{"submit": "Submit", "reset": "Reset"}[typ]; label != "" && !n.HasAttr("value") {
			s.look(AXSource{Type: "contents", Text: &label})
			return label, "contents"
		}
		return "", ""
	case "image":
		for _, a := range [...]string{"alt", "value"} {
			src := AXSource{Type: "attribute", Attribute: a}
			if v := n.Get(a); v != "" || a == "value" && n.HasAttr(a) {
				src.Text = &v
				if a == "alt" {
					src.Said = &v
				}
			}
			if s.look(src) {
				return *src.Text, "attribute"
			}
		}
		if s.title(n) {
			return n.Get("title"), "title"
		}
		s.look(AXSource{Type: "attribute", Attribute: "type", Said: axText(n.Get("type")), Text: axText("Submit")})
		return "Submit", "value"
	case "file":
		text := "Choose File"
		if n.HasAttr("multiple") {
			text = "Choose Files"
		}
		if s.look(AXSource{Type: "contents", Attribute: "value", Text: &text}) {
			return text, "contents"
		}
	}
	if n.Tag == "textarea" || typ != "" && isEditableNode(n) && !layout.IsDate(n) || typ != "" && css2TextType(typ) {
		if s.title(n) {
			return n.Get("title"), "title"
		}
		src := AXSource{Type: "placeholder", Attribute: "placeholder"}
		if v := n.Get("placeholder"); v != "" {
			src.Text, src.Said = axText(strings.NewReplacer("\r", "", "\n", "").Replace(v)), &v
			if n.Tag == "textarea" {
				src.Text = &v
			}
		}
		if s.look(src) {
			return *src.Text, "placeholder"
		}
	}
	if axTextField[o.Role] && (o.Role != "SpinButton" || n.Tag == "input") || EditHost(n) == n {
		src := AXSource{Type: "placeholder", Attribute: "aria-placeholder"}
		if v := n.Get("aria-placeholder"); v != "" {
			src.Text, src.Said = &v, &v
		}
		if s.look(src) {
			return *src.Text, "placeholder"
		}
		return "", ""
	}
	switch n.Tag {
	case "img", "area":
		src := AXSource{Type: "attribute", Attribute: "alt"}
		from := "attribute"
		if n.HasAttr("alt") {
			src.Text, src.Said = axText(n.Get("alt")), axText(n.Get("alt"))
			if n.Get("alt") == "" {
				from = "explicitlyEmpty"
			}
		}
		s.look(src)
		return n.Get("alt"), from
	case "table":
		var caption *AXNode
		for _, c := range n.Children {
			if a := o.tree.of[c]; c.Tag == "caption" && a != nil && a.seen() && a.hidden == nil {
				caption = a
				break
			}
		}
		if text, ok := related("tablecaption", caption); ok {
			return text, "caption"
		}
		src := AXSource{Type: "attribute", Attribute: "summary"}
		if n.HasAttr("summary") {
			src.Text, src.Said = axText(n.Get("summary")), axText(n.Get("summary"))
		}
		if s.look(src) {
			return *src.Text, "attribute"
		}
	case "fieldset":
		var legend *AXNode
		for _, c := range n.Children {
			if c.Tag == "legend" {
				if a := o.tree.of[c]; a != nil && !s.seen[a] {
					legend = a
				}
				break
			}
		}
		if text, ok := related("legend", legend); ok {
			return text, "relatedElement"
		}
	}
	return "", ""
}

func css2TextType(typ string) bool {
	return slices.Contains([]string{"text", "password", "email", "tel", "url", "search", "number"}, typ)
}

func axLabelable(n *dom.Node) bool {
	switch n.Tag {
	case "button", "meter", "output", "progress", "select", "textarea":
		return true
	case "input":
		return forms.Type(n) != "hidden"
	}
	return n.IsField()
}

// valueInName is what a control inside a label gives to a name: its value.
func (o *AXNode) valueInName() (string, bool) {
	n := o.element()
	switch {
	case n == nil:
		return "", false
	case axTextField[o.Role]:
		return o.Value(), true
	case axRange[o.Role]:
		if v, ok := o.attr("aria-valuetext"); ok {
			return v, true
		}
		if v, ok := o.number(); ok {
			return axNumeral(v), true
		}
	case o.is("select"):
		var l []string
		for _, c := range n.Options() {
			if c.HasAttr("selected") {
				l = append(l, strings.TrimSpace(dom.OptionText(c)))
			}
		}
		return strings.Join(l, " "), true
	case o.Role == "ListBox", o.Role == "ComboBoxGrouping", o.Role == "ComboBoxMenuButton":
		var l []string
		n.Walk(func(c *dom.Node) {
			if a := o.tree.of[c]; a != nil && a.Role == "ListBoxOption" && strings.EqualFold(c.Get("aria-selected"), "true") {
				name, _ := a.nameOnly()
				l = append(l, name)
			}
		})
		if len(l) > 0 {
			return strings.Join(l, " "), true
		}
	}
	return "", false
}

func axNumeral(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// ---- description and value -------------------------------------------------

// Description says more of o than its name, which is from from.
func (o *AXNode) Description(from string) string {
	n := o.element()
	if n == nil {
		return ""
	}
	text := func() string {
		if l := axRefs(n, "aria-describedby"); len(l) > 0 {
			if s, _, ok := o.textOf(&axNaming{seen: map[*AXNode]bool{}}, l, true); ok {
				return s
			}
		}
		if n.HasAttr("aria-description") {
			return n.Get("aria-description")
		}
		if n.NS == "svg" {
			for _, c := range n.Children {
				if c.Tag == "desc" && c.TextContent() != "" {
					return c.TextContent()
				}
			}
			if axAriaNamed(n) {
				for _, c := range n.Children {
					if c.Tag == "title" && c.TextContent() != "" {
						return c.TextContent()
					}
				}
			}
		}
		if n.Tag == "input" && from != "value" && slices.Contains([]string{"button", "submit", "reset"}, forms.Type(n)) && n.HasAttr("value") {
			return n.Get("value")
		}
		if o.Role == "Ruby" {
			for _, c := range o.Children {
				if c.is("rt") {
					s, _ := c.naming(&axNaming{seen: map[*AXNode]bool{}}, false, nil)
					return s
				}
			}
		}
		if n.Tag == "table" && from != "caption" {
			for _, c := range n.Children {
				if a := o.tree.of[c]; c.Tag == "caption" && a != nil && a.seen() && a.hidden == nil {
					s, _ := a.naming(&axNaming{seen: map[*AXNode]bool{}}, true, nil)
					return s
				}
			}
		}
		if n.Tag == "summary" && from != "contents" {
			if s := o.inside(&axNaming{seen: map[*AXNode]bool{}}, nil); s != "" {
				return s
			}
		}
		if t := n.Get("title"); from != "title" && t != "" && strings.TrimSpace(t) != strings.TrimSpace(o.tree.p.InnerText(n)) {
			return t
		}
		return ""
	}()
	return strings.Join(strings.FieldsFunc(text, axSpace), " ")
}

// Value is what is in a control, as text.
func (o *AXNode) Value() string {
	n := o.element()
	if n == nil {
		return ""
	}
	if (axTextField[o.Role] || EditHost(n) == n) && !isEditableNode(n) && EditHost(n) != nil {
		return o.tree.p.InnerText(n)
	}
	switch n.Tag {
	case "select":
		if !axDrops(n) {
			return ""
		}
		if c := n.ChosenOption(); c != nil {
			if c.HasAttr("aria-label") {
				return c.Get("aria-label")
			}
			return strings.TrimSpace(layout.OptionLabel(c))
		}
		return ""
	case "textarea":
		return nodeValue(n)
	case "input":
		switch typ := forms.Type(n); typ {
		case "button", "checkbox", "image", "radio", "reset", "submit", "hidden":
		case "file":
			if n.Chosen != "" {
				return n.Chosen
			}
			return "No file chosen"
		case "password":
			return strings.Repeat("•", len16(nodeValue(n)))
		default:
			return forms.Value(n)
		}
	}
	if o.Role == "ComboBoxMenuButton" {
		return o.inside(&axNaming{seen: map[*AXNode]bool{}}, nil)
	}
	return ""
}

// Number is the value of a slider or another control of a range.
func (o *AXNode) Number() (v float64, ranged, ok bool) {
	if !o.ranges() {
		return 0, false, false
	}
	v, ok = o.number()
	return v, true, ok
}

func (o *AXNode) ranges() bool {
	return axRange[o.Role] && (o.Role != "Splitter" || o.focusable() && EditHost(o.Node) == nil)
}

func (o *AXNode) number() (float64, bool) {
	n := o.element()
	if v, err := strconv.ParseFloat(strings.TrimSpace(n.Get("aria-valuenow")), 64); err == nil {
		return v, true
	}
	switch n.Tag {
	case "input":
		if typ := forms.Type(n); typ == "range" || typ == "number" {
			if v, ok := forms.Number(typ, forms.Value(n)); ok {
				f, _ := v.Float64()
				return f, true
			}
		}
		return 0, false
	case "meter", "progress":
		v, err := strconv.ParseFloat(strings.TrimSpace(n.Get("value")), 64)
		if n.Tag == "progress" && err != nil {
			return 0, false
		}
		lo, hi := o.limits()
		return min(max(v, lo), hi), true
	}
	if o.Role == "Slider" || o.Role == "ScrollBar" || o.Role == "Splitter" { // half way
		lo, hi := o.limits()
		return (lo + hi) / 2, true
	}
	return 0, false
}

func (o *AXNode) limits() (lo, hi float64) {
	n := o.element()
	at := func(attr string, or float64) float64 {
		if v, err := strconv.ParseFloat(strings.TrimSpace(n.Get(attr)), 64); err == nil {
			return v
		}
		return or
	}
	switch {
	case n.Tag == "input" && forms.Type(n) == "range":
		lo = at("min", 0)
		return lo, max(lo, at("max", 100))
	case n.Tag == "input" && forms.Type(n) == "number":
		lo, hi = at("min", 0), at("max", 0)
	case n.Tag == "progress":
		if hi = at("max", 1); hi <= 0 {
			hi = 1
		}
		return 0, hi
	case n.Tag == "meter":
		lo = at("min", 0)
		return lo, max(lo, at("max", 1))
	case o.Role == "SpinButton":
	default:
		hi = 100
	}
	return at("aria-valuemin", lo), at("aria-valuemax", hi)
}

// ---- states ----------------------------------------------------------------

var axHasLevel = axNames("Comment ListItem TreeItem")

// States are the properties of o in Chromium's order.
func (o *AXNode) States() (l []AXState) {
	n := o.element()
	add := func(name, typ string, v any) { l = append(l, AXState{Name: name, Type: typ, Value: v}) }
	if n == nil {
		if o.up == nil {
			add("focusable", "booleanOrUndefined", true)
			if (o.tree.focus == nil || o.tree.focus.Tag == "body") && o.tree.p.focusIsHere() {
				add("focused", "booleanOrUndefined", true)
			}
			add("url", "string", o.tree.p.URL)
		}
		if e := o.edits(); e != "" {
			add("editable", "token", e)
		}
		return l
	}
	aria := axAriaOf[o.Role]
	if o.live(n) {
		live, atomic, relevant := o.liveSettings(n)
		add("live", "token", live)
		add("atomic", "boolean", atomic)
		add("relevant", "tokenList", relevant)
	}
	off := o.disabled()
	if off && n.Tag != "fieldset" {
		add("disabled", "boolean", true)
	}
	if v, ok := o.token("aria-invalid"); ok && (v != "spelling" && v != "grammar" || o.Role == "TextField") {
		if v != "false" {
			v = "true"
		}
		add("invalid", "token", v)
	} else if !ok && n.NS == "" && (slices.Contains([]string{"button", "input", "select", "textarea", "output", "fieldset", "object"}, n.Tag) || n.IsField()) {
		add("invalid", "token", strconv.FormatBool(forms.Checked(n) && forms.Flaws(n)&^forms.ValueMissing != 0))
	}
	if o.focusable() && n.Tag != "iframe" || n.Tag == "dialog" && n.NS == "" || n.Tag == "option" && !off {
		add("focusable", "booleanOrUndefined", true)
	}
	if n == o.tree.focus && n.Tag != "body" {
		add("focused", "booleanOrUndefined", true)
	}
	if e := o.edits(); e != "" {
		add("editable", "token", e)
	}
	readonly := (n.Tag == "textarea" || n.Tag == "input" && css2TextType(forms.Type(n))) && n.HasAttr("readonly")
	if on, said := o.whether("aria-readonly"); said && axReadOnly[aria] {
		readonly = readonly || on
	}
	if axSettable[o.Role] && !off && !readonly {
		add("settable", "booleanOrUndefined", true)
	}

	field := isEditableNode(n) && !layout.IsDate(n) || n.Tag == "textarea" || n.Tag == "input" && css2TextType(forms.Type(n))
	if v, ok := o.token("aria-autocomplete"); ok && (field || axTextField[o.Role]) {
		if v != "none" {
			add("autocomplete", "token", v)
		}
	} else if n.Tag == "input" && o.native == "TextFieldWithComboBox" {
		add("autocomplete", "token", "list")
	}
	popup := map[string]string{"ComboBoxSelect": "menu", "ComboBoxGrouping": "listbox", "ComboBoxMenuButton": "listbox", "TextFieldWithComboBox": "listbox"}[o.Role]
	if v, ok := o.token("aria-haspopup"); ok {
		switch popup = v; v {
		case "false":
			popup = ""
		case "menu", "listbox", "tree", "grid", "dialog":
		default:
			popup = "true"
		}
	}
	if popup != "" {
		add("hasPopup", "token", popup)
	}
	if v := o.level(n); v > 0 {
		add("level", "integer", v)
	}
	switch o.Role {
	case "Grid", "ListBox", "TabList", "TreeGrid", "Tree":
		on, said := o.whether("aria-multiselectable")
		add("multiselectable", "boolean", said && on || n.Tag == "select" && n.HasAttr("multiple"))
	}
	turned, may := axTurned[aria]
	if v, ok := o.token("aria-orientation"); ok && (may || aria == "combobox") && (v == "vertical" || v == "horizontal") {
		turned = v
	}
	if turned != "" {
		add("orientation", "token", turned)
	}
	if o.Role == "TextField" {
		on, said := o.whether("aria-multiline")
		add("multiline", "boolean", n.Tag == "textarea" || said && on || !field && n.HasAttr("contenteditable") && !said)
	}
	switch o.Role {
	case "Grid", "GridCell", "TextField", "ColumnHeader", "RowHeader", "TreeGrid":
		add("readonly", "boolean", readonly && !off)
	}
	native := n.NS == "" && (n.Tag == "select" || n.Tag == "textarea" || n.Tag == "input" && !slices.Contains([]string{"hidden", "range", "color", "submit", "image", "reset", "button"}, forms.Type(n)))
	if native || axRequires[aria] && !(o.native == "Cell" && o.aria == "") || o.Role == "RadioButton" {
		on, said := o.whether("aria-required")
		add("required", "boolean", native && n.HasAttr("required") || said && on && (axRequires[aria] || o.Role == "RadioButton"))
	}
	if o.ranges() {
		lo, hi := o.limits()
		add("valuemin", "number", lo)
		add("valuemax", "number", hi)
		text := ""
		if n.Tag == "input" {
			text = forms.Value(n)
		}
		add("valuetext", "string", text)
	}

	if v := o.checked(n); v != "" {
		name := "checked"
		if o.Role == "ToggleButton" {
			name = "pressed"
		}
		add(name, "tristate", v)
	}
	if open, ok := o.expanded(n, aria); ok {
		add("expanded", "booleanOrUndefined", open)
	}
	if on, ok := o.picked(n); ok {
		add("selected", "booleanOrUndefined", on)
	}
	if o.Role == "Dialog" || o.Role == "AlertDialog" {
		on, said := o.whether("aria-modal")
		add("modal", "boolean", said && on || n.State&dom.Modal != 0)
	}

	refs := func(name, attr string, hidden bool) {
		var by []AXRelated
		for _, e := range axRefs(n, attr) {
			if a := o.tree.of[e]; a != nil && (hidden || !a.Ignored) {
				by = append(by, AXRelated{Node: a})
			}
		}
		if len(by) > 0 {
			l = append(l, AXState{Name: name, Type: "idrefList", Value: n.Get(attr), Nodes: by})
		}
	}
	refs("describedby", "aria-describedby", true)
	refs("owns", "aria-owns", false)
	if on, said := o.whether("aria-busy"); said {
		busy := 0 // Chromium gives it as a number
		if on {
			busy = 1
		}
		add("busy", "boolean", busy)
	}
	if u := o.address(n); u != "" {
		add("url", "string", u)
	}
	if v := n.Get("aria-keyshortcuts"); v != "" {
		add("keyshortcuts", "string", v)
	}
	if v := n.Get("aria-roledescription"); strings.TrimSpace(v) != "" {
		add("roledescription", "string", v)
	}
	refs("actions", "aria-actions", false)
	if e := axRefs(n, "aria-activedescendant"); len(e) > 0 {
		if a := o.tree.of[e[0]]; a != nil && !a.Ignored {
			l = append(l, AXState{Name: "activedescendant", Type: "idref", Nodes: []AXRelated{{Node: a}}})
		}
	}
	if n.Tag == "select" && !axDrops(n) {
		if c := n.ChosenOption(); c != nil && o.tree.of[c] != nil {
			l = append(l, AXState{Name: "activedescendant", Type: "idref", Nodes: []AXRelated{{Node: o.tree.of[c]}}})
		}
	}
	refs("errormessage", "aria-errormessage", false)
	refs("controls", "aria-controls", false)
	refs("details", "aria-details", false)
	refs("flowto", "aria-flowto", false)
	return l
}

func (o *AXNode) edits() string {
	n := o.home()
	if strings.HasPrefix(o.Part, "editor") || o.Part == "line" && o.up.Part == "editor text" {
		if n.HasAttr("readonly") || css.Disabled(n) {
			return ""
		}
		return "plaintext"
	}
	if o.Node == nil && o.Part != "line" || n.Type == dom.TypeDocument {
		return ""
	}
	if n.Type == dom.TypeText {
		n = n.Parent
	}
	if n.Tag == "textarea" || n.Tag == "input" && css2TextType(forms.Type(n)) {
		return "plaintext"
	}
	if h := EditHost(n); h != nil {
		if strings.EqualFold(h.Get("contenteditable"), "plaintext-only") {
			return "plaintext"
		}
		return "richtext"
	}
	return ""
}

func (o *AXNode) address(n *dom.Node) string {
	ref, ok := "", false
	switch {
	case (n.Tag == "a" || n.Tag == "area") && n.NS != "math":
		if ref, ok = n.Get("href"), n.HasAttr("href"); !ok && n.NS == "svg" {
			ref, ok = n.Get("xlink:href"), n.HasAttr("xlink:href")
		}
	case o.Role == "Image" && n.Tag == "img", n.Tag == "input" && forms.Type(n) == "image":
		ref, ok = n.Get("src"), n.Get("src") != ""
	}
	if !ok {
		return ""
	}
	u, _ := o.tree.p.Resolve(ref)
	return u
}

func (o *AXNode) level(n *dom.Node) int {
	v, err := strconv.Atoi(strings.TrimSpace(n.Get("aria-level")))
	if o.Role == "Heading" {
		if err == nil && v >= 1 && v <= 9 {
			return v
		}
		if len(n.Tag) == 2 && n.Tag[0] == 'h' && n.NS == "" {
			return int(n.Tag[1] - '0')
		}
		return 2
	}
	if err == nil && v >= 1 {
		return v
	}
	if !axHasLevel[o.Role] {
		return 0
	}
	around := map[string]string{"ListItem": "List", "TreeItem": "Group"}[o.Role]
	level := 1
	if around == "" {
		around = o.Role
	} else if o.Role == "ListItem" {
		level = 0
	}
	for a := o.up; a != nil && !(o.Role == "TreeItem" && a.Role == "Tree"); a = a.up {
		if a.Role == around {
			level++
		}
	}
	return max(level, 1)
}

func (o *AXNode) checked(n *dom.Node) string {
	if !axCheckable[o.Role] {
		return ""
	}
	if n.Tag == "input" {
		if typ := forms.Type(n); typ == "checkbox" || typ == "radio" {
			if n.State&dom.Mixed != 0 && typ == "checkbox" && o.Role != "Switch" {
				return "mixed"
			}
			return strconv.FormatBool(n.HasAttr("checked"))
		}
	}
	attr := "aria-checked"
	if o.Role == "ToggleButton" {
		attr = "aria-pressed"
	}
	v, ok := o.token(attr)
	switch {
	case !ok && (o.Role == "ListBoxOption" || o.Role == "TreeItem"):
		return ""
	case !ok, v == "false":
		return "false"
	case v == "mixed":
		switch o.Role {
		case "CheckBox", "MenuItemCheckBox", "ListBoxOption", "ToggleButton", "TreeItem":
			return "mixed"
		}
		return "false"
	}
	return "true"
}

func (o *AXNode) expanded(n *dom.Node, aria string) (open, ok bool) {
	summary := strings.HasPrefix(o.Role, "DisclosureTriangle")
	if !axExpands[aria] && o.Role != "ListItem" && !summary {
		return false, false
	}
	switch {
	case o.Role == "ComboBoxSelect":
		return o.tree.p.menu != nil && o.tree.p.menu.sel == n, true
	case n.Tag == "summary" && o.details() != nil:
		return o.details().HasAttr("open"), true
	}
	if on, said := o.whether("aria-expanded"); said {
		return on, true
	}
	if id := n.Get("popovertarget"); id != "" && (n.Tag == "button" || n.Tag == "input") {
		if e := n.Root().ByID(id); e != nil && e.HasAttr("popover") && !e.Contains(n) {
			return e.State&dom.Popped != 0, true
		}
	}
	return false, false
}

func (o *AXNode) picked(n *dom.Node) (on, ok bool) {
	switch o.Role {
	case "GridCell", "ListBoxOption", "MenuListOption", "Tab", "TreeItem":
	case "Cell", "ColumnHeader", "RowHeader", "Row":
		if in := o.above(func(a *AXNode) bool { return !a.Ignored && axTable[a.Role] }); in == nil || in.Role != "Grid" && in.Role != "TreeGrid" {
			return false, false
		}
	default:
		return false, false
	}
	if on, said := o.whether("aria-selected"); said {
		return on, true
	}
	if !axPicked[o.Role] {
		return false, false
	}
	if n.Tag == "option" {
		return n.HasAttr("selected"), !o.disabled()
	}
	if n == o.tree.focus {
		return true, true
	}
	in := o.above(func(a *AXNode) bool {
		return a.Role == "ListBox" || a.Role == "TabList" || a.Role == "Tree" || a.Role == "TreeGrid"
	})
	if in == nil {
		return false, true
	}
	if many, said := in.whether("aria-multiselectable"); said && many {
		return false, false
	}
	said := false
	in.Node.Walk(func(c *dom.Node) { said = said || c.HasAttr("aria-selected") || c.HasAttr("aria-checked") })
	return false, !said
}

var axLive = map[string]string{"alert": "assertive", "log": "polite", "status": "polite", "timer": "off", "marquee": "off"}

func (o *AXNode) live(n *dom.Node) bool {
	v, _, _ := o.liveSettings(n)
	return v != "" && v != "off"
}

func (o *AXNode) liveSettings(n *dom.Node) (live string, atomic bool, relevant string) {
	aria := axAriaOf[o.Role]
	live, ok := o.token("aria-live")
	if !ok {
		live = axLive[aria]
	}
	atomic = aria == "alert" || aria == "status"
	if on, said := o.whether("aria-atomic"); said {
		atomic = on
	}
	if relevant = n.Get("aria-relevant"); relevant == "" {
		relevant = "additions text"
	}
	return live, atomic, relevant
}
