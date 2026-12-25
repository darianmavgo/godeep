package cookies

import (
	"net/http"
	"net/url"
)

// Item is what scripts read of a cookie from cookieStore. The JSON is the
// dictionary CookieListItem, with its members in Chromium's order.
type Item struct {
	Domain      *string  `json:"domain"`            // nil: only for the host
	Expires     *float64 `json:"expires"`           // in ms; nil: with the session
	Name        string   `json:"name"`
	Partitioned bool     `json:"partitioned"`
	Path        string   `json:"path"`
	SameSite    string   `json:"sameSite,omitempty"` // of one that was taken away without SameSite: nothing
	Secure      bool     `json:"secure"`
	Value       string   `json:"value"`
}

// Change is a cookie that a page can read and that was set or taken away.
type Change struct {
	Item
	Deleted bool
}

func (c *storedCookie) item(deleted bool) Item {
	it := Item{Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure, Partitioned: c.PartitionKey != "",
		SameSite: map[http.SameSite]string{http.SameSiteStrictMode: "strict", http.SameSiteNoneMode: "none", http.SameSiteLaxMode: "lax"}[c.SameSite]}
	if it.SameSite == "" && !deleted {
		it.SameSite = "lax"
	}
	if !c.HostOnly {
		it.Domain = &c.Domain
	}
	if !c.Expires.IsZero() {
		at := float64(c.Expires.UnixMicro()) / 1000
		it.Expires = &at
	}
	return it
}

type watcher struct {
	partition string
	wants     func(name string, readable func(*url.URL) bool) bool
	tell      func(Change)
	of        *url.URL // see WatchAll
	any       func()
}

// Watch calls tell for each change of a cookie that scripts could read and
// that wants asks for, until stop is called; readable says whether those of a
// page at an address can. Both are called on any goroutine with the jar locked,
// so that they must not use it and must return at once.
func (j *CookieJar) Watch(partition string, wants func(name string, readable func(*url.URL) bool) bool, tell func(Change)) (stop func()) {
	w := &watcher{partition: partition, wants: wants, tell: tell}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.watchers == nil {
		j.watchers = map[*watcher]bool{}
	}
	j.watchers[w] = true
	return func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		delete(j.watchers, w)
	}
}

// WatchAll calls tell for each change of a cookie that goes to u, also of one that
// scripts can't read, until stop is called. As with Watch, tell must return at
// once and not use the jar.
func (j *CookieJar) WatchAll(partition string, u *url.URL, tell func()) (stop func()) {
	w := &watcher{partition: partition, of: u, any: tell}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.watchers == nil {
		j.watchers = map[*watcher]bool{}
	}
	j.watchers[w] = true
	return func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		delete(j.watchers, w)
	}
}

// changedLocked tells the watchers of c.
func (j *CookieJar) changedLocked(c *storedCookie, deleted bool) {
	for w := range j.watchers {
		if c.PartitionKey == "" && j.refusesLocked(w.partition) {
			continue
		}
		if w.of != nil {
			if c.goesTo(w.of, w.partition) {
				w.any()
			}
			continue
		}
		if !c.HttpOnly && w.wants(c.Name, func(u *url.URL) bool { return c.goesTo(u, w.partition) }) {
			w.tell(Change{Item: c.item(deleted), Deleted: deleted})
		}
	}
}

// Readable returns the cookies that scripts of a page at u can read, in the
// order of document.cookie.
func (j *CookieJar) Readable(u *url.URL, partition string) (out []Item) {
	if j == nil || u == nil {
		return nil
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	for _, c := range j.matchingLocked(u, partition, false) {
		out = append(out, c.item(false))
	}
	return out
}

// Store keeps c, which a script of a page at u made, and reports whether it
// was allowed to.
func (j *CookieJar) Store(u *url.URL, partition string, c *http.Cookie) bool {
	if j == nil || u == nil || !storable(c.Name, c.Value) {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.storeOneLocked(u, c, true, partition)
}
