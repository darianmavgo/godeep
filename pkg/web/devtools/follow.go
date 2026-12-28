package devtools

import (
	"slices"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// The client is told of what changes in the part of the tree that it knows. Blink
// tells of each change as it is made. Here the tree is compared with what the client
// was told, after the work of the page that changed it: whatever changed it, a script, the
// parser or the person, the client ends up with the same tree.

// watch has the pages looked at again after they change.
func (t *Nodes) watch() {
	if t.s.page == nil {
		return
	}
	clear(t.pages) // frames may have come or gone
	t.Page(t.s.page.Doc)
	for _, p := range t.pages {
		p.Watch(t, t.changed)
	}
}

func (t *Nodes) unwatch() {
	for _, p := range t.pages {
		p.Watch(t, nil)
	}
	if p := t.s.page; p != nil {
		p.Watch(t, nil)
	}
}

func (t *Nodes) changed() {
	if t.waits || t.inside {
		return
	}
	t.waits = true
	t.s.target.Do(func(*content.Page) {
		t.waits = false
		if !t.s.over {
			t.s.guard("DOM", t.Follow)
		}
	})
}

// Follow tells the client of what has changed in the tree since it was told last.
// Commands that change the tree call it before they answer.
func (t *Nodes) Follow() {
	if t.s.page == nil || !t.on {
		return
	}
	root := t.doc[t.s.page.Doc]
	if root == nil {
		return
	}
	t.inside = true
	defer func() { t.inside = false }()
	t.watch()
	t.layers(true)
	t.gone(root)
	t.come(root)
	t.layers(false)
	for _, b := range t.filled { // Chromium finds this out last
		t.s.Event("DOM.distributedNodesUpdated", map[string]any{"insertionPointId": b.id, "distributedNodes": b.slots})
	}
	t.filled = nil
	if len(t.restyled) > 0 {
		t.s.Event("DOM.inlineStyleInvalidated", map[string]any{"nodeIds": t.restyled})
		t.restyled = nil
	}
}

// tell is Follow for all clients of the page, this one first. moved is a node that has gone
// elsewhere, if one has.
func (t *Nodes) tell(moved *dom.Node) {
	follow := func(t *Nodes) {
		t.moved = moved
		t.Follow()
		t.moved = nil
	}
	follow(t)
	if h := t.s.shared.Load(); h != nil {
		for _, s := range slices.Clone(h.sessions) {
			if o := s.nodes; o != nil && o != t && !o.editing && !o.inside && !s.over {
				s.guard("DOM", func() { follow(o) })
			}
		}
	}
}

// now are the children that the client should have of b.
func (t *Nodes) now(b *bound) []*dom.Node {
	l := make([]*dom.Node, 0, len(b.n.Children))
	for _, c := range b.n.Children {
		if k := b.in[c]; !t.leaving[c] && (!t.blank(c) || k != nil && k.text == c.Text) { // the only one is told of even so
			l = append(l, c)
		}
	}
	return l
}

// each calls fn for what is in b.
func (b *bound) each(fn func(*bound)) {
	for _, l := range [][]*bound{{b.shadow, b.frame, b.content}, b.kids} {
		for _, k := range l {
			if k != nil {
				fn(k)
			}
		}
	}
}

// layers tells of the top layer: once for each element and each backdrop that has come to it,
// if came, or else that has left it.
func (t *Nodes) layers(came bool) {
	now := t.topNow()
	from, in := t.over, now
	if came {
		from, in = now, t.over
	}
	for _, n := range from {
		if !slices.Contains(in, n) && !(came && n.Tag == "::backdrop") { // the backdrop is told of with the element that it is
			t.s.Event("DOM.topLayerElementsUpdated", nil)
		}
	}
	if !came {
		t.over = now
	}
}

// gone tells of what is in b no more. Something that is elsewhere now has gone first,
// and is told of anew there.
func (t *Nodes) gone(b *bound) {
	if b.asked {
		at := map[*dom.Node]int{}
		for i, c := range t.now(b) {
			at[c] = i + 1
		}
		stay := inOrder(b.kids, func(k *bound) int {
			if !t.sameFrame(k) || k.n == t.moved {
				return 0
			}
			return at[k.n]
		})
		b.kids = slices.DeleteFunc(b.kids, func(k *bound) bool {
			if stay[k] {
				return false
			}
			t.s.Event("DOM.childNodeRemoved", map[string]int{"parentNodeId": b.id, "nodeId": k.id})
			t.unbind(k)
			return true
		})
	}
	if b.shadow != nil && b.shadow.n != t.shadowOf(b.n) {
		t.s.Event("DOM.shadowRootPopped", map[string]int{"hostId": b.id, "rootId": b.shadow.id})
		t.unbind(b.shadow)
		b.shadow = nil
	}
	b.each(t.gone)
}

// leave tells the client that b is gone, before it is.
func (t *Nodes) leave(b *bound) {
	t.Follow() // the script may have changed more before
	if t.byID[b.id] != b {
		return
	}
	if t.leaving == nil {
		t.leaving = map[*dom.Node]bool{}
	}
	t.leaving[b.n] = true
	t.Follow()
}

// sameFrame reports whether b shows the document that the client knows of it, or
// is about to show another: Follow is called again then.
func (t *Nodes) sameFrame(b *bound) bool {
	if p := t.Page(b.n); b.frame != nil && p != nil && p.FrameArrives(b.n) {
		return true
	}
	doc := t.frameDoc(b.n)
	return b.apart == t.apart(b.n) && (b.frame == nil && doc == nil || b.frame != nil && b.frame.n == doc)
}

// inOrder is a longest part of l whose places grow. Those with the place 0 are not in it.
func inOrder(l []*bound, place func(*bound) int) map[*bound]bool {
	type link struct {
		k    *bound
		at   int
		prev *link
	}
	var ends []*link // of the best parts of each length, less by one
	for _, k := range l {
		at := place(k)
		if at == 0 {
			continue
		}
		i, _ := slices.BinarySearchFunc(ends, at, func(e *link, at int) int { return e.at - at })
		one := &link{k: k, at: at}
		if i > 0 {
			one.prev = ends[i-1]
		}
		if i == len(ends) {
			ends = append(ends, one)
		} else {
			ends[i] = one
		}
	}
	in := map[*bound]bool{}
	if len(ends) > 0 {
		for e := ends[len(ends)-1]; e != nil; e = e.prev {
			in[e.k] = true
		}
	}
	return in
}

// come tells of what is new in b.
func (t *Nodes) come(b *bound) {
	switch b.n.Type {
	case dom.TypeText, dom.TypeComment:
		if b.text != b.n.Text {
			b.text = b.n.Text
			t.s.Event("DOM.characterDataModified", map[string]any{"nodeId": b.id, "characterData": b.text})
		}
		return
	case dom.TypeElement:
		if starts := t.starts(b.n); starts && !b.starts {
			b.starts = true
			t.s.Event("DOM.affectedByStartingStylesFlagUpdated", map[string]any{"nodeId": b.id, "affectedByStartingStyles": true})
		}
		if pseudoType[b.n.Tag] != "" {
			return
		}
		t.attrs(b)
	}
	if !holds(b.n) {
		return
	}
	if b.n.Type == dom.TypeDocument || b.n.ShadowHost != nil {
		if now := t.adopted(b.n); !slices.Equal(now, b.sheets) {
			b.sheets = now
			t.s.Event("DOM.adoptedStyleSheetsModified", map[string]any{"nodeId": b.id, "adoptedStyleSheets": now})
		}
	}
	if !b.asked {
		if count := len(t.inner(b.n)); count != b.count {
			b.count = count
			t.s.Event("DOM.childNodeCountUpdated", map[string]int{"nodeId": b.id, "childNodeCount": count})
		}
	} else {
		var l []*bound
		last := 0
		for _, c := range t.now(b) {
			k := b.in[c]
			if k == nil {
				t.inserts = true
				v := t.build(c, 0, false, b.in, nil)
				t.inserts = false
				k = b.in[c]
				t.s.Event("DOM.childNodeInserted", map[string]any{"parentNodeId": b.id, "previousNodeId": last, "node": v})
			}
			l, last = append(l, k), k.id
		}
		b.kids, b.count = l, len(l)
	}
	if root := t.shadowOf(b.n); root != nil && b.shadow == nil {
		t.children(b, 1, false)
		v := t.build(root, 0, false, b.in, nil)
		b.shadow = b.in[root]
		t.s.Event("DOM.shadowRootPushed", map[string]any{"hostId": b.id, "root": v})
	}
	if b.n.Type == dom.TypeElement {
		has := t.pseudos(b.n)
		b.parts = slices.DeleteFunc(b.parts, func(k *bound) bool {
			if slices.Contains(has, k.n) {
				return false
			}
			t.unbind(k)
			t.s.Event("DOM.pseudoElementRemoved", map[string]int{"parentId": b.id, "pseudoElementId": k.id})
			return true
		})
		for _, part := range has {
			if b.in[part] == nil {
				t.children(b, 1, false)
				v := t.build(part, 0, false, b.in, nil)
				b.parts = append(b.parts, b.in[part])
				if part.Tag == "::backdrop" {
					t.s.Event("DOM.topLayerElementsUpdated", nil)
				}
				t.s.Event("DOM.pseudoElementAdded", map[string]any{"parentId": b.id, "pseudoElement": v})
			}
		}
		if b.slots != nil {
			if now := t.distributed(b.n); !slices.Equal(now, b.slots) {
				b.slots = now
				t.filled = append(t.filled, b)
			}
		}
	}
	if p := t.Page(b.n); p != nil && !t.editing { // that is found out with the next picture
		if moves := p.Scrolls(b.n); moves != b.moves {
			b.moves = moves
			t.s.Event("DOM.scrollableFlagUpdated", map[string]any{"nodeId": b.id, "isScrollable": moves})
		}
	}
	b.each(t.come)
}

// attrs tells of attributes that have changed.
func (t *Nodes) attrs(b *bound) {
	if len(b.attrs) == 0 && len(b.n.Attr) == 0 {
		return
	}
	now := attributes(b.n)
	if slices.Equal(now, b.attrs) {
		return
	}
	was := map[string]string{}
	for i := 0; i < len(b.attrs); i += 2 {
		was[b.attrs[i]] = b.attrs[i+1]
	}
	for i := 0; i < len(b.attrs); i += 2 {
		if _, ok := b.n.Marked(b.attrs[i]); !ok {
			t.s.Event("DOM.attributeRemoved", map[string]any{"nodeId": b.id, "name": b.attrs[i]})
		}
	}
	for i := 0; i < len(now); i += 2 {
		if now[i] == "style" && inUA(b.n) != nil {
			continue // Chromium sets it property by property
		}
		if v, ok := was[now[i]]; !ok || v != now[i+1] {
			t.s.Event("DOM.attributeModified", map[string]any{"nodeId": b.id, "name": now[i], "value": now[i+1]})
		}
	}
	b.attrs = now
	if was["style"] != b.n.Get("style") {
		t.restyled = append(t.restyled, b.id)
	}
	for _, fn := range t.OnAttributes {
		fn(b.n)
	}
}

// Ran tells the client of what a script has changed that it had run, before it gets the
// outcome.
func (t *Nodes) Ran() {
	for _, fn := range t.OnRan {
		fn()
	}
	if !t.on || t.editing || t.inside {
		return
	}
	t.editing = true
	defer func() {
		t.editing = false
		t.changed() // for what was left out
	}()
	t.tell(nil)
}
