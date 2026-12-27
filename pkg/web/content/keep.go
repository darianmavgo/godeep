package content

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/mode"
)

// A page that the tab has left can be kept for Back and Forward, which then show
// it at once and as it was. Meanwhile it stands still: nobody calls Tick, so that
// it has no timers, frames or requests, and what would have it run again ends it
// instead. The rules are those of Chromium 162's BackForwardCacheImpl. Where it
// stops something for as long (video and sound, workers), Gomium doesn't keep the
// page.

// Keeping is how the pages of a tab are kept, from the settings of the browser.
type Keeping struct {
	Pages           int           // at most, the newest
	For, NoStoreFor time.Duration // NoStoreFor is for those with Cache-Control: no-store
}

// KeepingOf is what m says of it. A nil m is Chromium.
func KeepingOf(m *mode.Mode) Keeping {
	return Keeping{
		Pages:      m.Int("back_forward.pages"),
		For:        time.Duration(m.Int("back_forward.seconds")) * time.Second,
		NoStoreFor: time.Duration(m.Int("back_forward.no_store_seconds")) * time.Second,
	}
}

// kept is of a page that is kept, and of the frames in it.
type kept struct {
	hush  atomic.Int32 // what is posted now can wait until the page is back
	once  sync.Once
	ended func(why string)
}

// end has the owner close the page.
func (k *kept) end(why string) { k.once.Do(func() { k.ended(why) }) }

// updated is what comes for the page when it isn't its owner that has it run.
func (p *Page) updated() {
	if k := p.kept.Load(); k != nil {
		if k.hush.Load() == 0 {
			k.end("JavaScriptExecution")
		}
		return
	}
	if p.update != nil {
		p.update()
	}
}

// NoStore reports whether the document came with Cache-Control: no-store.
func (p *Page) NoStore() bool { return noStore(p.arrival) }

func noStore(h http.Header) bool {
	for _, v := range h.Values("Cache-Control") {
		for d := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(d), "no-store") {
				return true
			}
		}
	}
	return false
}

// ownReason is for what Chromium keeps pages in spite of.
const ownReason = "Unknown"

// CameBack is how the Back or Forward button has shown a page.
type CameBack struct {
	Kept bool
	Why  string // it wasn't kept, see WhyNotKept
}

// SetBack says how the page is about to be shown, and Back what was said last; nil: it is a new one.
func (p *Page) SetBack(b *CameBack) { p.back.Store(b) }
func (p *Page) Back() *CameBack     { return p.back.Load() }

// WhyNotKept is why the page can't be kept when the tab leaves it, or "". It is one of Chromium's
// names for that (BackForwardCacheNotRestoredReason).
func (p *Page) WhyNotKept() string {
	u, err := url.Parse(p.URL)
	switch {
	case err != nil || !isWeb(u):
		return "SchemeNotHTTPOrHTTPS"
	case !p.cameWell:
		return "HTTPStatusNotOK"
	case p.win != nil && p.win.Linked():
		return "RelatedActiveContentsExist"
	case p.NoStore() && p.live.Load():
		return "JsNetworkRequestReceivedCacheControlNoStoreResource"
	}
	return p.whyNotStill()
}

// whyNotStill is why the page, or a frame in it, can't stand still.
func (p *Page) whyNotStill() (why string) {
	switch {
	case p.Runtime != nil && !p.loadEnded, p.arriving != nil: // one without scripts has no load event
		return "Loading"
	case p.picturesCome():
		return "OutstandingNetworkRequestOthers"
	case len(p.sockets) > 0:
		return "WebSocket"
	case len(p.eventStops) > 0:
		return "OutstandingNetworkRequestOthers"
	case p.rtc != nil:
		return "WebRTC"
	case len(p.workers) > 0:
		return ownReason // it has a worker
	case p.mediaEls != nil && len(p.mediaEls.players) > 0:
		return ownReason // it has video or sound
	case p.idb != nil && p.idb.Busy(p):
		return "IndexedDBEvent"
	case p.asks != nil && p.asks.open.Load() > 0:
		return ownReason // it asks for something
	case p.captures.any():
		return "LiveMediaStreamTrack"
	case p.full:
		return ownReason // it has the full screen
	}
	for _, a := range p.answers {
		if !a.keep {
			return "OutstandingNetworkRequestFetch"
		}
	}
	if h := p.sw.Load(); h != nil && h.locks.has(p) {
		return "WebLocks"
	}
	if p.Runtime != nil {
		if v, err := p.Runtime.Call("__hasChannels"); err != nil || v == true {
			return "BroadcastChannel"
		}
	}
	for _, f := range p.frames {
		if f.page == nil && f.asked {
			return "SubframeIsNavigating"
		}
	}
	p.eachFrame(func(_ *dom.Node, f *Page) {
		if why == "" {
			why = f.whyNotStill()
		}
	})
	return why
}

func (p *Page) picturesCome() bool {
	_, _, over := p.AsyncImageProgress()
	return !over
}

// Keep has the page stand still. Its owner has told it before (Leave) and runs
// nothing of it until Return. ended is called, once and on any goroutine, when
// the page can't be shown again, with Chromium's name for the reason: then it is to be closed soon, for others may
// wait for it.
func (p *Page) Keep(ended func(why string)) {
	k := &kept{ended: ended}
	p.keepIn(k)
	if p.win != nil {
		p.win.leave(p)
	}
	if p.NoStore() && p.fetcher != nil && p.fetcher.Cookies != nil {
		if u := p.cookieURL(); u != nil {
			// Who has signed out must not find the page again.
			p.unwatchKept = p.fetcher.Cookies.WatchAll(p.partition(u), u, func() { k.end("CacheControlNoStoreCookieModified") })
		}
	}
}

func (p *Page) keepIn(k *kept) {
	p.kept.Store(k)
	p.controls()
	p.broadcast.keep(p)
	if p.Waits() && len(p.answers) == 0 { // it has something to do already, not only the answer to what it sent as it was left
		k.end("JavaScriptExecution")
	}
	p.eachFrame(func(_ *dom.Node, f *Page) { f.keepIn(k) })
}

// Return shows a kept page again, for which the history has become h.
func (p *Page) Return(h *History) {
	if p.unwatchKept != nil {
		p.unwatchKept()
		p.unwatchKept = nil
	}
	if p.win != nil {
		p.win.back(p)
	}
	p.returnIn()
	p.Around(h)
	p.SetHidden(false)
	p.turnUp()
}

// Around tells the page that the history around it has become h.
func (p *Page) Around(h *History) {
	if h != nil && p.history != nil {
		p.history = h
		if p.Runtime != nil {
			_, _ = p.Runtime.Call("__historyAround", p.historyNow())
		}
	}
}

func (p *Page) returnIn() {
	p.kept.Store(nil)
	p.controls()
	p.left = false
	p.broadcast.Register(p)
	if p.store != nil && p.storageKey() != "" { // others have written meanwhile
		if m, err := p.store.WebStorageList(p.ctxOrBG(), p.storageKey()); err == nil {
			p.localStorage = m
		}
	}
	p.eachFrame(func(_ *dom.Node, f *Page) { f.returnIn() })
}

func (p *Page) turnUp() {
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__pageTurns", "pageshow", true)
	}
	p.eachFrame(func(_ *dom.Node, f *Page) { f.turnUp() })
}

// keep takes p from the pages that hear of what others of its site do.
func (b *BroadcastBus) keep(p *Page) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.pages, p)
	if b.kept == nil {
		b.kept = map[*Page]struct{}{}
	}
	b.kept[p] = struct{}{}
}

// endKept ends the kept pages that are, or have a frame, of a storage key.
func (b *BroadcastBus) endKept(key string) {
	b.mu.Lock()
	var all []*kept
	for p := range b.kept {
		if k := p.kept.Load(); k != nil && p.storageKey() == key {
			all = append(all, k)
		}
	}
	b.mu.Unlock()
	for _, k := range all {
		k.end("CacheFlushed")
	}
}
