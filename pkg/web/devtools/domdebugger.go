package devtools

import (
	"errors"
	"strings"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// DOMDebugger is the breakpoints on changes of the tree, on events and on requests, as in
// Blink's InspectorDOMDebuggerAgent. Debugger does the pausing: see Session.Pause.

func init() { Register("DOMDebugger", newBreaks) }

type breaker struct {
	s *Session
	t *Nodes

	nodes  map[*dom.Node]map[string]bool // the kinds of breakpoints by their nodes
	events map[string]bool               // by name and target: click$$div, or * for all
	urls   []string                      // parts of addresses
	all    bool                          // each request
	csp    map[string]bool
	on     map[*content.Page]bool // the pages that were told
}

const (
	subtree = "subtree-modified"
	attrs   = "attribute-modified"
	removal = "node-removed"
)

func newBreaks(s *Session) Part {
	b := &breaker{s: s, t: s.Nodes()}
	b.clear()
	return Part{
		Commands: Commands{
			"setDOMBreakpoint":              b.node(true),
			"removeDOMBreakpoint":           b.node(false),
			"setEventListenerBreakpoint":    b.event(true),
			"removeEventListenerBreakpoint": b.event(false),
			"setXHRBreakpoint":              b.request(true),
			"removeXHRBreakpoint":           b.request(false),
			"setBreakOnCSPViolation":        b.violation,
			"getEventListeners":             b.listeners,
		},
		Page: func(*content.Page) {
			clear(b.nodes)
			clear(b.on)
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
	if b.on == nil {
		b.on = map[*content.Page]bool{}
	}
}

// tell has the pages of the tab say what there is a breakpoint for, and no more than that.
func (b *breaker) tell() {
	var change func(string, *dom.Node)
	var event func(string, string)
	if len(b.nodes) > 0 {
		change = b.change
	}
	if len(b.events) > 0 {
		event = b.hears
	}
	var request func(string)
	if b.all || len(b.urls) > 0 {
		request = b.requests
	}
	on := change != nil || event != nil || request != nil
	if !on && len(b.on) == 0 || b.s.page == nil {
		return
	}
	var add func(p *content.Page)
	add = func(p *content.Page) {
		if on || b.on[p] {
			p.BreakOn(change, event, request)
		}
		if on {
			b.on[p] = true
		} else {
			delete(b.on, p)
		}
		p.Frames(func(_ *dom.Node, sub *content.Page) { add(sub) })
	}
	add(b.s.page)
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
			return nil, &Error{Code: invalidParams, Message: "Invalid violation type"}
		}
		b.csp[k] = true
	}
	return nil, nil
}

// pause has the script that runs pause, if there is a debugger.
func (b *breaker) pause(reason string, data map[string]any) {
	if b.s.Pause != nil {
		b.s.Pause(reason, data)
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
	inside := func(at, target *dom.Node, insertion bool) {
		if at != nil {
			b.pause("DOM", map[string]any{"type": subtree, "nodeId": b.t.Known(at), "targetNodeId": b.t.Push(target), "insertion": insertion})
		}
	}
	switch what {
	case "attr":
		if b.nodes[n][attrs] {
			b.pause("DOM", map[string]any{"type": attrs, "nodeId": b.t.Known(n)})
		}
	case "insert":
		inside(b.under(n), n, true)
	case "data":
		inside(b.under(b.t.up(n)), n, false)
	case "remove":
		if b.nodes[n][removal] {
			b.pause("DOM", map[string]any{"type": removal, "nodeId": b.t.Known(n)})
		} else {
			inside(b.under(b.t.up(n)), n, false)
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

// hears is told before a listener is called.
func (b *breaker) hears(name, target string) {
	if (b.events[eventKey(name, "")] || b.events[eventKey(name, target)]) && b.s.PauseNext != nil {
		b.s.PauseNext("EventListener", map[string]any{"eventName": "listener:" + name, "targetName": target})
	}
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
		b.pause("XHR", map[string]any{"breakpointURL": at, "url": url})
	}
}
