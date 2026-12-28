package fetch

import (
	"container/list"
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// In-memory subresource cache limits.
const (
	CacheMaxBytes   = 128 << 20 // total bytes kept
	CacheMaxEntries = 1024      // total entries kept
	CacheMaxEntry   = 16 << 20  // largest single body kept

	cacheDefaultTTL = 5 * time.Minute
	cacheMinTTL     = 10 * time.Second
	cacheMaxTTL     = 24 * time.Hour
)

// CacheStats describes the Fetcher's subresource cache.
type CacheStats struct {
	Entries int
	Bytes   int64
	Hits    int64 // answered from the cache
	Misses  int64 // cacheable requests that went to the network
	Shared  int64 // answered by another caller's in-flight request
}

// cache returns the Fetcher's subresource cache, creating it on first use
// (so a Fetcher{} literal gets one too), or nil if DisableCache is set.
func (f *Fetcher) cache() *lruCache {
	if f.DisableCache || !f.Mode().Bool("cache.kept") {
		return nil
	}
	f.cacheOnce.Do(func() {
		f.respCache = newLRUCache(CacheMaxBytes, CacheMaxEntries, CacheMaxEntry)
	})
	return f.respCache
}

// PurgeCache drops every cached response.
func (f *Fetcher) PurgeCache() {
	if f == nil {
		return
	}
	if c := f.cache(); c != nil {
		c.purge()
	}
}

// CacheStats reports the subresource cache's size and counters.
func (f *Fetcher) CacheStats() CacheStats {
	if f == nil {
		return CacheStats{}
	}
	c := f.cache()
	if c == nil {
		return CacheStats{}
	}
	return c.stats()
}

func (f *Fetcher) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// doCached answers r from the cache when it can, de-duplicates concurrent
// identical subresource GETs, and stores cacheable responses.
func (f *Fetcher) doCached(ctx context.Context, r Request, method string, u *url.URL) (*Response, error) {
	c := f.cache()
	if c == nil || !cacheableRequest(method, r) {
		return f.doHTTP(ctx, r, method, u)
	}
	key := u.String()
	if strings.EqualFold(strings.TrimSpace(r.Mode), "cors") && Origin(u) != r.InitiatorOrigin {
		key = "cors " + r.InitiatorOrigin + " " + r.credentials() + " " + key // the answer can be for this origin only
	}
	key = partitionOf(ctx) + key
	mode := strings.ToLower(r.Cache)
	old := c.find(key)
	if old != nil && mode != "reload" && (mode == "force-cache" || mode == "only-if-cached" || mode != "no-cache" && old.usable(f.now(), pageOf(ctx), r.Dest)) && f.fits(ctx, old, r, u) {
		c.hits.Add(1)
		f.logKept(ctx, u, "in memory")
		return f.useKept(ctx, old, r, method, u)
	}
	r.hops = &hops{c, strings.TrimSuffix(key, u.String()), r}
	if old != nil && (mode == "" || mode == "default") && old.staleFor(f.now(), r.Dest) && f.fits(ctx, old, r, u) {
		c.hits.Add(1)
		f.logKept(ctx, u, "in memory, old")
		r.keep = c.maxEntry
		f.refresh(WithWatch(ctx, nil), c, old, r, method, u)
		return f.useKept(ctx, old, r, method, u)
	}

	r.keep = c.maxEntry
	fk, share := flightKey(r, u)
	if !share || r.OnHead != nil || len(f.holdersOf(ctx, r.Dest)) > 0 {
		return f.ask(ctx, c, key, old, r, method, u)
	}
	for {
		call, leader := f.flight.join(fk)
		if leader {
			return f.lead(ctx, c, key, fk, call, old, r, method, u)
		}
		select {
		case <-call.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if call.err != nil && isContextErr(call.err) && ctx.Err() == nil {
			// The leader's caller gave up; this caller still wants it.
			continue
		}
		c.shared.Add(1)
		f.logKept(ctx, u, "shared with a request on its way")
		return cloneResponse(call.res, call.res != nil && call.res.FromCache), call.err
	}
}

// lead performs the network request for a flight and hands its result to
// every caller that joined it.
func (f *Fetcher) lead(ctx context.Context, c *lruCache, key, fk string, call *flightCall, old *cacheEntry, r Request, method string, u *url.URL) (res *Response, err error) {
	err = errors.New("fetch: shared request aborted")
	shared := false
	func() {
		defer func() { shared = f.flight.finish(fk, call, res, err) }()
		res, err = f.ask(ctx, c, key, old, r, method, u)
	}()
	if shared {
		// call.res is read by the waiters: give this caller its own copy.
		return cloneResponse(res, res != nil && res.FromCache), err
	}
	return res, err
}

func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// cacheableRequest reports whether a request may be answered from, or
// stored in, the cache: a plain GET without a body, range, conditional or request-side cache bypass.
func cacheableRequest(method string, r Request) bool {
	if method != http.MethodGet || len(r.Body) > 0 || strings.EqualFold(r.Cache, "no-store") {
		return false
	}
	for k := range r.Header {
		switch http.CanonicalHeaderKey(k) {
		case "Range", "If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range":
			return false
		}
	}
	if r.Header != nil {
		cc := parseCacheControl(r.Header.Values("Cache-Control"))
		if _, ok := cc["no-store"]; ok {
			return false
		}
		if _, ok := cc["no-cache"]; ok {
			return false
		}
		if cc["max-age"] == "0" { // to be sure that it is the newest
			return false
		}
		if hasToken(r.Header.Values("Pragma"), "no-cache") {
			return false
		}
	}
	return true
}

// flightKey is the de-duplication key for r, and whether r is a
// subresource request that may share another caller's network request.
// Requests with headers beyond Accept and Referer never share.
func flightKey(r Request, u *url.URL) (string, bool) {
	for k := range r.Header {
		switch http.CanonicalHeaderKey(k) {
		case "Accept", "Referer":
		default:
			return "", false
		}
	}
	dest := strings.ToLower(strings.TrimSpace(r.Dest))
	switch dest {
	case "script", "style", "image", "font", "audio", "video", "track", "manifest":
	default:
		if !staticPath(u.Path) {
			return "", false
		}
	}
	var b strings.Builder
	b.WriteString(u.String())
	b.WriteString("\x00")
	b.WriteString(strings.ToLower(strings.TrimSpace(r.Mode)))
	b.WriteString("\x00")
	b.WriteString(dest)
	b.WriteString("\x00")
	b.WriteString(r.credentials())
	b.WriteString("\x00")
	b.WriteString(r.InitiatorOrigin)
	b.WriteString("\x00")
	if r.Header != nil {
		b.WriteString(r.Header.Get("Accept"))
	}
	return b.String(), true
}

// cacheTTL reports whether res, fetched for key, may be cached and for how
// long. Only un-redirected 200s of static subresources without Set-Cookie
// or a no-store/no-cache/max-age=0 directive are kept; HTML is kept only
// when marked immutable, so pages (logins above all) are always fresh.
func cacheTTL(key string, res *Response) (time.Duration, bool) {
	if res.StatusCode != http.StatusOK || res.URL != key {
		return 0, false
	}
	if len(res.Body) > CacheMaxEntry {
		return 0, false
	}
	h := res.Header
	if len(h.Values("Set-Cookie")) > 0 {
		return 0, false
	}
	if hasToken(h.Values("Vary"), "*") || hasToken(h.Values("Vary"), "cookie") {
		return 0, false
	}
	if hasToken(h.Values("Pragma"), "no-cache") {
		return 0, false
	}
	cc := parseCacheControl(h.Values("Cache-Control"))
	if _, ok := cc["no-store"]; ok {
		return 0, false
	}
	if _, ok := cc["no-cache"]; ok {
		return 0, false
	}
	maxAge, hasMaxAge := -1, false
	if v, ok := cc["max-age"]; ok {
		n, err := strconv.Atoi(strings.Trim(v, `"`))
		if err != nil || n <= 0 {
			return 0, false
		}
		maxAge, hasMaxAge = n, true
	}
	ct := mediaType(ContentType(h))
	if ct == "text/html" || ct == "application/xhtml+xml" {
		if _, ok := cc["immutable"]; !ok {
			return 0, false
		}
	} else if !staticType(ct) {
		u, err := url.Parse(key)
		if err != nil || !staticPath(u.Path) {
			return 0, false
		}
	}
	if !hasMaxAge {
		return cacheDefaultTTL, true
	}
	ttl := time.Duration(maxAge) * time.Second
	if maxAge > int(cacheMaxTTL/time.Second) {
		ttl = cacheMaxTTL
	}
	if ttl < cacheMinTTL {
		ttl = cacheMinTTL
	}
	return ttl, true
}

func mediaType(ct string) string {
	if ct == "" {
		return ""
	}
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		return mt
	}
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

func staticType(mt string) bool {
	switch mt {
	case "text/css", "application/javascript", "text/javascript", "application/x-javascript",
		"application/ecmascript", "text/ecmascript", "application/wasm", "application/octet-stream",
		"application/font-woff", "application/font-woff2", "application/x-font-ttf", "application/vnd.ms-fontobject":
		return true
	}
	return strings.HasPrefix(mt, "image/") || strings.HasPrefix(mt, "font/")
}

func staticPath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".css", ".js", ".mjs", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".ico",
		".woff", ".woff2", ".ttf", ".otf", ".eot", ".wasm":
		return true
	}
	return false
}

// parseCacheControl splits Cache-Control values into lower-case directives.
func parseCacheControl(vals []string) map[string]string {
	var m map[string]string
	for _, v := range vals {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, val, _ := strings.Cut(part, "=")
			if m == nil {
				m = make(map[string]string)
			}
			m[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(val)
		}
	}
	return m
}

// hasToken reports whether a comma-separated header list contains tok
// (case-insensitive).
func hasToken(vals []string, tok string) bool {
	for _, v := range vals {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), tok) {
				return true
			}
		}
	}
	return false
}

// cloneResponse returns a copy of res whose Body and Header the caller owns.
func cloneResponse(res *Response, fromCache bool) *Response {
	if res == nil {
		return nil
	}
	out := &Response{
		URL:        res.URL,
		StatusCode: res.StatusCode,
		StatusText: res.StatusText,
		Header:     res.Header.Clone(),
		FromCache:  fromCache,
		Type:       res.Type,
		local:      res.local,
	}
	if res.Body != nil {
		out.Body = append([]byte(nil), res.Body...)
	}
	if out.Header == nil {
		out.Header = http.Header{}
	}
	return out
}

type cacheEntry struct {
	key     string
	res     *Response // owned by the cache, never handed out
	size    int64
	fresh   time.Time // used without asking until then
	stale   time.Time // and until then while a newer one is asked for,
	waits   time.Time // but once that has begun only until then
	expires time.Time // used until then by the page that got it
	varies  string    // what the request had of the headers that the answer varies by (Fetcher.varies)
	page    *url.URL  // of the page that got it: one of its own for each load
}

// newEntry is res, which the cache has from now on, received at now for page.
func newEntry(key string, res *Response, now time.Time, page *url.URL) *cacheEntry {
	e := &cacheEntry{key: key, res: res, size: entrySize(key, res), fresh: freshUntil(res.StatusCode, res.Header, now), page: page}
	if more := staleTime(res.StatusCode, res.Header); more > 0 {
		e.stale = e.fresh.Add(more)
	}
	if ttl, ok := cacheTTL(addressIn(key), res); ok {
		e.expires = now.Add(ttl)
	}
	return e
}

// answer is e's answer for one more request.
func (e *cacheEntry) answer() (*Response, error) {
	res := cloneResponse(e.res, true)
	if res.StatusCode >= 400 {
		return res, &StatusError{URL: res.URL, Status: res.StatusCode}
	}
	return res, nil
}

// usable reports whether e answers a request of page for dest without asking.
func (e *cacheEntry) usable(now time.Time, page *url.URL, dest string) bool {
	switch {
	case now.Before(e.fresh):
		return true
	case page != nil && page == e.page && dest != "" && !strings.EqualFold(dest, "empty"):
		return now.Before(e.expires)
	}
	return false
}

// lruCache is a bounded, thread-safe LRU of responses.
type lruCache struct {
	maxBytes   int64
	maxEntries int
	maxEntry   int64

	mu    sync.Mutex
	bytes int64
	ll    *list.List // front = most recently used
	items map[string]*list.Element

	hits, misses, shared atomic.Int64
}

func newLRUCache(maxBytes int64, maxEntries int, maxEntry int64) *lruCache {
	return &lruCache{
		maxBytes:   maxBytes,
		maxEntries: maxEntries,
		maxEntry:   maxEntry,
		ll:         list.New(),
		items:      make(map[string]*list.Element),
	}
}

func entrySize(key string, res *Response) int64 {
	n := int64(len(key) + len(res.URL) + len(res.Body))
	for k, vs := range res.Header {
		n += int64(len(k))
		for _, v := range vs {
			n += int64(len(v))
		}
	}
	return n
}

// find returns the entry for key, fresh or not, or nil. It is never modified.
func (c *lruCache) find(key string) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil
	}
	c.ll.MoveToFront(el)
	return el.Value.(*cacheEntry)
}

// put keeps e, which is the cache's own from now on.
func (c *lruCache) put(e *cacheEntry) {
	if e.size > c.maxEntry || e.size > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.items[e.key]; ok {
		c.removeLocked(old)
	}
	c.items[e.key] = c.ll.PushFront(e)
	c.bytes += e.size
	for c.bytes > c.maxBytes || c.ll.Len() > c.maxEntries {
		c.removeLocked(c.ll.Back())
	}
}

func (c *lruCache) removeLocked(el *list.Element) {
	e := el.Value.(*cacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.bytes -= e.size
}

// drop removes key's entry and reports whether there was one.
func (c *lruCache) drop(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if ok {
		c.removeLocked(el)
	}
	return ok
}

func (c *lruCache) purge() {
	c.mu.Lock()
	c.ll.Init()
	c.items = make(map[string]*list.Element)
	c.bytes = 0
	c.mu.Unlock()
}

func (c *lruCache) stats() CacheStats {
	c.mu.Lock()
	s := CacheStats{Entries: c.ll.Len(), Bytes: c.bytes}
	c.mu.Unlock()
	s.Hits = c.hits.Load()
	s.Misses = c.misses.Load()
	s.Shared = c.shared.Load()
	return s
}

// flightGroup de-duplicates concurrent identical requests.
type flightGroup struct {
	mu sync.Mutex
	m  map[string]*flightCall
}

type flightCall struct {
	done    chan struct{}
	res     *Response
	err     error
	waiters int
}

// join returns the in-flight call for key, or starts one (leader == true).
func (g *flightGroup) join(key string) (call *flightCall, leader bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.m[key]; ok {
		c.waiters++
		return c, false
	}
	if g.m == nil {
		g.m = make(map[string]*flightCall)
	}
	c := &flightCall{done: make(chan struct{})}
	g.m[key] = c
	return c, true
}

// finish publishes the leader's result and reports whether any caller
// joined (and so shares res).
func (g *flightGroup) finish(key string, c *flightCall, res *Response, err error) bool {
	g.mu.Lock()
	if g.m[key] == c {
		delete(g.m, key)
	}
	n := c.waiters
	c.res, c.err = res, err
	g.mu.Unlock()
	close(c.done)
	return n > 0
}
