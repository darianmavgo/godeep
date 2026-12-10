// Package uitree is the component tree of a rendered native-UI document
// (XAML, QML, SwiftUI markup from godeep's xaml/template, qml/template,
// swiftui/template) and the diff between two renders.
//
// A native UI loads a document once. After that godeep sends patches:
// "set component ID's property P to V" when only values changed, or
// "replace component ID with this markup" when its children changed. The
// UI finds components by their ids (XAML x:Name, QML objectName, SwiftUI
// .id) and updates them in place instead of rebuilding the window on
// every change. Components without an id can't be addressed, so a change
// inside one replaces its nearest ancestor that has one.
package uitree

import "strings"

// Node is one component.
type Node struct {
	Kind     string // XAML element, QML type, SwiftUI view
	ID       string // "" when it has none
	Props    []Prop // in source order
	Children []*Node
	// Start and End are the component's byte span in the markup, for a
	// replace patch.
	Start, End int
}

// Prop is one property. Literal is false for a value a UI can't set by
// itself (a QML binding expression, a Swift closure): a change in one
// replaces the component instead.
type Prop struct {
	Name, Value string
	Literal     bool
}

// Prop returns the named property's value ("" if none).
func (n *Node) Prop(name string) (string, bool) {
	for _, p := range n.Props {
		if p.Name == name {
			return p.Value, true
		}
	}
	return "", false
}

// Find returns the component with id, or nil.
func (n *Node) Find(id string) *Node {
	if n == nil {
		return nil
	}
	if n.ID == id {
		return n
	}
	for _, c := range n.Children {
		if f := c.Find(id); f != nil {
			return f
		}
	}
	return nil
}

// IDs lists every id in the tree, depth first.
func (n *Node) IDs() []string {
	var out []string
	var walk func(*Node)
	walk = func(n *Node) {
		if n.ID != "" {
			out = append(out, n.ID)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
	return out
}

// Patch is one change. Op "set": Prop of ID becomes Value (the property's
// text as the markup writes it). Op "remove": Prop of ID goes back to its
// default. Op "replace": the component ID is rebuilt from Markup.
type Patch struct {
	Op     string `json:"op"`
	ID     string `json:"id"`
	Prop   string `json:"prop,omitempty"`
	Value  string `json:"value,omitempty"`
	Markup string `json:"markup,omitempty"`
}

// Diff is what turns old into new. full is true when no patch can do it
// (the roots differ, or the root has no id): load newSrc whole.
func Diff(old, new *Node, newSrc string) (patches []Patch, full bool) {
	if old == nil || new == nil || old.ID == "" || old.ID != new.ID || old.Kind != new.Kind {
		return nil, true
	}
	if !diffNode(old, new, newSrc, &patches) {
		return nil, true
	}
	return patches, false
}

// diffNode appends the patches for an addressable pair (same id and
// kind). It returns false when the pair itself can't be patched.
func diffNode(old, new *Node, src string, out *[]Patch) bool {
	if !sameShape(old, new) || !literalChanges(old, new) {
		return replace(new, src, out)
	}
	var mine []Patch
	op := map[string]Prop{}
	for _, p := range old.Props {
		op[p.Name] = p
	}
	np := map[string]bool{}
	for _, p := range new.Props {
		np[p.Name] = true
		if o, ok := op[p.Name]; !ok || o.Value != p.Value {
			mine = append(mine, Patch{Op: "set", ID: new.ID, Prop: p.Name, Value: p.Value})
		}
	}
	for _, p := range old.Props {
		if !np[p.Name] {
			mine = append(mine, Patch{Op: "remove", ID: new.ID, Prop: p.Name})
		}
	}
	var kids []Patch
	for i := range new.Children {
		if !diffChild(old.Children[i], new.Children[i], src, &kids) {
			return replace(new, src, out)
		}
	}
	*out = append(append(*out, mine...), kids...)
	return true
}

// diffChild handles a child that may have no id: an id-less component
// may differ only in nothing at all, or its parent is replaced.
func diffChild(old, new *Node, src string, out *[]Patch) bool {
	if new.ID != "" {
		return diffNode(old, new, src, out)
	}
	if !sameShape(old, new) || !equalProps(old.Props, new.Props) {
		return false
	}
	for i := range new.Children {
		if !diffChild(old.Children[i], new.Children[i], src, out) {
			return false
		}
	}
	return true
}

func replace(n *Node, src string, out *[]Patch) bool {
	if n.ID == "" || n.Start < 0 || n.End > len(src) || n.Start >= n.End {
		return false
	}
	*out = append(*out, Patch{Op: "replace", ID: n.ID, Markup: src[n.Start:n.End]})
	return true
}

// sameShape: same kind and id, and the same children by kind and id.
func sameShape(a, b *Node) bool {
	if a.Kind != b.Kind || a.ID != b.ID || len(a.Children) != len(b.Children) {
		return false
	}
	for i := range a.Children {
		if a.Children[i].Kind != b.Children[i].Kind || a.Children[i].ID != b.Children[i].ID {
			return false
		}
	}
	return true
}

// literalChanges: every changed, added or removed property is a literal.
func literalChanges(a, b *Node) bool {
	ap := map[string]Prop{}
	for _, p := range a.Props {
		ap[p.Name] = p
	}
	seen := map[string]bool{}
	for _, p := range b.Props {
		seen[p.Name] = true
		o, ok := ap[p.Name]
		if ok && o.Value == p.Value {
			continue
		}
		if !p.Literal || (ok && !o.Literal) {
			return false
		}
	}
	for _, p := range a.Props {
		if !seen[p.Name] && !p.Literal {
			return false
		}
	}
	return true
}

func equalProps(a, b []Prop) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// String is the tree in a compact form, for tests and logs.
func (n *Node) String() string {
	var b strings.Builder
	var walk func(*Node, int)
	walk = func(n *Node, depth int) {
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString(n.Kind)
		if n.ID != "" {
			b.WriteString("#" + n.ID)
		}
		for _, p := range n.Props {
			b.WriteString(" " + p.Name + "=" + p.Value)
		}
		b.WriteByte('\n')
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	return b.String()
}
