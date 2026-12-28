package content

import (
	"context"
	"net/url"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/css"
	"godeep/pkg/web/fetch"
)

// withTop is ctx for a request made by p: with the page in the address bar,
// by which Partitioned cookies are kept.
func (p *Page) withTop(ctx context.Context) context.Context {
	if p.upgrades.Load() {
		ctx = fetch.WithUpgrades(ctx)
	}
	ctx = p.isolation.embedding(ctx, p.initiator())
	return fetch.WithDocument(fetch.WithTopLevel(fetch.WithLimits(p.withClient(ctx), p.limited), p.top, p.crossSiteFrame), p.request)
}

// withClient is ctx for a request made by p, which may not get at local
// addresses unless p came from one itself.
func (p *Page) withClient(ctx context.Context) context.Context {
	return fetch.WithClient(ctx, p.clientURL())
}

// clientURL is where p came from. A document without an address of its own,
// such as about:blank, a data: or a blob: one, came from where the page that made it did,
// also if a sandbox takes its origin away.
func (p *Page) clientURL() *url.URL {
	if u := p.documentURL(); u != nil {
		switch u.Scheme {
		case "http", "https", "file", "godeep", "chrome":
			return u
		}
	}
	if from, err := url.Parse(p.origin); err == nil && from.Host != "" { // of the page that made p
		return from
	}
	return p.maker
}

// partition is the partition of the Partitioned cookies for u in p.
func (p *Page) partition(u *url.URL) string {
	return cookies.PartitionKey(p.top, u, p.crossSiteFrame)
}

// cookiesOf is partition for the cookies that scripts of p read and set.
func (p *Page) cookiesOf(u *url.URL) string {
	if k := p.partition(u); !p.limited || !fetch.ControlsCookies(p.ctxOrBG()) {
		return k
	} else {
		return cookies.Limited(k)
	}
}

// tellScreen has p's requests tell of the screen that it has now.
func (p *Page) tellScreen() {
	p.asker.SetScreen(p.screenNow())
}

func (p *Page) screenNow() fetch.Screen {
	s := fetch.Screen{Width: p.viewportW, Height: p.viewportH, Ratio: p.PixelRatio(), Dark: p.DarkMode(), Calm: css.ReducedMotion()}
	if d := p.emu.media; d != nil && d.Is["prefers-reduced-motion"] != "" {
		s.Calm = d.Is["prefers-reduced-motion"] == "reduce"
	}
	return s
}

// screen is what a page with these options will show itself on.
func (opt *Options) screen() fetch.Screen {
	return fetch.Screen{Width: opt.ViewportWidth, Height: opt.ViewportHeight, Ratio: opt.PixelRatio, Dark: opt.DarkMode || css.DarkMode(), Calm: css.ReducedMotion()}
}

// Request is the name that the request for the page, or for the one around a frame,
// has for the developer tools (fetch.Watch); "" if there was none.
func (p *Page) Request() string { return p.request }

func (o *Options) requested() string {
	if o.request == "" && o.Answer != nil {
		return o.Answer.Request
	}
	return o.request
}
