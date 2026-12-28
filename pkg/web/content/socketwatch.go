package content

import (
	"sync"
	"time"

	"godeep/pkg/web/fetch"
)

// What the developer tools hear of web sockets. Nothing here has a part in what
// a socket sends.

// SocketEvent is something that happened to a WebSocket of a page, of its frames or
// of its workers.
type SocketEvent struct {
	Kind   string // "created", "request", "answer", "sent", "received", "error" or "closed"
	Socket int64  // which one: no other of this process has the number
	Time   time.Time

	URL       string // created
	Script    string // created: the place in it that made the socket, from 1; "" for unknown
	Line, Col int
	By        *fetch.Initiator // created: all calls that led there; nil if nobody listened
	Text      string           // request and answer: as it went over the wire; error: the reason
	Binary    bool             // sent and received
	Data      []byte           // of the message; not to be changed
}

// The most that a page keeps for tools that see it only once it is shown.
const (
	socketEventsKept = 200
	socketBytesKept  = 256 << 10
)

// socketWatch are those that watch the sockets of a page.
type socketWatch struct {
	mu    sync.Mutex
	next  int
	fns   map[int]func(SocketEvent)
	early []SocketEvent // the first events of the page, until somebody watches
	bytes int
	full  bool // early has an end
}

// WatchSockets has fn called for all that happens to web sockets, from any goroutine
// and one at a time; fn may not wait. With early it is called at once for what
// happened from the page's start, as far as that was kept.
func (p *Page) WatchSockets(early bool, fn func(SocketEvent)) (stop func()) {
	w := &p.socketWatch
	w.mu.Lock()
	defer w.mu.Unlock()
	if early {
		for _, e := range w.early {
			fn(e)
		}
	}
	if w.fns == nil {
		w.fns = map[int]func(SocketEvent){}
	}
	w.next++
	id := w.next
	w.fns[id] = fn
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.fns, id)
	}
}

// tellSocket tells those that watch p, or the page around it, of e. The sockets of a
// worker or of a frame of another site are told only there once tools are attached to it.
func (p *Page) tellSocket(e SocketEvent) {
	if p == nil {
		return
	}
	of := p.inspected
	if p.self != nil {
		of = p.self.target
	}
	own := of != nil && of.used()
	if !own && (p.boss != nil || p.hosts != nil) {
		p.tells().tellSocket(e)
		return
	}
	if !own && p.onSocket != nil {
		p.onSocket(e)
		return
	}
	w := &p.socketWatch
	w.mu.Lock()
	defer w.mu.Unlock()
	e.Time = time.Now()
	if !w.full {
		if w.bytes += len(e.Data) + len(e.Text); len(w.early) == socketEventsKept || w.bytes > socketBytesKept {
			w.full = true
		} else {
			w.early = append(w.early, e)
		}
	}
	for _, fn := range w.fns {
		fn(e)
	}
}
