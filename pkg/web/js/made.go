package js

import "godeep/pkg/web/dom"

// made tells d.Made of the nodes that op has made, with what it was given and returned.
func (d *DOM) made(op string, n *dom.Node, res any) {
	all := func(top *dom.Node) {
		if top != nil {
			top.Walk(d.Made)
		}
	}
	switch op {
	case "create", "createNS", "createText", "createComment", "createPI", "createCDATA", "createFragment", "clone", "parseFragment", "parseDocument", "attachShadow":
		all(d.Node(toInt(res)))
	case "setInnerHTML", "setText":
		if n == nil {
			return
		}
		if n.Content != nil && op == "setInnerHTML" {
			n = n.Content
		}
		for _, c := range n.Children {
			all(c)
		}
	}
}
