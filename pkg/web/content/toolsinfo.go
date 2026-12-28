package content

import (
	"context"
	"time"

	"github.com/darianmavgo/gomium/web/mode"
)

// Mode is the browser that the page is to be as.
func (p *Page) Mode() *mode.Mode { return p.fetcher.Mode() }

// UserAgent is what the page tells servers that the browser is.
func (p *Page) UserAgent() string { return p.fetcher.GetUserAgent() }

// ForgetCache empties the cache of the browser.
func (p *Page) ForgetCache(ctx context.Context) error { return p.fetcher.ForgetCache(ctx, time.Time{}) }
