package dom

import "slices"

// SlotChanges are the slots that changes to the tree have given something or
// taken it from, for the event slotchange. The rules are those of Chromium's
// SlotAssignment.
type SlotChanges struct{ told []*Node }

// Take returns the slots since the last call, in the order of the changes.
func (s *SlotChanges) Take() []*Node {
	told := s.told
	s.told = nil
	return told
}

func (s *SlotChanges) tell(slots ...*Node) {
	for _, n := range slots {
		if n != nil && !slices.Contains(s.told, n) {
			s.told = append(s.told, n)
		}
	}
}

// holder is the slot that shows n, a child of a host or what a slot in a shadow
// tree has for when it is empty.
func holder(n *Node) *Node {
	p := n.Parent
	if p == nil || n.Type != TypeElement && n.Type != TypeText {
		return nil
	}
	if p.ShadowRoot != nil {
		return n.AssignedSlot()
	}
	if isSlot(p) && p.Root().ShadowHost != nil && len(p.AssignedNodes()) == 0 {
		return p
	}
	return nil
}

func isSlot(n *Node) bool { return n.Type == TypeElement && n.Tag == "slot" && n.NS == "" }

// fills reports whether a child of host is for a slot with that name.
func fills(host *Node, name string) bool {
	return slices.ContainsFunc(host.Children, func(c *Node) bool {
		return c.Type == TypeText && name == "" || c.Type == TypeElement && c.Get("slot") == name
	})
}

// slotsIn are the slots in nodes, the first for each name if named.
func slotsIn(nodes []*Node, named bool) []*Node {
	var in []*Node
	for _, n := range nodes {
		n.Walk(func(c *Node) {
			if isSlot(c) && !(named && slices.ContainsFunc(in, func(o *Node) bool { return o.Get("name") == c.Get("name") })) {
				in = append(in, c)
			}
		})
	}
	return in
}

// Leaves is called before n leaves its parent, and what it returns afterwards.
func (s *SlotChanges) Leaves(n *Node) func() {
	held, root := holder(n), n.Root()
	if n.Parent == nil || root.ShadowHost == nil {
		return func() { s.tell(held) }
	}
	slots := slotsIn([]*Node{n}, root.Manual == nil)
	if root.Manual == nil {
		slots = slices.DeleteFunc(slots, func(c *Node) bool { return root.slotNamed(c.Get("name")) != c })
	}
	return func() {
		s.tell(held)
		for _, c := range slots {
			if root.Manual != nil {
				if c.Manual != nil && len(c.Manual.Nodes) > 0 {
					s.tell(c)
				}
			} else if name := c.Get("name"); fills(root.ShadowHost, name) {
				s.tell(c, root.slotNamed(name))
			}
		}
	}
}

// Came is called when nodes, which are next to each other, have come to their
// place.
func (s *SlotChanges) Came(nodes []*Node) {
	if len(nodes) == 0 {
		return
	}
	for _, n := range nodes {
		s.tell(holder(n))
	}
	root := nodes[0].Root()
	if root.ShadowHost == nil {
		return
	}
	for _, c := range slotsIn(nodes, root.Manual == nil) {
		if root.Manual == nil {
			s.named(root, c, nodes)
		} else if c.Manual != nil && len(c.Manual.Nodes) > 0 {
			s.tell(c)
		}
	}
}

// named is for the slot c that has its name since now, as nodes came or it was
// renamed. The slot that had what it gets loses it.
func (s *SlotChanges) named(root, c *Node, nodes []*Node) {
	name := c.Get("name")
	if root.slotNamed(name) != c || !fills(root.ShadowHost, name) {
		return
	}
	s.tell(c)
	in := func(n *Node) bool { return slices.ContainsFunc(nodes, func(o *Node) bool { return o.Contains(n) }) }
	var before *Node
	root.Walk(func(o *Node) {
		if before == nil && isSlot(o) && o.Get("name") == name && !in(o) {
			before = o
		}
	})
	s.tell(before)
}

// Renames is called before the attribute k of n changes, and what it returns
// afterwards; nil if that is nothing to a slot.
func (s *SlotChanges) Renames(n *Node, k string) func() {
	was := n.Get(k)
	switch {
	case k == "slot" && n.Parent != nil && n.Parent.ShadowRoot != nil && n.Parent.ShadowRoot.Manual == nil:
		slot := n.AssignedSlot()
		return func() {
			if n.Get(k) != was {
				s.tell(slot, n.AssignedSlot())
			}
		}
	case k == "name" && isSlot(n):
		root := n.Root()
		if root.ShadowHost == nil || root.Manual != nil {
			return nil
		}
		first := root.slotNamed(was) == n
		return func() {
			if n.Get(k) == was {
				return
			}
			if first && fills(root.ShadowHost, was) {
				s.tell(n, root.slotNamed(was))
			}
			s.named(root, n, []*Node{n})
		}
	}
	return nil
}

// Given is called when a script has given a slot nodes, and lost had some of them.
func (s *SlotChanges) Given(slot *Node, lost []*Node) {
	told := append(slices.Clone(lost), slot)
	for _, c := range told {
		root := c.Root()
		if root.ShadowHost == nil || slices.Contains(s.told, c) {
			continue
		}
		root.Walk(func(n *Node) { // in the order of the tree
			if slices.Contains(told, n) {
				s.tell(n)
			}
		})
	}
}
