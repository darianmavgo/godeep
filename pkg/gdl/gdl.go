// Package gdl is godeep's declarative UI: a document is a tree of nodes
// (row, col, text, icon, …) whose rows live in godeep.db (ui_node,
// ui_bind, ui_action) and which the desktop lays out, paints and composites
// (docs/os/GDL.md). The text form, .gdl, is for writing and diffing:
//
//	@doc "bar";
//	bar: row { height: 32px; padding: 0 8px; background: var(--bar-bg);
//	  logo: icon { src: "gopher"; }
//	  spacer {}
//	  clock: text { bind: signal(clock) "15:04"; on-click: "cal"; }
//	}
//
// A node is "[id:] kind { declarations children }". Kinds and properties
// are a fixed list (Kinds, Props); every value is checked against its type
// when the document is parsed, so a typo is an error with its line, never a
// property that silently does nothing (the .gss rule, kernel/style). Colors
// and lengths use kernel/style's syntax, and var(--x) names a custom
// property of the active style sheet, resolved when the node is painted.
// bind and on-* declarations are not properties: they become Binds and
// Actions (ui_bind, ui_action). Pure logic: no I/O, safe for any input
// (FuzzParse).
package gdl

import (
	"fmt"
	"sort"
	"strings"
)

// Doc is one document: a tree under Root.
type Doc struct {
	Name string
	Root *Node
}

// Node is one element. ID is unique in its Doc; nodes written without one
// get "kind-N" (N counts that kind in document order).
type Node struct {
	ID       string
	Kind     string
	Props    map[string][]string // property -> its value's tokens
	Bind     string              // ui_bind source, "" if none (signal(x) …, sql("…"))
	Actions  map[string]string   // event (click, hover, key) -> command line
	Children []*Node
	Line     int // where it starts in the .gdl text (0 when loaded from rows)

	// Item is the list row this node was repeated for (Expand); nil
	// outside a list. Not stored: it exists only in an expanded tree.
	Item map[string]string
}

// Type is a property's value type.
type Type int

const (
	Length   Type = iota // 12px, 9pt, 0
	Lengths              // 1 to 4 lengths, CSS box order (padding, margin)
	Color                // #rrggbb… or transparent
	String               // "quoted"
	Number               // a plain number: 1, 0.5
	Word                 // one of the Prop's Words
	Duration             // 150ms, 1s
)

// Prop describes one property.
type Prop struct {
	Type  Type
	Words []string
	Doc   string
}

var align = []string{"start", "center", "end", "stretch"}

// common are the properties every kind takes.
var common = map[string]Prop{
	"width":         {Type: Length, Doc: "fixed width"},
	"height":        {Type: Length, Doc: "fixed height"},
	"min-width":     {Type: Length},
	"min-height":    {Type: Length},
	"max-width":     {Type: Length},
	"max-height":    {Type: Length},
	"padding":       {Type: Lengths, Doc: "inside the background: 1 to 4 lengths (top right bottom left)"},
	"margin":        {Type: Lengths, Doc: "outside the background"},
	"background":    {Type: Color},
	"radius":        {Type: Length, Doc: "corner radius of the background"},
	"border":        {Type: Length, Doc: "border width"},
	"border-color":  {Type: Color},
	"border-bottom": {Type: Length, Doc: "a line along the bottom edge, in border-color"},
	"opacity":       {Type: Number, Doc: "0 to 1"},
	"grow":          {Type: Number, Doc: "share of the free space along the parent's axis"},
	"shrink":        {Type: Number, Doc: "share of the overflow it gives up when the parent is too small (default 1; 0 keeps its size)"},
	"align-self":    {Type: Word, Words: align},
	"shadow":        {Type: Length, Doc: "drop-shadow blur radius"},
	"shadow-color":  {Type: Color},
	"layer":         {Type: Word, Words: []string{"auto", "own"}, Doc: "own: a compositor layer of its own (a hardware plane where the display has one)"},
	"visible":       {Type: Word, Words: []string{"yes", "no"}},
	"transition":    {Type: Duration, Doc: "how long a property change animates"},
	"cursor":        {Type: Word, Words: []string{"default", "pointer", "text"}},
}

var container = map[string]Prop{
	"gap":     {Type: Length, Doc: "space between children"},
	"align":   {Type: Word, Words: align, Doc: "children across the axis"},
	"justify": {Type: Word, Words: []string{"start", "center", "end", "space-between", "space-around"}, Doc: "children along the axis"},
}

var textProps = map[string]Prop{
	"text":   {Type: String},
	"color":  {Type: Color},
	"font":   {Type: Word, Words: []string{"ui", "mono"}},
	"size":   {Type: Length, Doc: "font size"},
	"weight": {Type: Word, Words: []string{"regular", "bold"}},
	"format": {Type: String, Doc: "how a bound value is shown: a Go time layout for signal(clock), or a template with {}"},
	"wrap":   {Type: Word, Words: []string{"none", "word"}},
}

// Kinds are the node kinds and their own properties (beyond common).
var Kinds = map[string]map[string]Prop{
	"row":     container, // children left to right
	"col":     container, // children top to bottom
	"stack":   container, // children on top of each other
	"box":     {},        // a background, no children laid out by it
	"spacer":  {},        // takes free space (grow 1 by default)
	"text":    textProps,
	"icon":    {"src": {Type: String}, "size": {Type: Length}, "color": {Type: Color}},
	"image":   {"src": {Type: String}, "fit": {Type: Word, Words: []string{"fill", "contain", "cover"}}},
	"list":    merge(container, map[string]Prop{"item": {Type: String, Doc: "the id of the node repeated per bound row"}, "axis": {Type: Word, Words: []string{"row", "col"}}}),
	"surface": {"name": {Type: String, Doc: "the live surface wm puts here (a window, the terminal)"}},
}

// States a node can style itself for, written as a nested block
// (":active { background: #fff; }") and stored as "background:active".
// hover and press follow the pointer; the others are true when the list
// item the node belongs to has that field set (signal(workspaces).active).
// When several are true the later one in this list wins: weakest first.
var States = []string{"occupied", "on", "charging", "muted", "focus", "alert", "active", "hover", "press"}

// Events are the on-* declarations a node can carry.
var Events = []string{"click", "hover", "key", "scroll"}

// Holds reports whether a kind lays out children.
func Holds(kind string) bool {
	switch kind {
	case "row", "col", "stack", "list":
		return true
	}
	return false
}

func merge(ms ...map[string]Prop) map[string]Prop {
	out := map[string]Prop{}
	for _, m := range ms {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// PropOf is kind's property name, if it has one.
func PropOf(kind, name string) (Prop, bool) {
	if p, ok := Kinds[kind][name]; ok {
		return p, true
	}
	p, ok := common[name]
	return p, ok
}

// PropNames are kind's properties, sorted.
func PropNames(kind string) []string {
	var out []string
	for k := range common {
		out = append(out, k)
	}
	for k := range Kinds[kind] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// KindNames are the kinds, sorted.
func KindNames() []string {
	var out []string
	for k := range Kinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Walk calls f on n and every node under it, parents first.
func (n *Node) Walk(f func(n, parent *Node)) {
	var walk func(n, parent *Node)
	walk = func(n, parent *Node) {
		f(n, parent)
		for _, c := range n.Children {
			walk(c, n)
		}
	}
	walk(n, nil)
}

// Find is the node with this id under (or at) n, or nil.
func (n *Node) Find(id string) *Node {
	var found *Node
	n.Walk(func(x, _ *Node) {
		if found == nil && x.ID == id {
			found = x
		}
	})
	return found
}

// Value is a property's value as one string, "" if unset.
func (n *Node) Value(name string) string { return strings.Join(n.Props[name], " ") }

// Error is a problem in a document, with where it is.
type Error struct {
	Doc  string
	Node string // the node's id, "" before one is known
	Line int    // 0 when the document came from rows
	Msg  string
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.Doc != "" {
		b.WriteString(e.Doc)
	}
	if e.Line > 0 {
		fmt.Fprintf(&b, ":%d", e.Line)
	}
	if e.Node != "" {
		fmt.Fprintf(&b, " %s", e.Node)
	}
	if b.Len() > 0 {
		b.WriteString(": ")
	}
	b.WriteString(e.Msg)
	return b.String()
}
