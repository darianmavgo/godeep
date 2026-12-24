package content

import (
	"context"
	"net/url"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
)

// withTop is ctx for a request made by p: with the page in the address bar,
// by which Partitioned cookies are kept.
func (p *Page) withTop(ctx context.Context) context.Context {
	if p.upgrades.Load() {
		ctx = fetch.WithUpgrades(ctx)
	}
	return fetch.WithTopLevel(ctx, p.top, p.crossSiteFrame)
}

// partition is the partition of the Partitioned cookies for u in p.
func (p *Page) partition(u *url.URL) string {
	return cookies.PartitionKey(p.top, u, p.crossSiteFrame)
}
