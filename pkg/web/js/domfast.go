package js

import (
	"context"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

// What the "insert" operation says about the node and its new parent.
const (
	insertedFrom = 1 // the node was in the page
	insertedInto = 2 // the parent is in the page
	wantsFocus   = 4 // and something there has autofocus
)

// owner is the document to make nodes for: doc, or the page's if that is nil.
func (d *DOM) owner(doc *dom.Node) *dom.Node {
	if doc == nil || doc.Type != dom.TypeDocument {
		return d.doc
	}
	return doc
}

// walkShadow visits the elements below n: each before its shadow tree, and
// that before its children.
func (d *DOM) walkShadow(n *dom.Node, fn func(*dom.Node)) {
	if n.ShadowRoot != nil {
		d.walkShadow(n.ShadowRoot, fn)
	}
	for _, c := range n.Children {
		if c.Type == dom.TypeElement {
			fn(c)
			d.walkShadow(c, fn)
		}
	}
}

// arrivals appends the id, tag and namespace of the elements from n down that
// load or run something when they enter the page (load), and of custom
// elements (custom).
func (d *DOM) arrivals(out []any, n *dom.Node, load, custom bool) []any {
	if n == nil {
		return out
	}
	visit := func(e *dom.Node) {
		if custom && e.NS == "" && e.IsValue() != "" { // one that extends a built-in element
			out = append(out, d.ID(e), "="+e.Tag, e.NS)
		}
		switch e.Tag {
		case "script", "link", "img", "iframe", "style", "base", "meta":
			if !load {
				return
			}
		case "input":
			if !load || !e.IsPicture() {
				return
			}
		case "option", "selectedcontent": // see showChoices in the prelude
			if !load || !d.filled.any {
				return
			}
		case "image":
			if !load || e.NS != "svg" {
				return
			}
		default:
			if !custom || strings.IndexByte(e.Tag, '-') < 0 {
				return
			}
		}
		out = append(out, d.ID(e), e.Tag, e.NS)
	}
	if n.Type == dom.TypeElement {
		visit(n)
	}
	d.walkShadow(n, visit)
	return out
}

// registerFast puts the operations that scripts use most in front of
// DOM.call, which has to box every argument and result.
func (d *DOM) registerFast() {
	iso := d.r.v8iso
	if iso == nil {
		return
	}
	slow, ok := iso.GetGlobal("__dom")
	if !ok {
		return
	}
	iso.RegisterHostFunc("__dom", func(ctx context.Context, this value.Value, a []value.Value) (value.Value, error) {
		if len(a) >= 2 && a[0].Kind() == value.KindString {
			if a[1].Kind() == value.KindSmi {
				if n := d.Node(int(a[1].Int())); n != nil {
					if v, ok := d.fast(a[0].Str(), n, a[2:]); ok {
						return v, nil
					}
				}
			}
		}
		return iso.Call(ctx, slow, this, a)
	})
}

// wrapper is n's wrapper object, or its id if the prelude has to make that, or 0.
func (d *DOM) wrapper(n *dom.Node) value.Value {
	if n == nil {
		return value.Smi(0)
	}
	r := d.ref(n)
	if r.w != nil {
		return value.FromObject(r.w)
	}
	if w := d.cast(n, r); w != nil {
		return value.FromObject(w)
	}
	return value.Smi(int32(r.id))
}

// sibling is the node, or the element, next to n: by is 1 or -1. It remembers where that
// is, so that going through all children does not look for each one from the first.
func (d *DOM) sibling(n *dom.Node, by int, element bool) *dom.Node {
	if n.Parent == nil {
		return nil
	}
	in, i := n.Parent.Children, d.place
	if i < 0 || i >= len(in) || in[i] != n {
		i = slices.Index(in, n)
	}
	if i < 0 {
		return nil
	}
	for i += by; i >= 0 && i < len(in); i += by {
		if !element || in[i].Type == dom.TypeElement {
			d.place = i
			return in[i]
		}
	}
	return nil
}

// nextOf is the first node after n in tree order whose type is in what, as in the
// whatToShow of a TreeWalker. It doesn't leave root, if n is in it.
func (d *DOM) nextOf(n, root *dom.Node, what int) *dom.Node {
	for {
		if len(n.Children) > 0 {
			n = n.Children[0]
		} else {
			var next *dom.Node
			for ; n != nil && n != root; n = n.Parent {
				if next = d.sibling(n, 1, false); next != nil {
					break
				}
			}
			if n = next; n == nil {
				return nil
			}
		}
		if t := nodeType(n); t > 0 && what>>(t-1)&1 != 0 {
			return n
		}
	}
}

// copy is a new copy of n, deep if what is in n is copied as well.
func (d *DOM) copy(n *dom.Node, deep bool) *dom.Node {
	c := n.Clone(deep)
	if g, ok := d.host.(givenAttrs); ok {
		g.StylesCopied(n, c)
	}
	if !d.shadows {
		c.Walk(func(e *dom.Node) { d.shadows = d.shadows || e.ShadowRoot != nil })
	}
	return c
}

// fast does op on n if it is one of the common ones that only read.
func (d *DOM) fast(op string, n *dom.Node, a []value.Value) (value.Value, bool) {
	switch op {
	case "parentNode":
		return d.wrapper(n.Parent), true
	case "firstChild":
		if len(n.Children) == 0 {
			return value.Smi(0), true
		}
		return d.wrapper(n.Children[0]), true
	case "lastChild":
		if len(n.Children) == 0 {
			return value.Smi(0), true
		}
		return d.wrapper(n.Children[len(n.Children)-1]), true
	case "nextSibling":
		return d.wrapper(d.sibling(n, 1, false)), true
	case "prevSibling":
		return d.wrapper(d.sibling(n, -1, false)), true
	case "nextElement":
		return d.wrapper(d.sibling(n, 1, true)), true
	case "prevElement":
		return d.wrapper(d.sibling(n, -1, true)), true
	case "firstElement":
		for _, c := range n.Children {
			if c.Type == dom.TypeElement {
				return d.wrapper(c), true
			}
		}
		return value.Smi(0), true
	case "lastElement":
		for _, c := range slices.Backward(n.Children) {
			if c.Type == dom.TypeElement {
				return d.wrapper(c), true
			}
		}
		return value.Smi(0), true
	case "walk": // the next one of some types after n, up to the end of a root
		if len(a) == 2 && a[0].Kind() == value.KindSmi && a[1].Kind() == value.KindSmi {
			return d.wrapper(d.nextOf(n, d.Node(int(a[0].Int())), int(a[1].Int()))), true
		}
	case "top": // of the tree that n is in
		for n.Parent != nil {
			n = n.Parent
		}
		return d.wrapper(n), true
	case "owner":
		return d.wrapper(d.owner(n.Document())), true
	case "connected":
		return value.FromBool(d.shown(n)), true
	case "isConnected":
		return value.FromBool(n.ShadowRootNode().Type == dom.TypeDocument), true
	case "count":
		return value.Smi(int32(len(n.Children))), true
	case "data":
		return value.FromString(n.Text), true
	case "contains":
		if len(a) == 1 && a[0].Kind() == value.KindSmi {
			return value.FromBool(n.Contains(d.Node(int(a[0].Int())))), true
		}
	case "getAttr", "hasAttr":
		if len(a) != 1 || a[0].Kind() != value.KindString {
			return value.Value{}, false
		}
		k := attrKey(n, a[0].Str())
		v, has := n.Marked(k)
		if op == "hasAttr" {
			return value.FromBool(has), true
		}
		if !has {
			return value.Null(), true
		}
		return value.FromString(v), true
	case "attrCount":
		return value.Smi(int32(n.MarkedCount())), true
	case "attrAt": // the name of one, or null
		if len(a) == 1 && a[0].Kind() == value.KindSmi {
			if l, i := n.MarkedNames(), int(a[0].Int()); i >= 0 && i < len(l) {
				return value.FromString(l[i]), true
			}
			return value.Null(), true
		}
	case "newElement": // of the document n, which isn't XML: with a tag in small letters
		if len(a) == 1 && a[0].Kind() == value.KindString && d.Made == nil && a[0].Str() != "selectedcontent" {
			return d.wrapper(dom.NewElement(d.owner(n), a[0].Str())), true
		}
		return value.Smi(0), true
	case "copyFor": // a copy of n for a document, or that and what "customs" gives of it
		if len(a) != 3 || a[0].Kind() != value.KindSmi {
			break
		}
		c := d.copy(n, a[1].Truthy())
		c.Adopt(d.owner(d.Node(int(a[0].Int()))))
		if d.Made != nil {
			c.Walk(d.Made)
		}
		var customs []any
		if a[2].Truthy() {
			customs = d.arrivals(nil, c, false, true)
		}
		w := d.wrapper(c)
		if len(customs) == 0 {
			return w, true
		}
		l := make([]value.Value, 1, len(customs)+1)
		l[0] = w
		for _, x := range customs {
			if s, ok := x.(string); ok {
				l = append(l, value.FromString(s))
			} else {
				l = append(l, value.Smi(int32(x.(int))))
			}
		}
		return value.FromArray(value.NewArray(l, nil)), true
	case "newText", "newComment", "newFragment":
		if len(a) != 1 || a[0].Kind() != value.KindString || d.Made != nil {
			return value.Smi(0), true
		}
		c := &dom.Node{Type: dom.TypeText, Text: a[0].Str(), Owner: d.owner(n)}
		switch op {
		case "newComment":
			c.Type = dom.TypeComment
		case "newFragment":
			c.Type = dom.TypeFragment
		}
		return d.wrapper(c), true
	case "eventPath":
		return value.FromArray(value.NewArray(d.eventPath(n, len(a) == 1 && a[0].Truthy()), nil)), true
	case "odd": // there are attributes with namespaces in their keys (newKey)
		d.odd = true
		return value.Undefined(), true
	case "slotOf":
		if s := n.AssignedSlot(); s != nil {
			return d.wrapper(s), true
		}
		return value.Null(), true
	case "classPlain": // what to do and the word: 1 for yes and 2 for a change, or null if the method has to
		if len(a) != 2 || a[0].Kind() != value.KindString || a[1].Kind() != value.KindString || !d.quiet() || n.Type != dom.TypeElement {
			return value.Null(), true
		}
		tok := a[1].Str()
		if tok == "" || strings.ContainsAny(tok, " \t\n\f\r") {
			return value.Null(), true
		}
		l, cop := d.heard(n, "class"), a[0].Str()
		if has := l != nil && dom.HasClassWord(n.Get("class"), tok); has && cop == "on" || !has && cop == "off" || cop == "remove" && !n.HasAttr("class") {
			l = nil // the attribute stays as it is
		}
		yes, changed := d.classOp(n, cop, tok)
		out := int32(0)
		if yes {
			out = 1
		}
		if changed {
			out |= 2
		}
		if l != nil {
			l[1] = value.Smi(out) // in place of the name
			return value.FromArray(value.NewArray(l, nil)), true
		}
		return value.Smi(out), true
	case "setPlain", "dropPlain":
		return d.shortAttr(op, n, a), true
	case "putPlain", "takePlain", "textPlain":
		return value.FromBool(d.short(op, n, a)), true
	case "watched":
		if len(a) == 1 && a[0].Kind() == value.KindSmi {
			return value.FromBool(d.watcher(n, n, uint8(a[0].Int())) != nil), true
		}
	}
	return value.Value{}, false
}

// eventPath is where an event at n goes, for __eventPath in the prelude: the number of nodes,
// the nodes, for each the number of the tree that it is in, for each the place of the node that
// is the target there, the roots of the trees and for each the number of the tree that its host
// is in, or -1.
func (d *DOM) eventPath(n *dom.Node, composed bool) []value.Value {
	var path, roots []*dom.Node
	var in, up []int32
	tree := func(n *dom.Node) int32 {
		root := n.Root()
		if i := slices.Index(roots, root); i >= 0 {
			return int32(i)
		}
		first := len(roots)
		for r := root; r != nil; r = r.ShadowHost.Root() {
			if i := slices.Index(roots, r); i >= 0 {
				up[len(up)-1] = int32(i)
				break
			}
			if len(roots) > first {
				up[len(up)-1] = int32(len(roots))
			}
			roots, up = append(roots, r), append(up, -1)
			if r.ShadowHost == nil {
				break
			}
		}
		return int32(first)
	}
	first := n.Root()
	for at := n; at != nil; {
		path, in = append(path, at), append(in, tree(at))
		switch {
		case at.ShadowHost != nil && !composed && at == first:
			at = nil
		case at.ShadowHost != nil:
			at = at.ShadowHost
		default:
			next := at.Parent
			if next != nil && next.ShadowRoot != nil {
				if s := at.AssignedSlot(); s != nil {
					next = s
				}
			}
			at = next
		}
	}
	out := make([]value.Value, 0, 1+3*len(path)+2*len(roots))
	out = append(out, value.Smi(int32(len(path))))
	for _, n := range path {
		out = append(out, d.wrapper(n))
	}
	for _, i := range in {
		out = append(out, value.Smi(i))
	}
	last := 0
	for i, t := range in {
		for t >= 0 && t != in[last] {
			t = up[t]
		}
		if t < 0 { // outside of the tree with the target so far
			last = i
		}
		out = append(out, value.Smi(int32(last)))
	}
	for _, r := range roots {
		out = append(out, d.wrapper(r))
	}
	for _, i := range up {
		out = append(out, value.Smi(i))
	}
	return out
}

// Parsed has add put kids into parent, next to each other, which is what the parser of
// the document does while scripts run, and lets scripts know.
func (d *DOM) Parsed(parent *dom.Node, kids []*dom.Node, add func() bool) {
	id := d.ID(parent)
	_, _ = d.r.Call("__stale", id)
	if !add() {
		return
	}
	d.learn(&dom.Node{Children: kids})
	for _, k := range kids {
		k.Walk(func(n *dom.Node) { d.shadows = d.shadows || n.ShadowRoot != nil })
	}
	d.invalidateIdx()
	d.changedIn(parent)
	d.came(kids)
	end := 0
	for i, k := range slices.Backward(parent.Children) {
		if k == kids[len(kids)-1] {
			end = i + 1
			break
		}
	}
	_, _ = d.r.Call("__came", id, min(end, len(kids)), end)
}

// ParsedPiece is Parsed for what else the parser does to a document.
func (d *DOM) ParsedPiece(p dom.Piece) {
	id := d.ID(p.Parent)
	if p.Kids == nil {
		_, _ = d.r.Call("__stale", id)
		old := p.Parent.Text
		p.Add()
		d.learn(&dom.Node{Children: []*dom.Node{p.Parent}})
		d.invalidateIdx()
		d.changedIn(p.Parent)
		if p.Attrs == nil {
			_, _ = d.r.Call("__grew", id, old)
		}
		return
	}
	was := map[*dom.Node]*dom.Node{}
	for _, k := range p.Kids {
		if p.Moved && k.Parent != nil {
			was[k] = k.Parent
			_, _ = d.r.Call("__stale", d.ID(k.Parent))
		}
	}
	d.Parsed(p.Parent, p.Kids, func() bool {
		p.Add()
		return p.Kids[len(p.Kids)-1].Parent == p.Parent
	})
	for k, old := range was {
		d.changedIn(old)
		_, _ = d.r.Call("__left", d.ID(old), d.ID(k))
	}
}
