package content

import (
	"net/url"
	"strings"

	"godeep/pkg/settings"
	"godeep/pkg/web/cookies"
)

// What a site keeps with scripts (localStorage, sessionStorage, indexedDB,
// caches, files, service workers, locks, broadcast channels and shared workers)
// is kept by a storage key, as in Chromium (blink::StorageKey): the origin
// alone in the site's own pages, which is what older databases have, and the
// origin and the site in the address bar where another site comes between.
// Neither an origin nor a site has a "^".

// storageKey is that of p, or "" if p has no origin.
func (p *Page) storageKey() string {
	if p.origin == "" || !p.crossSiteFrame {
		return p.origin
	}
	return cookies.StorageKey(p.origin, p.partition(nil))
}

// storageKeyFor is that of a document at u in the tab or frame that p loads it for.
func (p *Page) storageKeyFor(u *url.URL, origin string) string {
	return cookies.StorageKey(origin, p.partition(u))
}

// siteOf is a storage key as godeep.db has it for service workers and caches.
func siteOf(key string) settings.WebWorkerSite {
	origin, top, _ := strings.Cut(key, "^")
	return settings.WebWorkerSite{Origin: origin, Top: top}
}

func keyOf(s settings.WebWorkerSite) string {
	if s.Top == "" {
		return s.Origin
	}
	return s.Origin + "^" + s.Top
}
