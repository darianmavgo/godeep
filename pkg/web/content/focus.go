package content

import "godeep/pkg/web/dom"

// FocusedByScript is the element the page's scripts see as focused, nil when
// there is none: a script moves it with focus().
func (p *Page) FocusedByScript() *dom.Node {
	if p == nil || p.Runtime == nil || p.JSDOM == nil {
		return nil
	}
	id, err := p.Runtime.Call("__focusedID")
	if err != nil {
		return nil
	}
	if n := toIntAny(id); n > 0 {
		return p.JSDOM.Node(n)
	}
	return nil
}

// autofocuses reports whether something in doc asks for the focus. The page's
// scripting gives it (__autofocus), also where the page has no script.
func autofocuses(doc *dom.Node) (yes bool) {
	doc.Walk(func(n *dom.Node) { yes = yes || n.Type == dom.TypeElement && n.HasAttr("autofocus") })
	return yes
}
