package fetch

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"godeep/pkg/web/cookies"
)

// clears is what an answer's Clear-Site-Data header asks a browser to forget
// of the site. Its words are in quotation marks and parted by commas; one that
// isn't written so, or isn't known, says nothing, as in Chromium.
func clears(h http.Header) (cookies, storage, cache bool) {
	for w := range strings.SplitSeq(strings.Join(h.Values("Clear-Site-Data"), ","), ",") {
		switch strings.Trim(w, " \t") {
		case `"*"`:
			return true, true, true
		case `"cookies"`:
			cookies = true
		case `"storage"`:
			storage = true
		case `"cache"`:
			cache = true
		}
	}
	return cookies, storage, cache
}

// clearSite does what an answer from u says in Clear-Site-Data, after its
// Set-Cookie: a cookie set by the same answer goes too, as in Chromium.
func (f *Fetcher) clearSite(ctx context.Context, jar *cookies.CookieJar, u *url.URL, partition string, h http.Header) {
	if len(h["Clear-Site-Data"]) == 0 || !cookies.Trusted(u) {
		return
	}
	all, storage, cache := clears(h)
	if all && jar != nil {
		jar.ClearSite(u, partition)
	}
	if fn := f.forgets.Load(); storage && fn != nil {
		(*fn)(ctx, Origin(u), partition)
	}
	if c := f.cache(); cache && c != nil {
		c.forget(Origin(u))
	}
}

// forget drops the answers that came from origin.
func (c *lruCache) forget(origin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, el := range c.items {
		if u, err := url.Parse(addressIn(key)); err == nil && Origin(u) == origin {
			c.removeLocked(el)
		}
	}
}

// OnClearStorage says what deletes the storage of an origin in a partition (a
// cookies.PartitionKey) whose answer asks for it. It is called before the answer is given to who asked.
func (f *Fetcher) OnClearStorage(forget func(ctx context.Context, origin, partition string)) {
	f.forgets.Store(&forget)
}

// ClearsStorage reports whether OnClearStorage has been called.
func (f *Fetcher) ClearsStorage() bool { return f.forgets.Load() != nil }
