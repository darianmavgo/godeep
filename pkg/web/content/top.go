package content

import (
	"strings"

	"godeep/pkg/web/dom"
)

// modal is the dialog that blocks the rest of the page, or nil.
func (p *Page) modal() (top *dom.Node) {
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n.State&dom.Modal != 0 && (top == nil || n.Top > top.Top) {
			top = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
	return top
}

// escape closes the dialog or the popover that is on top, if there is one.
func (p *Page) escape() bool {
	if p.Runtime == nil || p.JSDOM == nil {
		return false
	}
	v, _ := p.Runtime.Call("__escape")
	p.ConsumeDOMChanged()
	return v == true
}

// closeByForm closes the dialog around a form whose method is dialog, which is
// all that sending that does.
func (p *Page) closeByForm(form, submitter *dom.Node) bool {
	method := ""
	if submitter != nil {
		method = submitter.Get("formmethod")
	}
	if method == "" {
		method = form.Get("method")
	}
	if !strings.EqualFold(strings.TrimSpace(method), "dialog") {
		return false
	}
	for n := form; n != nil; n = n.Up() {
		if n.Tag != "dialog" || !n.HasAttr("open") {
			continue
		}
		if p.Runtime == nil || p.JSDOM == nil {
			n.RemoveAttr("open")
			p.Changed()
			return true
		}
		id := 0
		if submitter != nil {
			id = p.JSDOM.ID(submitter)
		}
		_, _ = p.Runtime.Call("__closeByForm", p.JSDOM.ID(n), id)
		p.ConsumeDOMChanged()
		break
	}
	return true
}
