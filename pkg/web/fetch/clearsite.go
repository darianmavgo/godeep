package fetch

import (
	"net/http"
	"net/url"
	"strings"

	"godeep/pkg/web/cookies"
)

// clears is what an answer's Clear-Site-Data header asks a browser to forget
// of the site. Its words are in quotation marks and parted by commas; one that
// isn't written so, or isn't known, says nothing, as in Chromium.
func clears(h http.Header) (cookies, cache bool) {
	for w := range strings.SplitSeq(strings.Join(h.Values("Clear-Site-Data"), ","), ",") {
		switch strings.Trim(w, " \t") {
		case `"*"`:
			return true, true
		case `"cookies"`:
			cookies = true
		case `"cache"`:
			cache = true
		}
	}
	return cookies, cache
}

// clearSite does what an answer from u says in Clear-Site-Data, after its
// Set-Cookie: a cookie set by the same answer goes too, as in Chromium.
func (f *Fetcher) clearSite(jar *cookies.CookieJar, u *url.URL, partition string, h http.Header) {
	if len(h["Clear-Site-Data"]) == 0 || !cookies.Trusted(u) {
		return
	}
	all, cache := clears(h)
	if all && jar != nil {
		jar.ClearSite(u, partition)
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
