package layout

import (
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// RelayoutBoundary is the nearest element at or around n whose inside Blink lays out without
// what is around it (ObjectIsRelayoutBoundary), or else the root element. This engine has no
// such roots; the developer tools ask for it. n has a box or is text; for a document it is that.
func RelayoutBoundary(n *dom.Node, style func(*dom.Node) *css.Style, box func(*dom.Node) *Box) *dom.Node {
	doc := n.Document()
	for n != nil && n != doc {
		st := style(n)
		if st == nil { // text
			n = n.Parent
			continue
		}
		if n.Parent == doc || relayouts(n, st, style, box) {
			return n
		}
		n = container(n, st, style)
	}
	return doc
}

// container is the element around n that decides about its place.
func container(n *dom.Node, st *css.Style, style func(*dom.Node) *css.Style) *dom.Node {
	up := n.Parent
	if !outOfFlow(st) {
		return up
	}
	for ; up != nil; up = up.Parent {
		if of := style(up); of != nil && (st.Position == "fixed" && holdsFixed(of) || st.Position == "absolute" && holdsAbsolute(of)) {
			return up
		}
	}
	return nil
}

func relayouts(n *dom.Node, st *css.Style, style func(*dom.Node) *css.Style, box func(*dom.Node) *Box) bool {
	b, up := box(n), style(n.Parent)
	atom := n.NS == "" && slices.Contains([]string{"input", "textarea", "select", "button", "img", "video", "canvas", "iframe", "audio", "object", "embed"}, n.Tag) || n.Tag == "svg"
	if b == nil && n.Tag != "svg" || st.Display == "inline" && st.Float != "left" && st.Float != "right" && !outOfFlow(st) && !atom || strings.HasPrefix(st.Display, "table-") {
		return false
	}
	if up != nil && (strings.HasSuffix(up.Display, "grid") || strings.HasSuffix(up.Display, "flex") && !outOfFlow(st)) {
		return false
	}
	svg := n.Tag == "svg" && n.Parent.NS != "svg"
	stacked := st.Position != "" && st.Position != "static" || st.HasZIndex && b != nil && b.Layer || st.Opacity < 1 || st.Blend != "" || st.Isolated || holdsFixed(st)
	if !stacked && !svg || leaves(n, st, style) {
		return false
	}
	if outOfFlow(st) && (st.Left.Unit == css.UnitAuto && st.Right.Unit == css.UnitAuto || st.Top.Unit == css.UnitAuto && st.Bottom.Unit == css.UnitAuto) {
		return false
	}
	switch {
	case st.Contains(css.ContainLayout) && st.Contains(css.ContainSize), svg:
		return true
	case !fixed(st.Width) || !fixed(st.Height):
		return false
	case n.NS == "" && (n.Tag == "textarea" || n.Tag == "input" && textField(n)):
		return true
	}
	scrolls := func(s string) bool { return s == "hidden" || s == "auto" || s == "scroll" }
	x, y := st.OverflowX, st.OverflowY
	if x == "" && y == "" {
		x, y = st.Overflow, st.Overflow
	}
	if st.Contains(css.ContainPaint) {
		return !amongColumns(n, style)
	}
	if !scrolls(x) && !scrolls(y) {
		apart := st.FlowRoot || outOfFlow(st) || st.Float == "left" || st.Float == "right" || st.Display != "block" && st.Display != "list-item" || st.Contains(css.ContainLayout)
		if x != "clip" || y != "clip" || !apart {
			return false
		}
	}
	return !amongColumns(n, style)
}

func fixed(l css.Length) bool { return l.Unit != css.UnitAuto && !l.ByContent() && !l.OfRoom() }

func textField(n *dom.Node) bool {
	switch strings.ToLower(n.Get("type")) {
	case "hidden", "submit", "reset", "button", "image", "checkbox", "radio", "range", "color", "file", "date", "time", "month", "week", "datetime-local":
		return false
	}
	return true
}

func amongColumns(n *dom.Node, style func(*dom.Node) *css.Style) bool {
	for n = n.Parent; n != nil; n = n.Parent {
		if st := style(n); st != nil && inColumns(st) {
			return true
		}
	}
	return false
}

// leaves reports whether something in n is placed in an element around it.
func leaves(n *dom.Node, st *css.Style, style func(*dom.Node) *css.Style) bool {
	if holdsFixed(st) {
		return false
	}
	found := false
	n.Walk(func(k *dom.Node) {
		if of := style(k); k != n && !found && of != nil && of.Display != "none" && outOfFlow(of) {
			at := container(k, of, style)
			for at != nil && at != n {
				at = at.Parent
			}
			found = at == nil
		}
	})
	return found
}
