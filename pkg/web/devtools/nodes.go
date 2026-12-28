package devtools

import (
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
	"weak"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// Nodes is what the client knows of the document: the nodes it was told of and
// their ids. DOM fills it, and other domains name nodes by it, as those of
// Chromium do with their InspectorDOMAgent. It is for the functions of parts.
//
// A node has two ids. Its nodeId is there once the client was sent the node, and
// is forgotten when the node leaves the document or the client asks for the
// document again. Its backendNodeId it has for good.
type Nodes struct {
	s     *Session
	on    bool
	white bool // text of only white space counts

	last    int
	byID    map[int]*bound
	doc     map[*dom.Node]*bound
	loose   []map[*dom.Node]*bound      // the trees that are not in the document
	listed  []map[*dom.Node]*bound      // those of loose that only getDetachedDomNodes has made
	pages   map[*dom.Node]*content.Page // by their documents
	parts   map[partOf]*dom.Node
	insides map[*dom.Node]*dom.Node // what the browser's own controls have in them (shadowOf)
	players map[*dom.Node]*player   // what videos and sounds showed last

	past    history     // what the client has changed
	held    []*dom.Node // popovers that are open for the client
	over    []*dom.Node // the top layer that it was told of
	steps   int         // of the command that runs
	editing bool
	moved   *dom.Node // by the step that was just done: it is that one that is told to have moved

	inserts       bool               // childNodeInserted is being written
	waits, inside bool               // Follow is to run, or runs
	leaving       map[*dom.Node]bool // is about to be taken away, as the client has been told
	filled        []*bound           // slots that have other nodes in them since this Follow
	restyled      []int              // whose style attributes have changed in this Follow

	painted struct { // paintedIn of a page, as long as its styles are the same
		p  *content.Page
		at int
		l  []*dom.Node
	}

	lastBackend int
	backend     map[weak.Pointer[dom.Node]]int
	byBackend   map[int]weak.Pointer[dom.Node]
	// OnAttributes are told of an element that the client knows whose attributes have
	// changed: CSS tells of its style attribute then.
	OnAttributes []func(*dom.Node)
	// OnRan are called when a script that the client had run has ended, before it hears so.
	OnRan []func()
}

// adopted are the styleSheetIds of the sheets that scripts gave to root.
func (t *Nodes) adopted(root *dom.Node) []string {
	l := []string{}
	if p := t.Page(root); p != nil {
		for _, nr := range p.Adopted(root) {
			l = append(l, sheetID(nr))
		}
	}
	return l
}

// partOf is a pseudo-element, tag (::before), of an element.
type partOf struct {
	host *dom.Node
	tag  string
}

// bound is a node that the client knows, and what it knows of it.
type bound struct {
	id                     int
	n                      *dom.Node
	in                     map[*dom.Node]*bound // the tree it is in
	asked                  bool                 // it has the children too
	count                  int                  // or how many there are
	kids                   []*bound
	shadow, frame, content *bound   // its shadow tree, the document that it shows, what a template has
	parts                  []*bound // its pseudo-elements

	// What it was told of.
	attrs  []string
	text   string
	slots  []backendNode
	sheets []string // that scripts gave to this document or shadow root
	moves  bool     // it can be scrolled
	starts bool     // it appeared with rules of @starting-style
	apart  bool     // it shows a page of another site
}

// Nodes is what the client of s knows of the document.
func (s *Session) Nodes() *Nodes {
	if s.nodes == nil {
		s.nodes = &Nodes{s: s, parts: map[partOf]*dom.Node{}, insides: map[*dom.Node]*dom.Node{}, players: map[*dom.Node]*player{}, backend: map[weak.Pointer[dom.Node]]int{}, byBackend: map[int]weak.Pointer[dom.Node]{}}
		s.nodes.forget()
	}
	return s.nodes
}

// forget drops all that the client knows.
func (t *Nodes) forget() {
	t.byID, t.doc, t.loose, t.listed = map[int]*bound{}, map[*dom.Node]*bound{}, nil, nil
	t.pages = map[*dom.Node]*content.Page{}
	maps.DeleteFunc(t.parts, func(k partOf, _ *dom.Node) bool { return t.Page(k.host) == nil })
	maps.DeleteFunc(t.insides, func(k, _ *dom.Node) bool { return t.Page(k) == nil })
	maps.DeleteFunc(t.players, func(k *dom.Node, _ *player) bool { return t.Page(k) == nil })
	for n, id := range t.backend {
		if n.Value() == nil {
			delete(t.backend, n)
			delete(t.byBackend, id)
		}
	}
}

// Node is the node with a nodeId, or nil.
func (t *Nodes) Node(id int) *dom.Node {
	if b := t.byID[id]; b != nil {
		return b.n
	}
	return nil
}

// Known is the nodeId of n in the document, 0 if the client doesn't know it.
func (t *Nodes) Known(n *dom.Node) int {
	if b := t.doc[n]; b != nil {
		return b.id
	}
	return 0
}

// Backend is the backendNodeId of n.
func (t *Nodes) Backend(n *dom.Node) int {
	if n == nil {
		return 0
	}
	w := weak.Make(n)
	id := t.backend[w]
	if id == 0 {
		t.lastBackend++
		id = t.lastBackend
		t.backend[w], t.byBackend[id] = id, w
	}
	return id
}

// OfBackend is the node with a backendNodeId, or nil.
func (t *Nodes) OfBackend(id int) *dom.Node {
	if w, ok := t.byBackend[id]; ok {
		return w.Value()
	}
	return nil
}

// NodeRef is how a command names a node. It is to be embedded in the command's parameters.
type NodeRef struct {
	NodeID        *int    `json:"nodeId"`
	BackendNodeID *int    `json:"backendNodeId"`
	ObjectID      *string `json:"objectId"`
}

var errNoNode = errors.New("Could not find node with given id")

// Find is the node that r names. The errors are Chromium's.
func (t *Nodes) Find(r NodeRef) (*dom.Node, error) {
	switch {
	case r.NodeID != nil:
		if n := t.Node(*r.NodeID); n != nil {
			return n, nil
		}
		return nil, errNoNode
	case r.BackendNodeID != nil:
		if n := t.OfBackend(*r.BackendNodeID); n != nil {
			return n, nil
		}
		return nil, errors.New("No node found for given backend id")
	case r.ObjectID != nil:
		return t.s.ObjectNode(*r.ObjectID)
	}
	return nil, errors.New("Either nodeId, backendNodeId or objectId must be specified")
}

// Element is the element with a nodeId.
func (t *Nodes) Element(id int) (*dom.Node, error) {
	n := t.Node(id)
	switch {
	case n == nil:
		return nil, errNoNode
	case n.Type != dom.TypeElement:
		return nil, errors.New("Node is not an Element")
	}
	return n, nil
}

// Page is the page that n is in the document of: that of the tab or of a frame. It
// is nil for a node that is in none.
func (t *Nodes) Page(n *dom.Node) *content.Page {
	doc := n.Document()
	if doc == nil || t.s.page == nil {
		return nil
	}
	if p := t.pages[doc]; p != nil && p.Doc == doc {
		return p
	}
	clear(t.pages)
	var add func(p *content.Page)
	add = func(p *content.Page) {
		t.pages[p.Doc] = p
		p.Frames(func(_ *dom.Node, sub *content.Page) { add(sub) })
	}
	add(t.s.page)
	return t.pages[doc]
}

// frameDoc is the document that the element n shows, if it is a frame. One of another site
// isn't in this tree: its own session has it.
func (t *Nodes) frameDoc(n *dom.Node) *dom.Node {
	if p := t.Page(n); p != nil && !p.FrameApart(n) {
		if sub := p.FramePage(n); sub != nil {
			return sub.Doc
		}
	}
	return nil
}

// apart reports whether the element n shows a page of another site.
func (t *Nodes) apart(n *dom.Node) bool {
	p := t.Page(n)
	return p != nil && p.FrameApart(n)
}

// owner is the element that shows the document doc in a frame, or nil.
func (t *Nodes) owner(doc *dom.Node) (at *dom.Node) {
	p := t.Page(doc)
	if p == nil {
		return nil
	}
	for _, out := range t.pages {
		out.Frames(func(n *dom.Node, sub *content.Page) {
			if sub == p {
				at = n
			}
		})
	}
	return at
}

// FrameIDOf names the frame that shows the document doc.
func (t *Nodes) FrameIDOf(doc *dom.Node) string {
	if at := t.owner(doc); at != nil {
		return t.FrameIn(at)
	}
	return t.s.FrameID()
}

// FrameIn names the frame that the element at shows, "" if it has none.
func (t *Nodes) FrameIn(at *dom.Node) string {
	if p := t.Page(at); p != nil {
		return p.FrameIn(at)
	}
	return ""
}

// frameAt is the element in p, which may be nil, or in a frame of it that shows the
// frame with an id, or nil.
func frameAt(p *content.Page, id string) (at *dom.Node) {
	if p == nil {
		return nil
	}
	p.Frames(func(n *dom.Node, sub *content.Page) {
		if at != nil {
			return
		}
		if at = n; p.FrameIn(n) != id {
			at = frameAt(sub, id)
		}
	})
	return at
}

// up is what n is in for the client.
func (t *Nodes) up(n *dom.Node) *dom.Node {
	if n.Type == dom.TypeDocument {
		return t.owner(n)
	}
	return n.Up()
}

// Push is the nodeId of n. If the client doesn't know n, it is sent what is around n
// first. It is 0 before the client has asked for the document.
func (t *Nodes) Push(n *dom.Node) int {
	if t.s.page == nil || n == nil {
		return 0
	}
	if id := t.push(n, t.doc); id != 0 {
		return id
	}
	if t.Known(t.s.page.Doc) == 0 {
		return 0
	}
	top := n
	for up := t.up(top); up != nil; up = t.up(top) {
		top = up
	}
	for _, m := range t.loose { // it may know that tree already
		if id := t.push(n, m); id != 0 {
			return id
		}
	}
	m := map[*dom.Node]*bound{}
	t.loose = append(t.loose, m)
	t.s.Event("DOM.setChildNodes", map[string]any{"parentId": 0, "nodes": []*node{t.build(top, 0, false, m, nil)}})
	return t.push(n, m)
}

func (t *Nodes) push(n *dom.Node, m map[*dom.Node]*bound) int {
	var path []*dom.Node
	for at := n; m[at] == nil; at = t.up(at) {
		if at == nil {
			return 0
		}
		path = append(path, at)
	}
	for i := len(path) - 1; i >= 0; i-- {
		if b := m[t.up(path[i])]; b != nil {
			t.children(b, 1, false)
		}
	}
	if b := m[n]; b != nil {
		return b.id
	}
	return 0
}

// children sends the client those of b, that many levels of them.
func (t *Nodes) children(b *bound, depth int, pierce bool) {
	if !holds(b.n) {
		return
	}
	if !b.asked {
		t.s.Event("DOM.setChildNodes", map[string]any{"parentId": b.id, "nodes": t.kids(b, b.n, depth, pierce, b.in, nil)})
		return
	}
	if depth > 1 {
		for _, k := range b.kids {
			t.children(k, depth-1, pierce)
		}
	}
}

// bind gives n an id in the tree m.
func (t *Nodes) bind(n *dom.Node, m map[*dom.Node]*bound) *bound {
	b := m[n]
	if b == nil {
		t.last++
		b = &bound{id: t.last, n: n, in: m}
		m[n], t.byID[b.id] = b, b
	}
	return b
}

// unbind forgets b and all that is in it. b may be nil.
func (t *Nodes) unbind(b *bound) {
	if b == nil || t.byID[b.id] != b {
		return
	}
	delete(t.byID, b.id)
	delete(b.in, b.n)
	for _, l := range [][]*bound{{b.shadow, b.frame, b.content}, b.parts, b.kids} {
		for _, k := range l {
			t.unbind(k)
		}
	}
}

// node is DOM.Node.
type node struct {
	NodeID        int            `json:"nodeId"`
	ParentID      *int           `json:"parentId,omitempty"`
	BackendNodeID int            `json:"backendNodeId"`
	NodeType      int            `json:"nodeType"`
	NodeName      string         `json:"nodeName"`
	LocalName     string         `json:"localName"`
	NodeValue     string         `json:"nodeValue"`
	ChildCount    *int           `json:"childNodeCount,omitempty"`
	Children      *[]*node       `json:"children,omitempty"`
	Attributes    *[]string      `json:"attributes,omitempty"`
	DocumentURL   *string        `json:"documentURL,omitempty"`
	BaseURL       *string        `json:"baseURL,omitempty"`
	PublicID      *string        `json:"publicId,omitempty"`
	SystemID      *string        `json:"systemId,omitempty"`
	XMLVersion    *string        `json:"xmlVersion,omitempty"`
	PseudoType    string         `json:"pseudoType,omitempty"`
	ShadowType    string         `json:"shadowRootType,omitempty"`
	FrameID       string         `json:"frameId,omitempty"`
	Content       *node          `json:"contentDocument,omitempty"`
	Shadows       []*node        `json:"shadowRoots,omitempty"`
	Template      *node          `json:"templateContent,omitempty"`
	Pseudos       []*node        `json:"pseudoElements,omitempty"`
	Distributed   *[]backendNode `json:"distributedNodes,omitempty"`
	SVG           bool           `json:"isSVG,omitempty"`
	Compat        string         `json:"compatibilityMode,omitempty"`
	Slot          *backendNode   `json:"assignedSlot,omitempty"`
	Scrolls       bool           `json:"isScrollable,omitempty"`
	Starts        bool           `json:"affectedByStartingStyles,omitempty"`
	Sheets        *[]string      `json:"adoptedStyleSheets,omitempty"`
}

// backendNode is DOM.BackendNode.
type backendNode struct {
	NodeType      int    `json:"nodeType"`
	NodeName      string `json:"nodeName"`
	BackendNodeID int    `json:"backendNodeId"`
}

func (t *Nodes) short(n *dom.Node) backendNode {
	return backendNode{nodeType(n), n.NodeName(), t.Backend(n)}
}

func nodeType(n *dom.Node) int {
	switch n.Type {
	case dom.TypeElement:
		return 1
	case dom.TypeText:
		if n.Tag == dom.CDATA {
			return 4
		}
		return 3
	case dom.TypeComment:
		if n.Tag != "" {
			return 7
		}
		return 8
	case dom.TypeDocument:
		return 9
	case dom.TypeDoctype:
		return 10
	}
	return 11
}

// holds reports whether n can have children.
func holds(n *dom.Node) bool {
	return n.Type == dom.TypeElement || n.Type == dom.TypeDocument || n.Type == dom.TypeFragment
}

// blank reports whether n is text that the client isn't told of.
func (t *Nodes) blank(n *dom.Node) bool {
	if t.white || n.Type != dom.TypeText {
		return false
	}
	for _, r := range n.Text {
		switch {
		case r == ' ' || r >= '\t' && r <= '\r':
		case r == 0x1680 || r >= 0x2000 && r <= 0x200a || r == 0x2028 || r == 0x205f || r == 0x3000: // WS of Unicode's directions
		default:
			return false
		}
	}
	return true
}

// inner are the children of n that the client is told of.
func (t *Nodes) inner(n *dom.Node) []*dom.Node {
	l := make([]*dom.Node, 0, len(n.Children))
	for _, c := range n.Children {
		if !t.blank(c) {
			l = append(l, c)
		}
	}
	return l
}

const mostText = 10000 // UTF-16 units

func shortText(s string) string {
	if len(s) <= mostText {
		return s
	}
	if u := utf16.Encode([]rune(s)); len(u) > mostText {
		return string(utf16.Decode(u[:mostText])) + "…"
	}
	return s
}

func attributes(n *dom.Node) []string {
	l := make([]string, 0, 2*len(n.Attr))
	for _, k := range n.MarkedNames() { // what a field holds is no attribute
		v, _ := n.Marked(k)
		l = append(l, k, v)
	}
	return l
}

func shadowType(n *dom.Node) string {
	if n.Attr["mode"] == uaMode {
		return uaMode
	}
	if n.Attr["mode"] == "closed" || n.Attr["is"] == "closed" {
		return "closed"
	}
	return "open"
}

// build describes n and depth levels of what is in it. The nodes are bound to m; if
// that is nil they get no new ids. If flat isn't nil, children go there.
func (t *Nodes) build(n *dom.Node, depth int, pierce bool, m map[*dom.Node]*bound, flat *[]*node) *node {
	v := &node{NodeID: t.Known(n), BackendNodeID: t.Backend(n), NodeType: nodeType(n), NodeName: n.NodeName()}
	var b *bound
	if m != nil {
		b = t.bind(n, m)
		v.NodeID = b.id
	}
	inside := 0
	if pierce {
		inside = depth
	}
	if b == nil {
		b = &bound{} // nobody's
	}
	also := func(to **bound, c *dom.Node, depth int) *node {
		sub := t.build(c, depth, pierce, m, flat)
		*to = m[c]
		return sub
	}
	push := false // the children come with it
	switch n.Type {
	case dom.TypeText, dom.TypeComment:
		v.NodeValue, b.text = shortText(n.Text), n.Text
	case dom.TypeElement:
		v.LocalName, v.SVG = n.Tag, n.NS == "svg"
		b.attrs = attributes(n)
		v.Attributes = &b.attrs
		b.starts = t.starts(n)
		v.Starts = b.starts
		if tag := pseudoType[n.Tag]; tag != "" {
			v.PseudoType = tag
			break
		}
		if doc := t.frameDoc(n); doc != nil {
			v.FrameID, v.Content = t.FrameIn(n), also(&b.frame, doc, inside)
		} else if b.apart = t.apart(n); b.apart {
			v.FrameID = t.FrameIn(n)
		}
		if n.Parent != nil && n.Parent.Type == dom.TypeDocument && t.Page(n) != nil {
			v.FrameID = t.FrameIDOf(n.Parent)
		}
		if root := t.shadowOf(n); root != nil {
			v.Shadows, push = []*node{also(&b.shadow, root, inside)}, true
		}
		push = push || n.NS == "" && n.Tag == "link"
		if n.NS == "" && n.Tag == "template" && n.Content != nil {
			v.Template, push = also(&b.content, n.Content, 0), true
		}
		if n.IsXML() {
			v.XMLVersion = ptr("1.0")
		}
		if slot := t.slotOf(n); slot != nil && !t.inside { // else the slot is told of it
			v.Slot = ptr(t.short(slot))
		}
		b.parts = nil
		for _, part := range t.pseudos(n) {
			var is *bound
			v.Pseudos, push = append(v.Pseudos, also(&is, part, 0)), true
			b.parts = append(b.parts, is)
		}
		if n.NS == "" && n.Tag == "slot" && n.Root().ShadowHost != nil {
			if b.slots = t.distributed(n); t.inserts {
				b.slots = []backendNode{} // what is in it is told of after that
			}
			v.Distributed, push = &b.slots, true
		}
	case dom.TypeDocument:
		v.DocumentURL, v.BaseURL, v.XMLVersion, v.Compat = ptr(""), ptr(""), ptr(""), "NoQuirksMode"
		if p := t.Page(n); p != nil {
			*v.DocumentURL, *v.BaseURL = p.Address(), p.BaseURL()
		}
		switch {
		case n.IsXML():
			*v.XMLVersion = "1.0"
		case n.Quirks():
			v.Compat = "QuirksMode"
		case n.LineQuirks():
			v.Compat = "LimitedQuirksMode"
		}
	case dom.TypeDoctype:
		v.PublicID, v.SystemID = ptr(n.Attr["public"]), ptr(n.Attr["system"])
	case dom.TypeFragment:
		if n.ShadowHost != nil {
			v.ShadowType = shadowType(n)
		}
	}
	if n.Type == dom.TypeDocument || n.ShadowHost != nil {
		if b.sheets = t.adopted(n); len(b.sheets) > 0 {
			v.Sheets = &b.sheets
		}
	}
	if holds(n) {
		count := len(t.inner(n))
		v.ChildCount = &count
		b.count = count
		if m != nil && push && depth == 0 {
			depth = 1
		}
		if l := t.kids(b, n, depth, pierce, m, flat); len(l) > 0 || depth > 0 {
			v.Children = &l
		}
		if p := t.Page(n); p != nil {
			b.moves = p.Scrolls(n)
			v.Scrolls = b.moves
		}
	}
	return v
}

func ptr[T any](v T) *T { return &v }

// kids describes the children of n. If m isn't nil, n is b in that tree.
func (t *Nodes) kids(b *bound, n *dom.Node, depth int, pierce bool, m map[*dom.Node]*bound, flat *[]*node) []*node {
	l := []*node{}
	in := t.inner(n)
	if depth == 0 {
		// The only child comes along if it is text.
		if m == nil || len(n.Children) != 1 || n.Children[0].Type != dom.TypeText {
			return l
		}
		in, depth = n.Children, 1
	}
	b.asked, b.kids = m != nil, nil
	for _, c := range in {
		v := t.build(c, depth-1, pierce, m, flat)
		v.ParentID = ptr(b.id)
		if m != nil {
			b.kids = append(b.kids, m[c])
		}
		if flat != nil {
			*flat = append(*flat, v)
		} else {
			l = append(l, v)
		}
	}
	return l
}

func (t *Nodes) distributed(slot *dom.Node) []backendNode {
	l := []backendNode{}
	for _, n := range t.inSlot(slot) {
		if !t.blank(n) {
			l = append(l, t.short(n))
		}
	}
	return l
}

// starts reports whether n appeared with rules of @starting-style.
func (t *Nodes) starts(n *dom.Node) bool {
	part := ""
	if of, tag := PseudoOf(n); of != nil {
		n, part = of, strings.TrimPrefix(tag, "::")
	}
	p := t.Page(n)
	return p != nil && p.StartsFor(n, part)
}

// pseudoType is the protocol's name of each pseudo-element.
var pseudoType = map[string]string{"::before": "before", "::after": "after", "::marker": "marker", "::backdrop": "backdrop"}

// pseudos are nodes that stand for the pseudo-elements of n. They are the same as
// long as the client knows them.
func (t *Nodes) pseudos(n *dom.Node) []*dom.Node {
	p := t.Page(n)
	if p == nil {
		return nil
	}
	var l []*dom.Node
	tags := p.Parts(n)
	if host := inUA(n); host != nil {
		if tags = nil; n.Tag == "summary" && firstOf(host, "summary") == nil || n.Get("id") == "picker" && n.HasAttr("aria-hidden") {
			tags = []string{"::marker"}
		}
	}
	for tag := range pseudoType {
		if !slices.Contains(tags, tag) {
			delete(t.parts, partOf{n, tag})
		}
	}
	for _, tag := range tags {
		if n.Parent != nil && n.Parent.ShadowRoot != nil && n.AssignedSlot() == nil {
			continue // it isn't shown
		}
		key := partOf{n, tag}
		if t.parts[key] == nil {
			t.parts[key] = &dom.Node{Type: dom.TypeElement, Tag: tag, Parent: n, Owner: n.Owner}
		}
		l = append(l, t.parts[key])
	}
	return l
}

// PseudoOf is the element whose pseudo-element n stands for, and which one that is,
// such as "::before"; nil if n is no pseudo-element.
func PseudoOf(n *dom.Node) (of *dom.Node, tag string) {
	if n != nil && n.Type == dom.TypeElement && pseudoType[n.Tag] != "" {
		return n.Parent, n.Tag
	}
	return nil, ""
}

// whole is the depth of an entire tree.
const whole = math.MaxInt

// seenAt is the element or the pseudo-element at a point of the document of p, also one that
// lets the mouse through if through is set.
func (t *Nodes) seenAt(p *content.Page, x, y float64, through bool) *dom.Node {
	n, part := p.SeenAt(x, y, through)
	if part != "" {
		for _, s := range t.pseudos(n) {
			if s.Tag == part {
				return s
			}
		}
	}
	for n != nil && n.Type == dom.TypeText {
		n = n.Up()
	}
	return n
}
