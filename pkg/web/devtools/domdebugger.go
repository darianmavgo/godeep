package devtools

import (
	"errors"
	"strings"
	"weak"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// DOMDebugger is the breakpoints on changes of the tree, on events and on requests, as in
// Blink's InspectorDOMDebuggerAgent. Debugger does the pausing: see pause.go.

func init() {
	Register("DOMDebugger", newBreaks)
	Register("EventBreakpoints", newPlaces)
}

type breaker struct {
	s *Session
	t *Nodes

	nodes    map[*dom.Node]map[string]bool // the kinds of breakpoints by their nodes
	events   map[string]bool               // by name and target: click$$div, or * for all
	urls     []string                      // parts of addresses
	all      bool                          // each request
	csp      map[string]bool
	places   map[string]bool                       // of EventBreakpoints
	on       map[*content.Page]bool                // the pages that were told
	follow   func()                                // ends watching for frames that come
	stacks   map[weak.Pointer[dom.Node]]*callStack // who made a node; nil if nobody asks
	stacksOn bool
	living   int // how many of them there were after the last look for nodes that are gone
}

const (
	subtree = "subtree-modified"
	attrs   = "attribute-modified"
	removal = "node-removed"
)

// breaker is what DOMDebugger and EventBreakpoints have together.
func (s *Session) breaker() *breaker {
	if s.breaks == nil {
		s.breaks = &breaker{s: s, t: s.Nodes(), places: map[string]bool{}, on: map[*content.Page]bool{}}
		s.breaks.clear()
	}
	return s.breaks
}

func newBreaks(s *Session) Part {
	b := s.breaker()
	return Part{
		Commands: Commands{
			"setDOMBreakpoint":                b.node(true),
			"removeDOMBreakpoint":             b.node(false),
			"setEventListenerBreakpoint":      b.event(true),
			"removeEventListenerBreakpoint":   b.event(false),
			"setXHRBreakpoint":                b.request(true),
			"removeXHRBreakpoint":             b.request(false),
			"setBreakOnCSPViolation":          b.violation,
			"getEventListeners":               b.listeners,
			"setInstrumentationBreakpoint":    b.place(true),
			"removeInstrumentationBreakpoint": b.place(false),
		},
		Page: func(*content.Page) {
			clear(b.nodes)
			clear(b.on)
			clear(b.stacks)
			b.unfollow()
			b.tell()
		},
		Close: func() {
			b.clear()
			b.tell()
		},
	}
}

func (b *breaker) clear() {
	b.nodes, b.events, b.csp = map[*dom.Node]map[string]bool{}, map[string]bool{}, map[string]bool{}
	b.urls, b.all = nil, false
}

// tell has the pages of the tab say what there is a breakpoint for, and no more than that.
func (b *breaker) tell() {
	var to content.Breaks
	if len(b.nodes) > 0 {
		to.Change = b.change
	}
	if len(b.events) > 0 {
		to.Event = b.hears
	}
	if b.all || len(b.urls) > 0 {
		to.Request = b.requests
	}
	if len(b.places) > 0 {
		to.Place = b.reaches
	}
	if len(b.csp) > 0 {
		to.Violation = b.violates
	}
	on := to.Change != nil || to.Event != nil || to.Request != nil || to.Place != nil || to.Violation != nil || b.stacksOn
	if !on && len(b.on) == 0 || b.s.page == nil {
		return
	}
	b.unfollow()
	tell := func(p *content.Page) {
		if b.stacksOn {
			to.Made = func(n *dom.Node) { b.made(p, n) }
		}
		p.BreakOn(to)
	}
	if !on {
		for p := range b.on {
			tell(p)
		}
		clear(b.on)
		return
	}
	tell(b.s.page)
	b.on[b.s.page] = true
	b.follow = b.s.page.WatchEngines(func(p *content.Page, came bool) {
		if delete(b.on, p); came {
			b.on[p] = true
			tell(p)
		}
	})
}

func (b *breaker) unfollow() {
	if b.follow != nil {
		b.follow()
		b.follow = nil
	}
}

func (b *breaker) node(set bool) Command {
	return func(c *Call) (any, error) {
		var in struct {
			ID   int    `json:"nodeId"`
			Type string `json:"type"`
		}
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		n := b.t.Node(in.ID)
		if n == nil {
			return nil, errNoNode
		}
		if in.Type != subtree && in.Type != attrs && in.Type != removal {
			return nil, errors.New("Unknown DOM breakpoint type: " + in.Type)
		}
		if set {
			if b.nodes[n] == nil {
				b.nodes[n] = map[string]bool{}
			}
			b.nodes[n][in.Type] = true
		} else if delete(b.nodes[n], in.Type); len(b.nodes[n]) == 0 {
			delete(b.nodes, n)
		}
		b.tell()
		return nil, nil
	}
}

func (b *breaker) event(set bool) Command {
	return func(c *Call) (any, error) {
		var in struct {
			Event  string `json:"eventName"`
			Target string `json:"targetName"`
		}
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		if in.Event == "" {
			return nil, errors.New("Event name is empty")
		}
		if key := eventKey(in.Event, in.Target); set {
			b.events[key] = true
		} else {
			delete(b.events, key)
		}
		b.tell()
		return nil, nil
	}
}

func eventKey(name, target string) string {
	if target == "" {
		target = "*"
	}
	return name + "$$" + strings.ToLower(target)
}

func (b *breaker) request(set bool) Command {
	return func(c *Call) (any, error) {
		var in struct {
			URL string `json:"url"`
		}
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		if in.URL == "" {
			b.all = set
			b.tell()
			return nil, nil
		}
		l := b.urls[:0:0]
		for _, u := range b.urls {
			if u != in.URL {
				l = append(l, u)
			}
		}
		if b.urls = l; set {
			b.urls = append(b.urls, in.URL)
		}
		b.tell()
		return nil, nil
	}
}

func (b *breaker) violation(c *Call) (any, error) {
	var in struct {
		Types []string `json:"violationTypes"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	clear(b.csp)
	for _, k := range in.Types {
		if k != "trustedtype-sink-violation" && k != "trustedtype-policy-violation" {
			clear(b.csp)
			b.tell()
			return nil, &Error{Code: invalidParams, Message: "Invalid violation type"}
		}
		b.csp[k] = true
	}
	b.tell()
	return nil, nil
}

// violates is told when a policy for Trusted Types was against what a script did.
func (b *breaker) violates(kind string) {
	if b.csp[kind] {
		b.s.BreakProgram("CSPViolation", map[string]any{"violationType": kind})
	}
}

// under is the node with a breakpoint for the tree below it that n is in, or is.
func (b *breaker) under(n *dom.Node) *dom.Node {
	for ; n != nil; n = b.t.up(n) {
		if b.nodes[n][subtree] {
			return n
		}
	}
	return nil
}

// change is told by js.DOM.Before.
func (b *breaker) change(what string, n *dom.Node) {
	if !b.t.on {
		return
	}
	pause := func(params map[string]any) {
		// No script may run while moveBefore is at work.
		if p := b.t.Page(n); p == nil || p.JSDOM == nil || !p.JSDOM.Moves {
			b.s.BreakProgram("DOM", params)
		}
	}
	inside := func(at, target *dom.Node, insertion bool) {
		if at != nil {
			pause(map[string]any{"type": subtree, "nodeId": b.t.Known(at), "targetNodeId": b.t.Push(target), "insertion": insertion})
		}
	}
	switch what {
	case "attr":
		if b.nodes[n][attrs] {
			pause(map[string]any{"type": attrs, "nodeId": b.t.Known(n)})
		}
	case "insert":
		inside(b.under(n), n, true)
	case "data":
		inside(b.under(b.t.up(n)), n, false)
	case "removed":
		clear(b.t.leaving)
	case "remove":
		// Chromium takes it from the tree that the client has first. The parts of it that have a
		// parent, as those, count on their own.
		at := b.under(b.t.up(n))
		if k := b.t.doc[n]; k != nil && (at != nil || b.nodes[n][removal]) && len(b.nodes) > 0 {
			var l []map[string]any
			for _, in := range append([]*bound{k.frame, k.shadow}, k.parts...) {
				if on := b.under(n); in != nil && on != nil {
					l = append(l, map[string]any{"type": subtree, "nodeId": b.t.Known(on), "targetNodeId": in.id, "insertion": false})
				}
			}
			if b.nodes[n][removal] {
				l = append(l, map[string]any{"type": removal, "nodeId": k.id})
			} else {
				l = append(l, map[string]any{"type": subtree, "nodeId": b.t.Known(at), "targetNodeId": k.id, "insertion": false})
			}
			if p := b.t.Page(n); p == nil || p.JSDOM == nil || !p.JSDOM.Moves {
				b.t.leave(k)
			}
			for _, params := range l {
				pause(params)
			}
		}
		// Its breakpoints go with it.
		for k := range b.nodes {
			for up := k; up != nil; up = b.t.up(up) {
				if up == n {
					delete(b.nodes, k)
					break
				}
			}
		}
	}
}

// hears is told before a listener is called, and returns what is to do after it.
func (b *breaker) hears(name, target string) (after func()) {
	if !b.events[eventKey(name, "")] && !b.events[eventKey(name, target)] {
		return nil
	}
	b.s.SchedulePause("EventListener", map[string]any{"eventName": "listener:" + name, "targetName": target})
	return b.s.CancelPause
}

// requests is told before a script's request goes out.
func (b *breaker) requests(url string) {
	at, hit := "", b.all
	for _, u := range b.urls {
		if !hit && strings.Contains(url, u) {
			at, hit = u, true
		}
	}
	if hit {
		b.s.BreakProgram("XHR", map[string]any{"breakpointURL": at, "url": url})
	}
}
