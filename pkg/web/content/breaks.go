package content

import "godeep/pkg/web/dom"

// breaks are what the developer tools want to hear before it happens, to have a script pause there.
type breaks struct {
	change  func(what string, n *dom.Node)
	event   func(name, target string) (after func())
	request func(url string)
}

// BreakOn has the page call change before a script changes the tree (js.DOM.Before says
// how), event before a listener is called for an
// event at a target, and what that returns, if anything, once the listener is through, and request before a script's request goes out. Each may be nil.
func (p *Page) BreakOn(change func(what string, n *dom.Node), event func(name, target string) (after func()), request func(url string)) {
	was := p.breaks.event != nil
	p.breaks = breaks{change, event, request}
	p.setBreaks(was)
}

// setBreaks tells the scripts of p.breaks. They needn't have been told before if was isn't set.
func (p *Page) setBreaks(was bool) {
	if p.JSDOM == nil || p.Runtime == nil {
		return
	}
	p.JSDOM.Before = p.breaks.change
	if on := p.breaks.event != nil; on || was {
		_, _ = p.Runtime.Call("__breakEvents", on)
	}
}
