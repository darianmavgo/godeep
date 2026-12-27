// Package dom is a small document tree built from golang.org/x/net/html,
// the HTML parser Blink-shaped code in this repo stands in for.
package dom

import (
	"io"
	"slices"
	"strings"

	"godeep/pkg/web/html"
	"golang.org/x/net/html/atom"
)

// Type discriminates nodes.
type Type int

const (
	TypeDocument Type = iota
	TypeElement
	TypeText
	TypeComment // with a Tag it is a processing instruction
	TypeDoctype
	TypeFragment
)

// CDATA is the Tag of a TypeText node that is a CDATA section of XML. A
// TypeComment node with a Tag is a processing instruction with that target.
const CDATA = "#cdata-section"

// Node is an element, character data, a doctype, a fragment, or the document.
type Node struct {
	Type Type
	// Tag is the element's local name, or the doctype's name.
	Tag string
	// NS is "" for HTML elements, else "svg", "math", or a namespace URI.
	NS   string
	Attr map[string]string
	// Text is the data of text and comment nodes.
	Text     string
	Parent   *Node
	Children []*Node
	// Content holds a <template>'s children, which are not in the tree. A
	// document keeps the owner of such nodes here.
	Content *Node
	// ShadowRoot holds an element's attached ShadowRoot fragment, if any.
	ShadowRoot *Node
	// ShadowHost points from a ShadowRoot fragment back to its host element.
	ShadowHost *Node
	// Owner is the document that created or adopted the node.
	Owner *Node

	// StyleMarks are the changes package css has not looked at yet, and
	// StyleRec is what it keeps about the node.
	StyleMarks StyleMark
	StyleRec   any
	// State is what the person does with the element.
	State State
	// Media is how a video or sound plays, for its controls; nil before it does.
	Media *Media
	// Top is the place of the element in the top layer, over all that isn't in
	// it; 0 is out of it.
	Top int32
	// Line and Col are where the start tag of a script, or of another element that a
	// policy may be against, ends in its document, from 0. One that did not come
	// with the document has 0 too.
	Line, Col int32
	// Opener is what showed the popover, and Scrolled how far down the page of
	// a document is: both matter for what is placed by an anchor.
	Opener   *Node
	Scrolled float64
	// Density is how many pixels of an img's file make a CSS pixel; 0 is one.
	Density float32
	// Spent is that a script won't run any more: it came by innerHTML or the
	// like, or is a copy of one that did.
	Spent bool
	// EditContext is that a script has given it one: what is typed goes there.
	EditContext bool
	// UprightBar and LevelBar are that it has a scroll bar as wide as the page
	// says, now that it overflows (layout/bars.go).
	UprightBar, LevelBar bool
	// Suggested is what a field shows filled in although it isn't yet: neither
	// scripts nor what the form sends have it (content/logins.go).
	Suggested string
	// Date is what the person has typed into the parts of a date or time field.
	Date *DateEdit
	// Manual is set in a shadow tree whose slots a script fills, in such a slot
	// and in what it has put there.
	Manual *Manual
	// Chosen is what a file field says that it holds, "" for nothing.
	Chosen string
	// Made is what a layout keeps with a node that it made up, such as ::before. Those of
	// the document have none.
	Made any
	// Is is the name of the custom element that this built-in one is meant to
	// be; nil if its is attribute says so, which counts until a script changes it.
	Is *string
	// Own is what a custom element has said of itself by its ElementInternals;
	// nil for nothing.
	Own *Own
	// Mode is of a document.
	Mode html.Mode
	// NoScripts is set for a document that runs no scripts: <noscript> has
	// elements there.
	NoScripts bool
	// Script is what package js keeps about the node.
	Script any

	// InForm is the form that the parser was in when it met this field, if that
	// isn't one around it.
	InForm *Node

	settled     bool // a select whose options are chosen by its rules
	ruled       bool // an option that is only chosen, or not, by those
	strayFields bool // a document in which nodes have InForm

	attrOrder []string
	attrNS    map[string]string  // namespaces that the names in Attr don't tell
	marked    map[string]*string // what SetLive has replaced; nil for no attribute
}

// Own is what a custom element says of itself.
type Own struct {
	Field   bool     // it takes part in forms
	States  []string // its states for :state()
	Flaws   uint16   // a set of package forms: what is wrong with it
	Message string   // and what the person is told of that
	Forced  []string // the states that the developer tools have it in
	Place   int      // one more than the place that the developer tools have it at (PlaceAt)
	Starts  []string // what the developer tools have @starting-style for: it (""), or its "before"
}

// Force has selectors take n to be in these states, as "hover", whatever it does.
func (n *Node) Force(states []string) {
	if n.Own == nil {
		if states == nil {
			return
		}
		n.Own = &Own{}
	}
	n.Own.Forced = states
}

// Forced are the states that Force gave n.
func (n *Node) Forced() []string {
	if n.Own == nil {
		return nil
	}
	return n.Own.Forced
}

// PlaceAt has n, which goes by an anchor, at the place i of those that it may try, 1 for
// the first after its own (0), or with -1 at the one that has room.
func (n *Node) PlaceAt(i int) {
	if n.Own == nil {
		n.Own = &Own{}
	}
	n.Own.Place = i + 1
}

// PlacedAt is what PlaceAt said, or -1.
func (n *Node) PlacedAt() int {
	if n.Own == nil {
		return -1
	}
	return n.Own.Place - 1
}

// StartIn has @starting-style count for n ("") and its pseudo-elements, or only for
// those named, whether they appear or not.
func (n *Node) StartIn(parts []string) {
	if n.Own == nil {
		n.Own = &Own{}
	}
	n.Own.Starts = parts
}

// StartsIn reports whether StartIn is for a pseudo-element of n, or for n itself ("").
func (n *Node) StartsIn(part string) bool {
	return n.Own != nil && n.Own.Starts != nil && (slices.Contains(n.Own.Starts, "") || slices.Contains(n.Own.Starts, part))
}

// IsField reports whether n is a custom element that takes part in forms.
func (n *Node) IsField() bool { return n.Own != nil && n.Own.Field }

// IsPicture reports whether n shows the picture its src names: an img, or an
// input that is a button with one.
func (n *Node) IsPicture() bool {
	return n.Tag == "img" || n.Tag == "input" && n.NS == "" && strings.EqualFold(n.Get("type"), "image")
}

// OfOwn is n.Own, made if there is none.
func (n *Node) OfOwn() *Own {
	if n.Own == nil {
		n.Own = &Own{}
	}
	return n.Own
}

// DateEdit is the parts of a date or time field, -1 for those left empty, and
// which of them the keys go to.
type DateEdit struct {
	Parts []int
	At    int
	Typed string // what was typed into that part since it was reached
}

// Media is what the controls of a video or sound show. A new one is made for
// each change.
type Media struct {
	Playing, Muted bool
	At, Length     float64 // seconds; Length is 0 if it isn't known
	Loaded         float64 // until when it is there, from At on; 0 if it isn't there
	Cues           []Cue   // the subtitles that show now
	Sound          bool    // there is sound in it
	Volume         float64 // from 0 to 1; 0 if muted
	Slider         bool    // the slider for that is open
	Hot            string  // the part of the controls that the mouse is over
	Away           bool    // the controls are gone until the mouse moves
}

// Cue is a subtitle over a video, its settings worked out as WebVTT says.
type Cue struct {
	Text []CueRun
	// Snap has Line count lines, from the bottom if it is negative; else it is
	// in percent, as the others are.
	Snap        bool
	Line        float64
	Left, Width float64
	Align       float64 // 0 for text at the left, 0.5 in the middle, 1 at the right
}

// CueRun is text of one kind.
type CueRun struct {
	Text                    string
	Bold, Italic, Underline bool
}

// State is a set of what selectors like :hover ask about.
type State uint32

const (
	Hover State = 1 << iota
	Active
	Focus
	FocusVisible
	FocusWithin
	Mixed      // a check box that is neither on nor off
	Broken     // an img whose picture could not be had
	Modal      // a dialog over the page, the rest of which it blocks
	Popped     // a popover that shows
	Defined    // a custom element that has its class
	Target     // what the fragment of the page's address means
	Valid      // a field that has what its page asks for, or a form of such; package forms sets this and the next
	Invalid    // one that hasn't
	Custom     // a field that a script calls wrong
	Typed      // a field whose text the person has changed last
	Touched    // a field that the person has been done with once
	Full       // what a page shows on the full screen
	Plays      // a video or sound that isn't paused
	Seeks      // one that goes to another place
	Buffers    // one that waits for more of its file
	Mutes      // one that a script muted, whatever its muted attribute says
	Loud       // one that a script made heard, in the same way
	Autofilled // a field that a saved password has filled in, or shows so
	Floats     // a video that is in a small window of its own

	WithControls // a video whose controls the person wants to see
	NoControls   // one whose controls the person wants hidden

	Named // a custom element with states of its own, for :state()
)

// IsValue is the name that n got with is="", or from a script when it was
// made, or "".
func (n *Node) IsValue() string {
	if n.Is != nil {
		return *n.Is
	}
	return n.Attr["is"]
}

// NoIs is the Is of an element that was made without one.
var NoIs = new(string)

// HasIs reports whether n is meant to be a custom element that extends a
// built-in one, even one with no name.
func (n *Node) HasIs() bool {
	if n.Is == nil {
		return n.HasAttr("is")
	}
	return n.Is != NoIs
}

// FixIs is called before the is attribute of n changes, which comes too late.
func (n *Node) FixIs() {
	if n.Is != nil {
		return
	}
	n.Is = NoIs
	if v, ok := n.Attr["is"]; ok {
		n.Is = &v
	}
}

// CustomName reports whether an element with this tag may be a custom one.
func CustomName(tag string) bool {
	if strings.IndexByte(tag, '-') < 1 || tag[0] < 'a' || tag[0] > 'z' {
		return false
	}
	switch tag {
	case "annotation-xml", "color-profile", "font-face", "font-face-src", "font-face-uri", "font-face-format", "font-face-name", "missing-glyph":
		return false
	}
	return true
}

// StyleMark is a set of changes to a node since its style was last computed.
type StyleMark uint8

const (
	StyleAttr  StyleMark = 1 << iota // an attribute changed
	StyleKids                        // a child was added or removed
	StyleNew                         // the node was inserted
	StyleBelow                       // a descendant has a mark
)

// MarkStyle adds marks to n and tells its ancestors.
func (n *Node) MarkStyle(m StyleMark) {
	n.StyleMarks |= m
	for {
		up := n.Parent
		if up == nil {
			up = n.ShadowHost
		}
		if up == nil || up.StyleMarks&StyleBelow != 0 {
			return
		}
		up.StyleMarks |= StyleBelow
		n = up
	}
}

// Quirks reports whether the document that n is in is in quirks mode.
func (n *Node) Quirks() bool { return n.mode() == html.ModeQuirks }

// IDName and ClassNames are the attributes id and class as selectors compare them: in
// quirks mode, small and capital letters are the same.
func (n *Node) IDName() string     { return n.FoldName(n.Get("id")) }
func (n *Node) ClassNames() string { return n.FoldName(n.Get("class")) }

// FoldName is the id or the classes s as a selector for the document of n has them.
func (n *Node) FoldName(s string) string {
	if d := n.Owner; s == "" || d != nil && d.Mode == html.ModeNoQuirks || !n.Quirks() {
		return s
	}
	return SmallName(s)
}

// SmallName is s with small letters for A to Z, and only for them.
func SmallName(s string) string {
	for i := range len(s) {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if b[i] >= 'A' && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// LineQuirks reports whether the lines of the document that n is in are only as
// high as what is in them: so it is in the limited quirks mode too.
func (n *Node) LineQuirks() bool { return n.mode() >= html.ModeLimited }

func (n *Node) mode() html.Mode {
	doc := n.Document()
	for up := n; doc == nil && up != nil; up = up.Parent {
		if up.Type == TypeDocument {
			doc = up
		}
	}
	switch {
	case doc == nil || doc.Type != TypeDocument || doc.IsXML():
		return html.ModeNoQuirks
	case doc.Mode != 0:
		return doc.Mode
	case slices.ContainsFunc(doc.Children, func(c *Node) bool { return c.Type == TypeDoctype }):
		return html.ModeNoQuirks
	}
	return html.ModeQuirks
}

// Parse reads an HTML document as a scripting-enabled browser would:
// <noscript> contents stay unparsed.
func Parse(r io.Reader) (*Node, error) {
	return parse(r, true)
}

// ParseString parses an HTML document from s.
func ParseString(s string) (*Node, error) {
	if doc, ok := fastParseHTML(s); ok {
		came(doc.Children)
		return doc, nil
	}
	return Parse(strings.NewReader(s))
}

// ParseNoScript parses s with scripting disabled, so <noscript> is live markup.
func ParseNoScript(s string) (*Node, error) {
	return parse(strings.NewReader(s), false)
}

func parse(r io.Reader, scripting bool) (*Node, error) {
	root, err := html.ParseWithOptions(r, html.ParseOptionEnableScripting(scripting))
	if err != nil {
		return nil, err
	}
	doc := &Node{Type: TypeDocument, Mode: root.Mode, NoScripts: !scripting}
	convertChildren(doc, doc, root)
	came(doc.Children)
	return doc, nil
}

// noScripts reports whether what is put into n is for a document that runs no
// scripts, as that of a template's content.
func (n *Node) noScripts() bool {
	if n != nil && n.Type == TypeElement && n.Content != nil {
		n = n.Content
	}
	doc := n.Document()
	return doc != nil && doc.NoScripts
}

// ParseFragment parses s as the innerHTML of context and returns a fragment.
func ParseFragment(context *Node, s string) (*Node, error) {
	return ParseFragmentFor(context, s, context.Document().Quirks(), !context.noScripts())
}

// ParseFragmentFor is ParseFragment with the mode of the document that it is for and
// whether scripts run there.
func ParseFragmentFor(context *Node, s string, quirks, scripting bool) (*Node, error) {
	tag, ns := "body", ""
	if context != nil && context.Type == TypeElement && (context.NS == "" || context.NS == "svg" || context.NS == "math") {
		tag, ns = context.Tag, context.NS
	}
	nodes, err := html.ParseFragmentWithOptions(strings.NewReader(s), &html.Node{
		Type: html.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag)), Namespace: ns,
	}, html.ParseOptionQuirks(quirks), html.ParseOptionEnableScripting(scripting))
	if err != nil {
		return nil, err
	}
	doc := context.Document()
	frag := &Node{Type: TypeFragment, Owner: doc}
	for _, n := range nodes {
		if c := convert(doc, frag, n); c != nil {
			frag.Children = append(frag.Children, c)
		}
	}
	came(frag.Children)
	return frag, nil
}

func convertChildren(doc, to *Node, n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if ch := convert(doc, to, c); ch != nil {
			to.Children = append(to.Children, ch)
		}
	}
}

func convert(doc, parent *Node, n *html.Node) *Node {
	el := shallow(doc, parent, n)
	if el == nil || el.Type != TypeElement {
		return el
	}
	to := el
	if el.Content != nil {
		to, doc = el.Content, el.Content.Owner
	}
	convertChildren(doc, to, n)
	if to != el {
		came(to.Children)
	}
	return el
}

// shallow is convert without what is in n.
func shallow(doc, parent *Node, n *html.Node) *Node {
	switch n.Type {
	case html.ElementNode:
		name := n.Data
		if n.Namespace == "" {
			name = strings.ToLower(name)
		}
		el := NewElement(doc, name)
		el.NS = n.Namespace
		el.Line, el.Col = n.Line, n.Col
		el.Parent = parent
		for _, a := range n.Attr {
			key := a.Key
			if a.Namespace != "" {
				key = a.Namespace + ":" + key
			}
			el.SetAttr(key, a.Val)
		}
		n.Made = el
		if n.Form != nil {
			if f, ok := n.Form.Made.(*Node); ok && !within(el, f) {
				el.InForm, doc.strayFields = f, true
			}
		}
		return el
	case html.TextNode:
		return &Node{Type: TypeText, Text: n.Data, Parent: parent, Owner: doc}
	case html.CommentNode:
		c := &Node{Type: TypeComment, Text: n.Data, Parent: parent, Owner: doc}
		if len(n.Attr) > 0 {
			c.Tag = n.Attr[0].Key // a processing instruction
		}
		return c
	case html.DoctypeNode:
		d := &Node{Type: TypeDoctype, Tag: n.Data, Parent: parent, Owner: doc}
		for _, a := range n.Attr {
			d.SetAttr(a.Key, a.Val)
		}
		return d
	default:
		return nil
	}
}

func within(n, around *Node) bool {
	for ; n != nil && n != around; n = n.Parent {
	}
	return n != nil
}

// Get returns an attribute. Missing attributes are empty. In SVG, whose names
// have capitals (viewBox), any case will do.
func (n *Node) Get(key string) string {
	if n == nil || n.Attr == nil {
		return ""
	}
	if v, ok := n.Attr[key]; ok {
		return v
	}
	if hasUpperASCII(key) {
		if v, ok := n.Attr[strings.ToLower(key)]; ok {
			return v
		}
	}
	if n.NS == "svg" {
		for k, v := range n.Attr {
			if strings.EqualFold(k, key) {
				return v
			}
		}
	}
	return ""
}

func hasUpperASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

// HasClass reports whether want is one of the whitespace-separated class names
// on n without allocating.
func (n *Node) HasClass(want string) bool {
	if n == nil || n.Attr == nil || want == "" {
		return false
	}
	return HasClassWord(n.Attr["class"], want)
}

// HasClassWord reports whether want appears as a whitespace-delimited token in s.
func HasClassWord(s, want string) bool {
	wlen := len(want)
	if wlen == 0 || len(s) < wlen {
		return false
	}
	i := 0
	for i < len(s) {
		for i < len(s) && isHTMLSpace(s[i]) {
			i++
		}
		start := i
		for i < len(s) && !isHTMLSpace(s[i]) {
			i++
		}
		if i-start == wlen && s[start:i] == want {
			return true
		}
	}
	return false
}

func isHTMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// Classes returns the class attribute split on whitespace.
func (n *Node) Classes() []string {
	if n == nil {
		return nil
	}
	return strings.Fields(n.Get("class"))
}

// ByID walks the subtree for an element with that id.
func (n *Node) ByID(id string) *Node {
	if n == nil {
		return nil
	}
	if n.Type == TypeElement && n.Get("id") == id {
		return n
	}
	for _, c := range n.Children {
		if f := c.ByID(id); f != nil {
			return f
		}
	}
	return nil
}

// First returns the first element with the given tag.
func (n *Node) First(tag string) *Node {
	if n == nil {
		return nil
	}
	tag = strings.ToLower(tag)
	if n.Type == TypeElement && n.Tag == tag {
		return n
	}
	for _, c := range n.Children {
		if f := c.First(tag); f != nil {
			return f
		}
	}
	return nil
}

// Title is the title of document n, and whether it has a title element. That
// is the first one of HTML: a title inside a picture (SVG) names the picture.
// Only if n is an SVG document itself does the title of its root count.
func (n *Node) Title() (string, bool) {
	var find func(n *Node, ns string, deep bool) *Node
	find = func(n *Node, ns string, deep bool) *Node {
		for _, c := range n.Children {
			if c.Type != TypeElement {
				continue
			}
			if c.Tag == "title" && c.NS == ns {
				return c
			}
			if deep {
				if t := find(c, ns, true); t != nil {
					return t
				}
			}
		}
		return nil
	}
	t := find(n, "", true)
	for _, c := range n.Children {
		if c.Type == TypeElement && c.Tag == "svg" && c.NS == "svg" {
			t = find(c, "svg", false)
		}
	}
	if t == nil {
		return "", false
	}
	return strings.Join(strings.Fields(t.TextContent()), " "), true
}

// TextContent concatenates descendant text. Comments contribute nothing.
func (n *Node) TextContent() string {
	if n == nil {
		return ""
	}
	if n.Type == TypeText {
		return n.Text
	}
	var b strings.Builder
	n.Walk(func(c *Node) {
		if c.Type == TypeText {
			b.WriteString(c.Text)
		}
	})
	return b.String()
}

// Walk visits n and every descendant, preorder.
func (n *Node) Walk(fn func(*Node)) {
	if n == nil {
		return
	}
	fn(n)
	for _, c := range n.Children {
		c.Walk(fn)
	}
}

// Up is what n is in: its parent, or for a shadow root its host.
func (n *Node) Up() *Node {
	if n.Parent == nil {
		return n.ShadowHost
	}
	return n.Parent
}
