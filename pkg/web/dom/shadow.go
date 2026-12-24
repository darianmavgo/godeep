package dom

import "strings"

// AssignedSlot is the slot of the shadow tree of n's parent that n is in, or
// nil.
func (n *Node) AssignedSlot() *Node {
	if n == nil || n.Parent == nil || n.Parent.ShadowRoot == nil {
		return nil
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

// AttachShadowRoots makes shadow roots of the <template shadowrootmode> in a
// document that was just parsed. Its shadow roots say so in Attr, where
// "mode" is open or closed. The ones that a script made have "made" instead, if
// they are copied with their hosts, and copies of those have both.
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
		if mode != "open" && mode != "closed" || n.Type != TypeElement || n.ShadowRoot != nil {
			any = c.AttachShadowRoots() || any
			continue
		}
		root := &Node{Type: TypeFragment, Owner: n.Owner, ShadowHost: n, Attr: map[string]string{"mode": mode}}
		root.Children = c.Content.Children
		for _, k := range root.Children {
			k.Parent = root
			k.Adopt(n.Document())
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
