package js

import (
	"slices"
	"weak"

	"godeep/pkg/web/dom"
)

// A selectedcontent in a select that takes one option shows a copy of what is in
// the chosen one (HTML, "the selectedcontent element"). The copies are made by the
// prelude, since scripts can watch that; here is when.
type showing struct {
	sel     weak.Pointer[dom.Node]
	seen    weak.Pointer[dom.Node] // the option that was chosen after the last change
	many    bool                   // it took several then
	pending bool                   // a microtask is to copy
}

type shownState struct {
	any   bool // there is or was a selectedcontent
	asked bool // the prelude wants to hear of the first
	sels  []*showing
	home  map[weak.Pointer[dom.Node]]weak.Pointer[dom.Node] // the select that each showed the option of
	// What has come into which select since the last look.
	options, contents []*dom.Node
}

func isHTML(n *dom.Node, tag string) bool {
	return n.Type == dom.TypeElement && n.Tag == tag && n.NS == ""
}

func (d *DOM) firstShown() {
	if d.filled.any {
		return
	}
	d.filled.any = true
	if d.filled.asked {
		_, _ = d.r.Call("__shows")
	}
}

// selectAround is the select that the selectedcontent c shows the option of, or nil.
func selectAround(c *dom.Node) (sel *dom.Node) {
	for up := c.Parent; up != nil; up = up.Parent {
		switch {
		case isHTML(up, "select"):
			if sel != nil {
				return nil
			}
			sel = up
		case isHTML(up, "option"), isHTML(up, "selectedcontent"):
			return nil
		}
	}
	return sel
}

func shownIn(sel *dom.Node) (l []*dom.Node) {
	sel.Walk(func(n *dom.Node) {
		if isHTML(n, "selectedcontent") && selectAround(n) == sel {
			l = append(l, n)
		}
	})
	return l
}

func (d *DOM) showingOf(sel *dom.Node, make bool) *showing {
	for _, s := range d.filled.sels {
		if s.sel.Value() == sel {
			return s
		}
	}
	if !make {
		return nil
	}
	s := &showing{sel: weak.Make(sel)}
	s.look(sel)
	d.filled.sels = append(d.filled.sels, s)
	return s
}

// look notes what is chosen now, and reports whether that is new.
func (s *showing) look(sel *dom.Node) bool {
	was, many := s.seen, s.many
	s.seen, s.many = weak.Pointer[dom.Node]{}, sel.HasAttr("multiple")
	if !s.many {
		if o := sel.ChosenOption(); o != nil {
			s.seen = weak.Make(o)
		}
	}
	return !s.many && (many || s.seen != was)
}

// cameShown takes note of the options and selectedcontents in nodes.
func (d *DOM) cameShown(nodes []*dom.Node) {
	st := &d.filled
	for _, top := range nodes {
		top.Walk(func(n *dom.Node) {
			if n.Type != dom.TypeElement || n.NS != "" {
				return
			}
			switch n.Tag {
			case "option":
				if sel := dom.SelectOf(n); sel != nil && !slices.Contains(st.options, sel) {
					st.options = append(st.options, sel)
				}
			case "selectedcontent":
				for up := n.Parent; up != nil; up = up.Parent { // also those that may show it later
					if isHTML(up, "select") {
						d.showingOf(up, true)
					}
				}
				sel, key := selectAround(n), weak.Make(n)
				if sel == nil {
					delete(st.home, key)
					return
				}
				if st.home == nil {
					st.home = map[weak.Pointer[dom.Node]]weak.Pointer[dom.Node]{}
				}
				moved := st.home[key] != weak.Make(sel)
				st.home[key] = weak.Make(sel)
				st.contents = append(st.contents, sel)
				if !moved {
					st.contents = append(st.contents, nil) // the one before it isn't new
				}
			}
		})
	}
}

// choices are the selects whose selectedcontents have to be filled after a change
// of the page: at once, and by a microtask. attr is that an attribute has changed,
// move that moveBefore did it.
func (d *DOM) choices(attr, move bool) (now, later []*dom.Node) {
	st := &d.filled
	options, contents := st.options, st.contents
	st.options, st.contents = nil, nil
	came := map[*dom.Node]bool{} // to whether it is new there
	for i, sel := range contents {
		if sel != nil {
			came[sel] = came[sel] || i+1 == len(contents) || contents[i+1] != nil
		}
	}
	st.sels = slices.DeleteFunc(st.sels, func(s *showing) bool { return s.sel.Value() == nil })
	for k := range st.home {
		if k.Value() == nil {
			delete(st.home, k)
		}
	}
	for _, s := range st.sels {
		sel := s.sel.Value()
		if sel == nil {
			continue
		}
		changed := s.look(sel)
		if s.many {
			continue
		}
		isNew, content := came[sel]
		option := slices.Contains(options, sel)
		switch {
		case attr:
			if changed {
				now = append(now, sel)
			}
		case move && (changed || content && isNew):
			later = append(later, sel)
		case move:
		case (content || option) && sel.ShadowRootNode().Type == dom.TypeDocument:
			if content || changed || s.pending {
				now = append(now, sel)
			}
		case changed && !option && !content:
			later = append(later, sel)
		}
	}
	later = slices.DeleteFunc(later, func(sel *dom.Node) bool {
		s := d.showingOf(sel, true)
		was := s.pending
		s.pending = true
		return was
	})
	return now, later
}

// parsedShown are the selects that the parser has added something to, in n.
func (d *DOM) parsedShown(n *dom.Node) (l []*dom.Node) {
	st := &d.filled
	for _, s := range st.sels {
		sel := s.sel.Value()
		if sel != nil && (slices.Contains(st.options, sel) || slices.Contains(st.contents, sel) || sel.Contains(n)) {
			l = append(l, sel)
		}
	}
	st.options, st.contents = nil, nil
	return l
}

func leftOut(n *dom.Node) bool {
	if n.Type != dom.TypeElement {
		return false
	}
	switch n.Tag {
	case "script":
		return n.NS == "" || n.NS == "svg"
	case "frame", "iframe", "embed", "object":
		return n.NS == ""
	}
	return false
}

// choiceCopy is a copy of what is in the chosen option of sel, without what
// loads or runs something.
func (d *DOM) choiceCopy(sel *dom.Node) (l []*dom.Node) {
	o := sel.ChosenOption()
	if o == nil {
		return nil
	}
	for _, k := range o.Children {
		if leftOut(k) {
			continue
		}
		c := k.Clone(true)
		if g, ok := d.host.(givenAttrs); ok {
			g.StylesCopied(k, c)
		}
		var strip func(n *dom.Node)
		strip = func(n *dom.Node) {
			for _, k := range slices.Clone(n.Children) {
				if leftOut(k) {
					k.Remove()
				} else {
					strip(k)
				}
			}
			if n.ShadowRoot != nil {
				d.shadows = true
				strip(n.ShadowRoot)
			}
		}
		strip(c)
		l = append(l, c)
	}
	return l
}

// startShown fills the selectedcontents of a document that no script has seen yet.
func (d *DOM) startShown() {
	if !d.filled.any {
		return
	}
	d.cameShown(d.doc.Children)
	d.filled.options, d.filled.contents = nil, nil
	for _, s := range d.filled.sels {
		sel := s.sel.Value()
		if sel == nil || s.many {
			continue
		}
		for _, c := range shownIn(sel) {
			for _, k := range slices.Clone(c.Children) {
				k.Remove()
			}
			for _, k := range d.choiceCopy(sel) {
				_ = c.InsertBefore(k, nil)
			}
		}
	}
}

// Shows reports whether the document may have a selectedcontent.
func (d *DOM) Shows() bool { return d.filled.any }
