package content

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
)

// portHub has the message ports of a tab (MessagePort) whose two ends may be in
// different runtimes: the page, its frames and its workers.
type portHub struct {
	mu     sync.Mutex
	last   int
	ports  map[int]*portEnd
	shared map[string]*worker // by origin, address and name
	media  map[int]*worker    // whose MediaSource a MediaSourceHandle is for, until it plays
}

type portEnd struct {
	id    int
	other *portEnd // nil: closed
	home  *Page    // where its MessagePort is, nil on the way
	open  bool     // it has been started
	queue []portMessage
}

type portMessage struct {
	data string
	led  *v8.Sent
}

func newPortHub() *portHub { return &portHub{ports: map[int]*portEnd{}, shared: map[string]*worker{}} }

func (h *portHub) pair() (a, b int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	x, y := &portEnd{id: h.last + 1}, &portEnd{id: h.last + 2}
	h.last += 2
	x.other, y.other = y, x
	h.ports[x.id], h.ports[y.id] = x, y
	return x.id, y.id
}

// send delivers what waits for e, if it can. It is called with mu held.
func (h *portHub) send(e *portEnd) {
	p := e.home
	if p == nil || !e.open {
		return
	}
	for _, m := range e.queue {
		p.post(func() {
			h.mu.Lock()
			if e.home != p { // it has gone on
				e.queue = append(e.queue, m)
				h.send(e)
				h.mu.Unlock()
				return
			}
			h.mu.Unlock()
			p.Runtime.V8().LedBy(m.led, func() { _, _ = p.Runtime.Call("__portMsg", e.id, m.data) })
		})
	}
	e.queue = nil
}

func (h *portHub) closeEnd(e *portEnd) {
	delete(h.ports, e.id)
	o := e.other
	e.home = nil
	if o == nil {
		return
	}
	e.other, o.other = nil, nil
	if p := o.home; p != nil {
		p.post(func() { _, _ = p.Runtime.Call("__portClosed", o.id) })
	}
}

// leave closes the ports in p.
func (h *portHub) leave(p *Page) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.ports {
		if e.home == p {
			h.closeEnd(e)
		}
	}
}

func (p *Page) hub() *portHub {
	if p.ports == nil {
		if p.win != nil {
			p.ports = p.win.ws.portHub()
		} else {
			p.ports = newPortHub()
		}
	}
	return p.ports
}

// Shares gives the pages of ws the message ports and shared workers of all pages
// of b. Call it before ws has any.
func (ws *Windows) Shares(b *BroadcastBus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ports == nil {
		b.ports = newPortHub()
	}
	ws.mu.Lock()
	ws.ports = b.ports
	ws.mu.Unlock()
}

func (ws *Windows) portHub() *portHub {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.ports == nil {
		ws.ports = newPortHub()
	}
	return ws.ports
}

func (p *Page) portHost(a []any) (any, error) {
	h := p.hub()
	if len(a) == 1 { // pair
		x, y := h.pair()
		h.mu.Lock()
		h.ports[x].home = p
		h.mu.Unlock()
		b, _ := json.Marshal([]int{x, y})
		return string(b), nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(a) < 2 {
		return nil, nil
	}
	e := h.ports[toIntAny(a[1])]
	if e == nil {
		return nil, nil
	}
	switch fmt.Sprint(a[0]) {
	case "post":
		if e.other != nil && len(a) > 2 {
			e.other.queue = append(e.other.queue, portMessage{fmt.Sprint(a[2]), p.Runtime.V8().LeadAway("postMessage")})
			h.send(e.other)
		}
	case "feed":
		if len(a) > 2 {
			e.queue = append(e.queue, portMessage{data: fmt.Sprint(a[2])})
		}
	case "start":
		e.open = true
		h.send(e)
	case "leave":
		e.home, e.open = nil, false
	case "arrive":
		e.home, e.open = p, false
		if e.other == nil {
			p.post(func() { _, _ = p.Runtime.Call("__portClosed", e.id) })
		}
	case "close":
		h.closeEnd(e)
	}
	return nil, nil
}

// inbox takes functions for a page's goroutine from any other. Unlike the
// runtime's Post it never waits, however busy the page is.
type inbox struct {
	mu    sync.Mutex
	queue []func()
	rt    *js.Runtime // nil before it has started and after its end
	asked bool
	shut  bool
}

// post has fn run on p's goroutine, in order, unless p is closed first.
func (p *Page) post(fn func()) {
	b := &p.inbox
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.shut {
		return
	}
	b.queue = append(b.queue, fn)
	b.ask(p)
}

// ask has the runtime take what is there. It is called with mu held.
func (b *inbox) ask(p *Page) {
	rt := b.rt
	if b.asked || rt == nil || len(b.queue) == 0 {
		return
	}
	b.asked = true
	if !rt.TryPost(p.takePosts) {
		p.spawn(func(context.Context) { rt.Post(p.takePosts) })
	}
}

// start and close say when p has a runtime.
func (b *inbox) start(p *Page, rt *js.Runtime) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rt, b.shut = rt, false
	b.ask(p)
}

func (b *inbox) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rt, b.queue, b.asked, b.shut = nil, nil, false, true
}

func (b *inbox) closed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.shut
}

func (p *Page) takePosts() {
	b := &p.inbox
	b.mu.Lock()
	list := b.queue
	b.queue, b.asked = nil, false
	b.mu.Unlock()
	for _, fn := range list {
		if p.Runtime == nil {
			return
		}
		fn()
	}
}
