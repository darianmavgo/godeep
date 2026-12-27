package dom

import (
	"slices"
	"strings"
)

// AssignedSlot is the slot of the shadow tree of n's parent that n is in, or
// nil.
func (n *Node) AssignedSlot() *Node {
	if n == nil || n.Parent == nil || n.Parent.ShadowRoot == nil {
		return nil
	}
	if n.Parent.ShadowRoot.Manual != nil {
		if n.Manual == nil || n.Manual.Slot == nil || n.Manual.Slot.Root() != n.Parent.ShadowRoot {
			return nil
		}
		return n.Manual.Slot
	}
	name := ""
	switch n.Type {
	case TypeElement:
		name = n.Get("slot")
	case TypeText:
	default:
		return nil
	}
	return n.Parent.ShadowRoot.slotNamed(name)
}

// Above is the element that n is shown in: the slot it is in, the host of its
// shadow tree or its parent.
func (n *Node) Above() *Node {
	if slot := n.AssignedSlot(); slot != nil {
		return slot
	}
	return n.Up()
}

// Manual is what slot.assign has done: the slot that a node was given to, and
// the nodes that a slot was given.
type Manual struct {
	Slot  *Node
	Nodes []*Node
}

// Assign gives nodes to slot in place of those it had, and returns the slots
// that had one of them.
func (slot *Node) Assign(nodes []*Node) (lost []*Node, changed bool) {
	var had []*Node
	if slot.Manual != nil {
		had = slot.Manual.Nodes
	}
	if slot.Manual == nil {
		slot.Manual = &Manual{}
	}
	for _, n := range slot.Manual.Nodes {
		n.Manual.Slot = nil
	}
	slot.Manual.Nodes = nil
	for _, n := range nodes {
		if n.Manual == nil {
			n.Manual = &Manual{}
		}
		if was := n.Manual.Slot; was == slot {
			continue
		} else if was != nil {
			was.Manual.Nodes = slices.DeleteFunc(was.Manual.Nodes, func(o *Node) bool { return o == n })
			if !slices.Contains(lost, was) {
				lost = append(lost, was)
			}
		}
		n.Manual.Slot = slot
		slot.Manual.Nodes = append(slot.Manual.Nodes, n)
	}
	return lost, !slices.Equal(had, slot.Manual.Nodes)
}

// ShownChildren are what is shown in n: its shadow tree if it has one, what is assigned
// to it if it is a slot, or its children.
func (n *Node) ShownChildren() []*Node {
	if n.ShadowRoot != nil {
		return n.ShadowRoot.Children
	}
	if n.Tag == "slot" && n.NS == "" {
		if in := n.AssignedNodes(); len(in) > 0 {
			return in
		}
	}
	return n.Children
}

// AssignedNodes are the children of the host that are in the slot n of its
// shadow tree.
func (n *Node) AssignedNodes() []*Node {
	root := n.Root()
	if n.Tag != "slot" || root.ShadowHost == nil {
		return nil
	}
	from := root.ShadowHost.Children
	if root.Manual != nil {
		if from = nil; n.Manual != nil {
			from = n.Manual.Nodes
		}
	}
	var in []*Node
	for _, c := range from {
		if c.AssignedSlot() == n {
			in = append(in, c)
		}
	}
	return in
}

func (n *Node) slotNamed(name string) *Node {
	for _, c := range n.Children {
		if c.Type != TypeElement {
			continue
		}
		if c.Tag == "slot" && c.Get("name") == name {
			return c
		}
		if s := c.slotNamed(name); s != nil {
			return s
		}
	}
	return nil
}

// canHost reports whether markup and scripts can give n a shadow tree.
func (n *Node) canHost() bool {
	if n.Type != TypeElement || n.NS != "" {
		return false
	}
	switch n.Tag {
	case "article", "aside", "blockquote", "body", "div", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "header", "main", "nav", "p", "section", "span":
		return true
	}
	return strings.Contains(n.Tag, "-")
}

// AttachShadowRoots makes shadow roots of the <template shadowrootmode> in a
// document that was just parsed. Its shadow roots say so in Attr, where
// "mode" is open or closed. The ones that a script made have "made" instead, if
// they are copied with their hosts, and copies of those have both; "is" is that of all that a
// script made.
func (n *Node) AttachShadowRoots() (any bool) {
	for i := 0; i < len(n.Children); i++ {
		c := n.Children[i]
		if c.Type != TypeElement {
			continue
		}
		mode := ""
		if c.Tag == "template" && c.NS == "" && c.Content != nil {
			mode = strings.ToLower(c.Get("shadowrootmode"))
		}
		if mode != "open" && mode != "closed" || !n.canHost() || n.ShadowRoot != nil {
			any = c.AttachShadowRoots() || any
			if c.Content != nil { // the hosts in a template have theirs too
				any = c.Content.AttachShadowRoots() || any
			}
			continue
		}
		root := &Node{Type: TypeFragment, Owner: n.Owner, ShadowHost: n, Attr: map[string]string{"mode": mode}}
		root.Children = c.Content.Children
		for _, k := range root.Children {
			k.Parent = root
			k.Adopt(n.Document())
		}
		if _, ok := c.Attr["shadowrootdelegatesfocus"]; ok {
			root.Attr["delegates"] = ""
		}
		if _, ok := c.Attr["shadowrootserializable"]; ok {
			root.Attr["serializable"] = ""
		}
		if _, ok := c.Attr["shadowrootclonable"]; ok {
			root.Attr["clonable"] = ""
		}
		n.ShadowRoot = root
		n.Children = append(n.Children[:i:i], n.Children[i+1:]...)
		i--
		any = true
		root.AttachShadowRoots()
	}
	return any
}

// WalkShadow is Walk with the shadow trees, each before the children of its host.
func (n *Node) WalkShadow(fn func(*Node)) {
	fn(n)
	if n.ShadowRoot != nil {
		n.ShadowRoot.WalkShadow(fn)
	}
	for _, c := range n.Children {
		c.WalkShadow(fn)
	}
}
