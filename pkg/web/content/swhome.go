package content

import (
	"context"
	"net/url"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/share"
)

// A service worker lives longer than the page that has registered it: it is
// the browser's. Outlive gives the workers of a bus such a home. Without one
// they run as long as a page does.

// As in Chromium: service_worker.mojom, service_worker_event_queue.h.
const (
	swIdle    = 30 * time.Second // it ends when it has had nothing to do for this long
	swLongest = 5 * time.Minute  // for one event
)

type swHome struct {
	ctx    context.Context
	cancel context.CancelFunc
	spawn  func(func(context.Context))
	idle   time.Duration
}

// Outlive has service workers run with spawn until ctx or b ends, whatever
// becomes of their pages. Call it before b has any.
func (b *BroadcastBus) Outlive(ctx context.Context, spawn func(func(context.Context))) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.home = &swHome{spawn: spawn, idle: swIdle}
	b.home.ctx, b.home.cancel = context.WithCancel(ctx)
}

// Close ends the service workers of b. Its pages are closed first.
func (b *BroadcastBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.home != nil {
		b.home.cancel()
	}
}

// valuesOf is a context that ends as the first does, and also has what the
// other one tells: under which name its document makes requests.
type valuesOf struct {
	context.Context
	of context.Context
}

func (c valuesOf) Value(k any) any {
	if v := c.Context.Value(k); v != nil {
		return v
	}
	return c.of.Value(k)
}

// host is who a service worker for p runs with, and who asks for its scripts: a
// page that is never shown and only ends with the home, or p itself.
func (h *swHub) host(p *Page) *Page {
	for p.self != nil && p.boss != nil { // a page has it for longer
		p = p.boss
	}
	if h.home == nil || p.hosts != nil {
		return p
	}
	// What p's page may ask the person is that page's: with its window it would
	// stay in memory as long as the worker.
	ctx := fetch.WithAsk(valuesOf{h.home.ctx, context.WithoutCancel(p.ctxOrBG())}, p.broadcast.allows(p.origin, p.top))
	if g := share.From(ctx); g != nil { // nor does it end with p's tab, or the tab with it
		ctx = share.With(ctx, g.Apart())
	}
	q := &Page{
		opened: time.Now(), URL: p.URL, fetcher: p.fetcher, store: p.store, broadcast: p.broadcast, origin: p.origin, files: p.files, opaque: p.opaque, secure: p.secure, space: p.space,
		viewportW: p.viewportW, viewportH: p.viewportH, ratio: p.ratio, wallClock: true, darkMode: p.darkMode, darkModeSet: p.darkModeSet,
		spawn: h.home.spawn, ctx: ctx, top: p.top, crossSiteFrame: p.crossSiteFrame,
		respRefPolicy: p.respRefPolicy, ports: p.ports, videoDecoder: p.videoDecoder, noVP9: p.noVP9, mediaLog: p.mediaLog, hosts: h,
	}
	q.docInfo.Store(p.docInfo.Load())
	q.upgrades.Store(p.upgrades.Load())
	return q
}

// allows is fetch.WithAsk's ask for a worker of origin in the site top.
func (b *BroadcastBus) allows(origin string, top *url.URL) func(context.Context, string) bool {
	if b == nil {
		return nil
	}
	site := origin
	if top != nil {
		site = fetch.Origin(top)
	}
	return func(ctx context.Context, space string) bool {
		if s := b.lent.state(site, space+"-network"); s == "granted" || s == "denied" {
			return s == "granted"
		}
		return b.Allowed != nil && b.Allowed(ctx, site, space+"-network")
	}
}

// tells is the page whose tools show what p and its workers say, or nil.
func (p *Page) tells() *Page {
	for p != nil && p.boss != nil {
		p = p.boss
	}
	if p == nil || p.hosts == nil {
		return p
	}
	h := p.hosts
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, q := range h.audience(p.storageKey()) {
		if q.boss == nil && !q.inbox.closed() {
			return q
		}
	}
	return nil
}

// rest is for an event that is over, with all that it waited for.
func (w *worker) rest(id int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.busy[id]; ok {
		delete(w.busy, id)
		w.rested = time.Now()
	}
	w.pre[id].cancel()
	delete(w.pre, id)
}

// goesOn is how long w runs without anything new; not at all, if ok is false.
// It is then as good as ended, and started again for the next event.
func (w *worker) goesOn() (left time.Duration, ok bool) {
	if w.sw == nil || w.swHub.home == nil {
		return time.Hour, true
	}
	var late []func(swAnswer)
	w.mu.Lock()
	if w.target != nil && w.target.attached() { // developer tools keep it awake, as in Chromium
		w.rested = time.Now()
		w.mu.Unlock()
		return w.swHub.home.idle, true
	}
	left = w.swHub.home.idle - time.Since(w.rested)
	for id, begun := range w.busy {
		if of := swLongest - time.Since(begun); of > 0 {
			left = max(left, 0)
			if left == 0 || of < left {
				left = of
			}
			continue
		}
		delete(w.busy, id)
		if fn := w.events[id]; fn != nil {
			late = append(late, fn)
			delete(w.events, id)
		}
	}
	w.resting = len(w.busy) == 0 && left <= 0
	ok = !w.resting
	w.mu.Unlock()
	for _, fn := range late {
		fn(swAnswer{})
	}
	return left, ok
}
