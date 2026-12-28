package content

import (
	"net/url"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// Which pages may play sound by themselves: Chromium's rule for the desktop
// (blink's autoplay_policy.cc). A page may once the user has clicked or pressed
// a key in it, or in the page of the same site that led to it, or if the user
// often plays media there. A frame may if the page around it may, and gives it
// that with allow="autoplay", which one of its own origin needs not. A video
// without sound always may; media.js begins it when it can be seen.

// use is what the user has done in a page.
type use struct {
	origin string
	now    bool // Chromium's sticky user activation: clicked, or pressed a key
	before bool // or did so in the page of the same site that led to it
}

func (p *Page) use() use { return use{p.origin, p.everUsed.Load(), p.usedBefore} }

// carry is what is left of what the user did in earlier pages, in one at u that
// they led to: from is of the page that was in the same place, by of the one
// that asked for it.
func carry(from, by use, u *url.URL, frame bool) (now, before bool) {
	at := fetch.Origin(u)
	now = from.now && (from.origin == at && at != "" && at != "null" || frame && sameSite(from.origin, u, false))
	before = (from.now || from.before) && sameSite(from.origin, u, true) || by.now && sameSite(by.origin, u, true)
	return now, before
}

// sameSite reports whether origin is of the site of u. loose: http and https
// are the same.
func sameSite(origin string, u *url.URL, loose bool) bool {
	a, err := url.Parse(origin)
	if err != nil || u == nil || !isWeb(a) || !isWeb(u) {
		return false
	}
	b := *u
	if loose {
		b.Scheme = a.Scheme
	}
	return fetch.SameSite(a, &b)
}

func isWeb(u *url.URL) bool { return u.Scheme == "http" || u.Scheme == "https" }

// LedBy notes what leads to the page that the tab loads next: a page, or the
// user, with a Referral that has nothing in it.
func (w *Window) LedBy(from Referral) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	w.from, w.by = use{}, use{}
	if from.by == nil {
		return
	}
	w.by = *from.by
	if w.page != nil {
		w.from = w.page.use()
	}
}

// begins notes what the page may do from the start.
func (p *Page) begins(opt *Options, u *url.URL) {
	from, by := opt.from, use{}
	if w := opt.Window; w != nil && w.tab == nil {
		w.ws.mu.Lock()
		from, by = w.from, w.by
		w.ws.mu.Unlock()
	}
	now, before := carry(from, by, u, opt.above != nil)
	p.everUsed.Store(now)
	p.usedBefore = before
	p.above, p.onUsed, p.onHeard, p.onCopy = opt.above, opt.onUsed, opt.OnHeard, opt.OnCopy
	p.icons = opt.Icons
	if p.leaveHeard = opt.leaveHeard; p.leaveHeard == nil {
		p.leaveHeard = new(atomic.Bool)
	}
	p.ruled = opt.ruled
	if opt.Engaged != nil && opt.above == nil && !(opt.view != nil && opt.view.kind == "media") {
		p.ruled, p.engaged = true, opt.Engaged(u)
	}
}

// What media.js asks for.
const (
	soundNever = iota // not by itself
	soundUsed         // it may
	soundFree         // there is no such rule
)

func (p *Page) maySound() int {
	blocks := p.fetcher != nil && p.fetcher.Mode().Get("site_permission.autoplay") == "block"
	switch said := p.asks.told(Autoplay); {
	case said == "granted" && blocks: // of this site only: "granted" is also what the default says
		return soundFree
	case said == "denied" || blocks:
		return soundNever
	}
	switch {
	case !p.ruled:
		return soundFree
	case p.heard() || p.active() || p.openerActive():
		return soundUsed
	}
	return soundNever
}

// heard reports whether p may play sound by itself. It's called by the frames
// in p too, on their goroutines.
func (p *Page) heard() bool {
	return p.everUsed.Load() || p.usedBefore || p.engaged || p.above != nil && p.above()
}

// openerActive reports whether the user has just clicked in the page that
// opened the window of p.
func (p *Page) openerActive() bool {
	w := p.win
	if w == nil || w.tab != nil {
		return false
	}
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	o := w.ws.all[w.opener]
	return o != nil && o.page != nil && o.page != p && o.page.active()
}

// frameSounds gives the options of the document of f in n what the frame has of
// p.
func (p *Page) frameSounds(opt *Options, n *dom.Node, f *frame) {
	may := p.soundGiven() && allows(n.Get("allow"), "autoplay", p.origin, f.src.origin, !p.opaque && !sandboxed(n) && f.src.origin == p.origin)
	opt.from, opt.ruled, opt.OnHeard, opt.OnCopy = f.before, p.ruled, p.onHeard, p.onCopy
	opt.above = func() bool { return may && p.heard() }
	opt.given = may
	opt.onUsed = func(origin string) {
		p.use1()
		p.pass(origin)
	}
}

// soundGiven reports whether p may give its frames what it has.
func (p *Page) soundGiven() bool { return p.above == nil || p.given }

// use1 notes that the user has just used p.
func (p *Page) use1() {
	now := time.Now().UnixNano()
	p.usedAt.Store(now)
	p.lastUsed.Store(now)
	p.everUsed.Store(true)
	p.uses.Add(1)
}

// Use is as if the person had just used p, for the developer tools.
func (p *Page) Use() {
	p.use1()
	p.pass(p.origin)
}

// touched notes that the user has clicked or pressed a key in the page. That
// counts for the pages around it, and for all of its origin in the tab.
func (p *Page) touched() {
	p.excused()
	p.Use()
}

// UsedByTools is touched for a script that the developer tools run in the user's name.
func (p *Page) UsedByTools() { p.touched() }

func (p *Page) pass(origin string) {
	if p.onUsed != nil {
		p.onUsed(origin)
	} else {
		p.useSame(origin)
	}
}

func (p *Page) useSame(origin string) {
	for _, f := range p.frames {
		if q := f.page; q != nil {
			if origin != "" && origin != "null" && !q.opaque && q.origin == origin {
				q.use1()
			}
			q.useSame(origin)
		}
	}
}

func (p *Page) active() bool {
	at := p.usedAt.Load()
	return at != 0 && time.Since(time.Unix(0, at)) < activeFor
}
