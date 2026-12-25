package fetch

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// refreshes are the requests for newer ones of answers that have been given
// although they were old (Cache-Control: stale-while-revalidate).
type refreshes struct {
	mu sync.Mutex
	on map[string]bool // by the key in the cache
}

// staleFor is how long an old answer that is being asked for again is given to
// others meanwhile (kStaleRevalidateTimeout in http_cache_transaction.cc).
const staleFor = time.Minute

// refreshTime is the longest that asking for a newer one may take.
const refreshTime = time.Minute

// staleTime is how long after an answer with the headers h has become old it is
// still given, while a newer one is asked for.
func staleTime(status int, h http.Header) time.Duration {
	cc := parseCacheControl(h.Values("Cache-Control"))
	for _, no := range []string{"no-cache", "no-store", "must-revalidate"} {
		if v, ok := cc[no]; ok && v == "" {
			return 0
		}
	}
	if _, ok := cc["immutable"]; !ok && hasToken(h.Values("Pragma"), "no-cache") {
		return 0
	}
	if lasting(status) {
		return 0
	}
	n, _ := seconds(cc["stale-while-revalidate"])
	return n
}

// stale reports whether e, which is old, is given all the same. Pages and
// frames wait for the newest.
func (e *cacheEntry) staleFor(now time.Time, dest string) bool {
	switch strings.ToLower(dest) {
	case "", "document", "iframe", "frame":
		return false
	}
	return now.Before(e.stale) && (e.waits.IsZero() || now.Before(e.waits))
}

// refresh asks for a newer one of e, which r has got, without r waiting for it.
func (f *Fetcher) refresh(ctx context.Context, c *lruCache, e *cacheEntry, r Request, method string, u *url.URL) {
	f.refreshes.mu.Lock()
	defer f.refreshes.mu.Unlock()
	if f.refreshes.on[e.key] {
		return
	}
	if f.refreshes.on == nil {
		f.refreshes.on = map[string]bool{}
	}
	f.refreshes.on[e.key] = true
	if e.waits.IsZero() {
		marked := *e
		marked.waits = f.now().Add(staleFor)
		c.put(&marked)
	}
	r.OnHead, r.OnBody, r.Turn = nil, nil, nil
	run := func(life context.Context) {
		defer func() {
			f.refreshes.mu.Lock()
			delete(f.refreshes.on, e.key)
			f.refreshes.mu.Unlock()
		}()
		// It goes on when the request that has the old one is over.
		ctx, cancel := context.WithTimeout(context.WithValue(context.WithoutCancel(ctx), watchedKey{}, (*watched)(nil)), refreshTime)
		defer cancel()
		defer context.AfterFunc(life, cancel)()
		_, _ = f.network(ctx, c, e.key, e, r, method, u)
	}
	if f.Start != nil {
		f.Start("gomium-cache-refresh", run)
	} else {
		go run(ctx)
	}
}
