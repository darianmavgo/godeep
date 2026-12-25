package content

import (
	"encoding/base64"
	"encoding/json"
	"net/textproto"
	"slices"
	"strings"
)

// What the developer tools read and change of the caches of a page's site.

// CachedEntry is a request with its answer in a cache.
type CachedEntry struct {
	URL     string
	Asked   [][2]string // the request's headers
	Time    int64       // ms, when it was put there; 0: not known
	Status  int
	Text    string // of the status
	Type    string // of the response
	Headers [][2]string
	HasBody bool
	entry   *cacheEntry
}

func (e *cacheEntry) shown() (out CachedEntry) {
	var m struct {
		T int64 `json:"t"`
		Q struct {
			URL     string      `json:"url"`
			Headers [][2]string `json:"headers"`
		} `json:"q"`
		R struct {
			Status  int         `json:"status"`
			Text    string      `json:"statusText"`
			Headers [][2]string `json:"headers"`
			Type    string      `json:"type"`
			Body    bool        `json:"body"`
		} `json:"r"`
	}
	_ = json.Unmarshal([]byte(e.meta), &m)
	return CachedEntry{m.Q.URL, m.Q.Headers, m.T, m.R.Status, m.R.Text, m.R.Type, m.R.Headers, m.R.Body, e}
}

func headerIn(l [][2]string, name string) (string, bool) {
	name = textproto.CanonicalMIMEHeaderKey(name)
	for _, h := range l {
		if textproto.CanonicalMIMEHeaderKey(h[0]) == name {
			return h[1], true
		}
	}
	return "", false
}

// isFor reports whether e answers a GET request for url with these headers.
func (e *CachedEntry) isFor(url string, headers [][2]string) bool {
	url, _, _ = strings.Cut(url, "#")
	if e.entry.url != url {
		return false
	}
	vary, _ := headerIn(e.Headers, "vary")
	for _, f := range strings.Split(vary, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		a, hasA := headerIn(e.Asked, f)
		b, hasB := headerIn(headers, f)
		if f == "*" || a != b || hasA != hasB {
			return false
		}
	}
	return true
}

// CacheNames are the caches of p's site, the older first.
func (p *Page) CacheNames() []string {
	h := p.swHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []int
	for id, c := range h.caches {
		if !c.gone && c.origin == p.storageKey() {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = h.caches[id].name
	}
	return names
}

// CacheEntries is what is in a cache of p's site, if there is one with that name.
func (p *Page) CacheEntries(name string) (l []CachedEntry, ok bool) {
	h := p.swHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	_, c := h.cacheNamed(p.storageKey(), name)
	if c == nil {
		return nil, false
	}
	for _, e := range c.entries {
		l = append(l, e.shown())
	}
	return l, true
}

// CachedBody is the body that a cache has for a request.
func (p *Page) CachedBody(name, url string, headers [][2]string) (body []byte, ok bool) {
	h := p.swHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	_, c := h.cacheNamed(p.storageKey(), name)
	if c == nil {
		return nil, false
	}
	for _, e := range c.entries {
		if s := e.shown(); s.isFor(url, headers) {
			body, _ = base64.StdEncoding.DecodeString(h.bodyOf(e))
			return body, true
		}
	}
	return nil, false
}

// DropCache deletes a cache, and reports whether there was one.
func (p *Page) DropCache(name string) bool {
	h := p.swHub()
	h.mu.Lock()
	id, _ := h.cacheNamed(p.storageKey(), name)
	h.mu.Unlock()
	if id == 0 {
		return false
	}
	p.cacheHost(h, "drop", func(int) string { return name }, func(int) int { return id }, func(int) bool { return false })
	return true
}

// DropCached deletes what a cache has for a GET request without headers, and reports
// whether there was any.
func (p *Page) DropCached(name, url string) bool {
	h := p.swHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	_, c := h.cacheNamed(p.storageKey(), name)
	if c == nil {
		return false
	}
	var ids []int
	for _, e := range c.entries {
		if s := e.shown(); s.isFor(url, nil) {
			ids = append(ids, e.id)
		}
	}
	if len(ids) == 0 {
		return false
	}
	c.remove(h, ids)
	p.broadcast.sites.changed(SiteChange{What: SiteCacheEntries, Key: c.origin, Cache: c.name})
	return true
}
