package content

import (
	"strings"
	"sync"
)

// BroadcastBus routes same-origin BroadcastChannel messages across live Pages
// belonging to the same browser session.
type BroadcastBus struct {
	mu    sync.RWMutex
	pages map[*Page]struct{}
}

// NewBroadcastBus returns an empty same-origin BroadcastChannel hub.
func NewBroadcastBus() *BroadcastBus {
	return &BroadcastBus{pages: map[*Page]struct{}{}}
}

// Register attaches p to the bus so it receives same-origin broadcasts.
func (b *BroadcastBus) Register(p *Page) {
	if b == nil || p == nil {
		return
	}
	b.mu.Lock()
	if b.pages == nil {
		b.pages = map[*Page]struct{}{}
	}
	b.pages[p] = struct{}{}
	b.mu.Unlock()
}

// Unregister removes p from the bus (called automatically by Page.Close).
func (b *BroadcastBus) Unregister(p *Page) {
	if b == nil || p == nil {
		return
	}
	b.mu.Lock()
	delete(b.pages, p)
	b.mu.Unlock()
}

// Post delivers a JSON-encoded BroadcastChannel message to every other
// registered Page sharing origin.
func (b *BroadcastBus) Post(sender *Page, origin, name, dataJSON string) {
	if b == nil || origin == "" {
		return
	}
	b.mu.RLock()
	targets := make([]*Page, 0, len(b.pages))
	for p := range b.pages {
		if p != sender && strings.EqualFold(p.origin, origin) && p.Runtime != nil {
			targets = append(targets, p)
		}
	}
	b.mu.RUnlock()
	for _, target := range targets {
		rt := target.Runtime
		if rt == nil {
			continue
		}
		rt.Post(func() {
			_, _ = rt.Call("__bcDeliver", name, dataJSON, origin)
		})
	}
}

// PopupHandle connects a window.open() WindowProxy in an opener Page to a
// host-managed popup tab or Page.
type PopupHandle struct {
	PostMessage func(dataJSON, targetOrigin string)
	Close       func()
	IsClosed    func() bool
}
