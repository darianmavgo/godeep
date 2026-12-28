package content

import (
	"context"
	"sync"

	"github.com/darianmavgo/gomium/web/idb"
)

// BroadcastBus routes same-origin BroadcastChannel messages across live Pages
// belonging to the same browser session.
type BroadcastBus struct {
	mu      sync.RWMutex
	pages   map[*Page]struct{}
	kept    map[*Page]struct{} // see Page.Keep
	idb     *idb.Hub           // what indexedDB has for all these pages
	sw      *swHub             // their service workers
	home    *swHome            // where those run
	ports   *portHub           // message ports and shared workers
	stores  []*storageWatcher  // see WatchStorage
	sites   siteWatch          // see WatchSites
	lent    lent               // see Lend
	workers targets            // the shared workers, for WatchWorkers
	parts   targets            // the targets of the pages and of the workers, for WatchParts
	name    string             // see ID

	downloads Downloads

	// Allowed says whether the person has allowed a site one of Permissions'
	// kinds. It is for workers that no page has, which can't ask; nil allows
	// nothing. It is set before the first page.
	Allowed func(ctx context.Context, site, kind string) bool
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
	delete(b.kept, p)
	b.mu.Unlock()
}

// Unregister removes p from the bus (called automatically by Page.Close).
func (b *BroadcastBus) Unregister(p *Page) {
	if b == nil || p == nil {
		return
	}
	b.mu.Lock()
	delete(b.pages, p)
	delete(b.kept, p)
	b.mu.Unlock()
}

// Post delivers a JSON-encoded BroadcastChannel message to every other
// registered Page with the storage key of sender (or origin, without one).
func (b *BroadcastBus) Post(sender *Page, origin, name, dataJSON string) {
	if b == nil || origin == "" {
		return
	}
	key := origin
	if sender != nil {
		key = sender.storageKey()
	}
	b.mu.RLock()
	targets := make([]*Page, 0, len(b.pages))
	for p := range b.pages {
		if p != sender && p.storageKey() == key {
			targets = append(targets, p)
		}
	}
	b.mu.RUnlock()
	for _, target := range targets {
		target.post(func() {
			_, _ = target.Runtime.Call("__bcDeliver", name, dataJSON, origin)
		})
	}
}
