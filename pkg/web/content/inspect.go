package content

import (
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

// What the developer tools (package devtools) ask of a page.

// FramePage is the page that the frame n of p shows, nil if it has none.
func (p *Page) FramePage(n *dom.Node) *Page {
	f := p.frames[n]
	switch {
	case f == nil:
		return nil
	case f.page != nil:
		return f.page
	}
	return f.live
}

// Frames calls fn for the frames of p that show a page, in no order.
func (p *Page) Frames(fn func(n *dom.Node, sub *Page)) {
	for n := range p.frames {
		if sub := p.FramePage(n); sub != nil {
			fn(n, sub)
		}
	}
}

// BaseURL is what addresses in the document are relative to.
func (p *Page) BaseURL() string {
	if p.Base != nil {
		return p.Base.String()
	}
	return p.URL
}

// Parts are the pseudo-elements that n has now, in the order of the tree.
func (p *Page) Parts(n *dom.Node) (tags []string) {
	p.settleStyles(n)
	st := p.Styles[n]
	if st == nil {
		return nil
	}
	if st.Before != nil {
		tags = append(tags, "::before")
	}
	if st.After != nil {
		tags = append(tags, "::after")
	}
	if layout.HasMarker(st) {
		tags = append(tags, "::marker")
	}
	if st.Behind != nil && n.Top != 0 {
		tags = append(tags, "::backdrop")
	}
	return tags
}

// Address is the document's URL, as scripts see it.
func (p *Page) Address() string {
	switch {
	case p.srcdoc:
		return aboutSrcdoc
	case p.blank:
		return aboutBlank
	}
	return p.URL
}

// Scrolls reports whether the person can scroll n, a box or the document.
func (p *Page) Scrolls(n *dom.Node) bool {
	x, y := true, true
	if n == p.Doc {
		p.boxIndex()
		x, y = p.windowScrolls()
	} else if n.Type != dom.TypeElement {
		return false
	} else if _, x, y = p.boxIndex().Box(n).Scrollable(); !x && !y {
		return false
	}
	_, can, ok := p.scrolledTo(n)
	return ok && (x && can[1][0] > can[0][0] || y && can[1][1] > can[0][1])
}

// windowScrolls reports whether the person may scroll the window each way: the root
// element or the body can be against it.
func (p *Page) windowScrolls() (x, y bool) {
	x, y = true, true
	for _, n := range []*dom.Node{p.Doc.First("html"), p.Doc.First("body")} {
		st := p.Styles[n]
		if n == nil || st == nil {
			continue
		}
		if st.OverflowX != "visible" && st.OverflowX != "" || st.OverflowY != "visible" && st.OverflowY != "" {
			no := func(v string) bool { return v == "hidden" || v == "clip" }
			return !no(st.OverflowX), !no(st.OverflowY)
		}
	}
	return x, y
}

// Watch has fn called when the page may have become another: its tree, its styles or
// what its frames show. fn is called often and on the goroutine that has the page, in the
// middle of its work, so it must only note that. Each key has one fn; nil ends it.
func (p *Page) Watch(key any, fn func()) {
	if fn == nil {
		delete(p.watchers, key)
		return
	}
	if p.watchers == nil {
		p.watchers = map[any]func(){}
	}
	p.watchers[key] = fn
}

func (p *Page) tellWatchers() {
	for _, fn := range p.watchers {
		fn()
	}
}
