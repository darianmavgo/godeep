package js

import "godeep/pkg/web/dom"

// before tells d.Before of the operation op of call, and returns what is to do after it.
func (d *DOM) before(op string, n, child *dom.Node, a []any) func() {
	tell := d.Before
	str := func(i int) string {
		if i < len(a) {
			return toStr(a[i])
		}
		return ""
	}
	switch op {
	case "insert":
		if child != nil && child.Parent != nil && child.Type != dom.TypeFragment {
			tell("remove", child)
			tell("insert", n)
			return func() { tell("removed", child) }
		}
		tell("insert", n)
	case "remove":
		if n.Parent != nil {
			tell("remove", n)
			return func() { tell("removed", n) }
		}
	case "setText", "setInnerHTML":
		to := n
		if n.Content != nil && op == "setInnerHTML" {
			to = n.Content
		}
		for _, c := range append([]*dom.Node(nil), to.Children...) {
			tell("remove", c)
		}
		if str(2) != "" {
			tell("insert", to)
		}
		return func() { tell("removed", nil) }
	case "setAttr":
		tell("attr", n)
	case "removeAttr":
		if n.HasAttr(attrKey(n, str(2))) {
			tell("attr", n)
		}
	case "classOp":
		if str(2) != "contains" {
			tell("attr", n)
		}
	case "setData":
		if was := n.Text; was != str(2) {
			return func() { tell("data", n) }
		}
	}
	return func() {}
}
