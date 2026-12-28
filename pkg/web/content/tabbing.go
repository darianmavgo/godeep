package content

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// tabIndex is the tabindex that n has, or 0.
func tabIndex(n *dom.Node) int {
	i, _ := strconv.Atoi(strings.TrimSpace(n.Get("tabindex")))
	return i
}

// focusables are the elements Tab goes to, in order; cur is one if it can
// have the focus at all. The document, each shadow tree and what each slot
// shows have an order of their own, as in Chromium: a host or a slot stands in
// the one around it for all that is in it.
func (p *Page) focusables(cur *dom.Node) []*dom.Node {
	type stop struct {
		at    int
		nodes []*dom.Node
	}
	around := map[*dom.Node]bool{} // what cur is in
	for n := cur; n != nil; n = n.Above() {
		around[n] = true
	}
	var walk func(n *dom.Node, to []stop) []stop
	order := func(kids []*dom.Node) (all []*dom.Node) {
		var stops []stop
		for _, c := range kids {
			stops = walk(c, stops)
		}
		slices.SortStableFunc(stops, func(a, b stop) int {
			if (a.at == 0) != (b.at == 0) { // those with a number come first
				return cmp.Compare(b.at, a.at)
			}
			return cmp.Compare(a.at, b.at)
		})
		for _, s := range stops {
			all = append(all, s.nodes...)
		}
		return all
	}
	walk = func(n *dom.Node, to []stop) []stop {
		if n == nil || n.Type != dom.TypeElement || n.Tag == "template" || n.Tag == "script" || n.Tag == "style" || n.HasAttr("hidden") || n.HasAttr("inert") {
			return to
		}
		st, at := p.Styles[n], tabIndex(n)
		if st != nil && strings.EqualFold(st.Display, "none") {
			return to
		}
		slot, root := n.Tag == "slot" && n.NS == "" && n.Root().ShadowHost != nil, n.ShadowRoot
		if (slot || root != nil) && at < 0 && !around[n] {
			return to // nothing in it is come to
		}
		if slot {
			in := n.AssignedNodes()
			if len(in) == 0 {
				in = n.Children
			}
			return append(to, stop{max(at, 0), order(in)})
		}
		var own []*dom.Node
		if takesFocus(n) && !delegatesFocus(n) && (n == cur || at >= 0 && (st == nil || st.Visibility != "hidden" && st.Visibility != "collapse") && !p.radioPassed(n, cur)) {
			own = append(own, n)
		}
		if root != nil {
			return append(to, stop{max(at, 0), append(own, order(root.Children)...)})
		}
		if own != nil {
			to = append(to, stop{max(at, 0), own})
		}
		for _, c := range n.Children {
			to = walk(c, to)
		}
		return to
	}
	if d := p.modal(); d != nil {
		return order([]*dom.Node{d})
	}
	return order(p.Doc.Children)
}

// delegatesFocus reports whether n is a shadow host that gives the focus to what
// is in it.
func delegatesFocus(n *dom.Node) bool {
	return n.ShadowRoot != nil && n.ShadowRoot.HasAttr("delegates")
}
