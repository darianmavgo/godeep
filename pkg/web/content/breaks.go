package content

import (
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/v8"
)

// Breaks are what the developer tools want to hear of, to have a script pause there. Each
// may be nil.
type Breaks struct {
	// Change is called before a script changes the tree (js.DOM.Before says how).
	Change func(what string, n *dom.Node)
	// Event is called before a listener is, for an event at a target. What it returns, if
	// anything, is called once the listener is through.
	Event func(name, target string) (after func())
	// Request is called before a script's request goes out.
	Request func(url string)
	// Place is called where a script does something else that it can be stopped at, by
	// Chromium's names (InspectorEventBreakpointsAgent). Before a function that the browser
	// calls (setTimeout.callback) and before a script (scriptFirstStatement) it may return
	// what is to be called after that. rule is the policy that stands against a script.
	Place func(name, rule string) (after func())
	// Violation is called when a script has done what a policy for Trusted Types is against,
	// by the kind that Chromium's DOMDebugger.CSPViolationType has.
	Violation func(kind string)
	// Made is called with the nodes that a script has just made.
	Made func(*dom.Node)
}

// BreakOn sets what the page tells of.
func (p *Page) BreakOn(b Breaks) {
	was := p.breaks
	p.breaks = b
	p.setBreaks(was)
}

// setBreaks tells the scripts of p.breaks. was is what they know.
func (p *Page) setBreaks(was Breaks) {
	if p.JSDOM == nil || p.Runtime == nil {
		return
	}
	p.JSDOM.Before, p.JSDOM.Made = p.breaks.Change, p.breaks.Made
	if on := p.breaks.Event != nil; on || was.Event != nil {
		_, _ = p.Runtime.Call("__breakEvents", on)
	}
	if on := p.breaks.Place != nil; on || was.Place != nil {
		_, _ = p.Runtime.Call("__breakPlaces", on)
	}
}

// against tells of what a policy for Trusted Types was asked, once that is reported.
func (p *Page) against(kind string, blocked *fetch.Violation, seen []*fetch.Violation) {
	if p.breaks.Violation != nil && (blocked != nil || len(seen) > 0) {
		p.breaks.Violation(kind)
	}
}

// tasks are what led to something that comes later for a node, for the call stacks of the
// developer tools. It is empty unless they want to know.
type tasks map[*dom.Node]*v8.Task

// note has the script that runs lead to what is called name, unless one has already.
func (t *tasks) note(p *Page, n *dom.Node, name string) {
	if p.Runtime == nil || (*t)[n] != nil {
		return
	}
	if x := p.Runtime.V8().Schedule(name, false); x != nil {
		if *t == nil {
			*t = tasks{}
		}
		(*t)[n] = x
	}
}

// run does fn, which is what was noted for n, if anything was.
func (t tasks) run(p *Page, n *dom.Node, fn func()) {
	x := t[n]
	if x == nil {
		fn()
		return
	}
	delete(t, n)
	p.Runtime.V8().Run(x, fn)
}

// stopsAt tells of a place that a script can be stopped at. after may be called always.
func (p *Page) stopsAt(name, rule string) (after func()) {
	if p.breaks.Place != nil {
		if after = p.breaks.Place(name, rule); after != nil {
			return after
		}
	}
	return func() {}
}
