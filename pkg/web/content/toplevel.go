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
	return fetch.WithTopLevel(p.withClient(ctx), p.top, p.crossSiteFrame)
}

// withClient is ctx for a request made by p, which may not get at local
// addresses unless p came from one itself.
func (p *Page) withClient(ctx context.Context) context.Context {
	u := p.documentURL()
	if u != nil {
		switch u.Scheme {
		case "http", "https", "file", "godeep", "chrome":
			return fetch.WithClient(ctx, u)
		}
	}
	if from, err := url.Parse(p.origin); err == nil && from.Host != "" { // of the page that made p
		return fetch.WithClient(ctx, from)
	}
	return fetch.WithClient(ctx, nil)
}

// partition is the partition of the Partitioned cookies for u in p.
func (p *Page) partition(u *url.URL) string {
	return cookies.PartitionKey(p.top, u, p.crossSiteFrame)
}

// tellScreen has p's requests tell of the screen that it has now.
func (p *Page) tellScreen() {
	p.asker.SetScreen(p.screenNow())
}

func (p *Page) screenNow() fetch.Screen {
	return fetch.Screen{Width: p.viewportW, Height: p.viewportH, Ratio: p.PixelRatio(), Dark: p.DarkMode(), Calm: css.ReducedMotion()}
}

// screen is what a page with these options will show itself on.
func (opt *Options) screen() fetch.Screen {
	return fetch.Screen{Width: opt.ViewportWidth, Height: opt.ViewportHeight, Ratio: opt.PixelRatio, Dark: opt.DarkMode || css.DarkMode(), Calm: css.ReducedMotion()}
}
