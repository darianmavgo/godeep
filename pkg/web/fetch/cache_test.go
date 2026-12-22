package fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// countingServer serves every path with the headers in hdr[path] (or
// text/css) and counts requests per path.
type countingServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newCountingServer(t *testing.T, hdr map[string]http.Header) *countingServer {
	t.Helper()
	cs := &countingServer{hits: map[string]int{}}
	cs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		cs.hits[r.URL.Path]++
		cs.mu.Unlock()
		if r.URL.Path == "/redirect.css" {
			http.Redirect(w, r, "/target.css", http.StatusFound)
			return
		}
		h, ok := hdr[r.URL.Path]
		if !ok {
			h = http.Header{"Content-Type": {"text/css"}}
		}
		for k, vs := range h {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		_, _ = w.Write([]byte("body of " + r.URL.Path))
	}))
	t.Cleanup(cs.Close)
	return cs
}

func (cs *countingServer) count(path string) int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.hits[path]
}

func TestCacheHitReturnsPrivateCopy(t *testing.T) {
	srv := newCountingServer(t, nil)
	f := New()
	ctx := context.Background()

	r1, err := f.Get(ctx, srv.URL+"/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if r1.FromCache {
		t.Fatal("first fetch reported FromCache")
	}
	r1.Body[0] = 'X'
	r1.Header.Set("Content-Type", "mutated")

	r2, err := f.Get(ctx, srv.URL+"/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !r2.FromCache {
		t.Fatal("second fetch not FromCache")
	}
	if string(r2.Body) != "body of /app.css" || r2.Header.Get("Content-Type") != "text/css" {
		t.Fatalf("cached copy affected by caller mutation: %q %q", r2.Body, r2.Header.Get("Content-Type"))
	}
	r2.Body[0] = 'Y'
	r3, _ := f.Get(ctx, srv.URL+"/app.css")
	if !r3.FromCache || string(r3.Body) != "body of /app.css" {
		t.Fatalf("third fetch: fromCache=%v body=%q", r3.FromCache, r3.Body)
	}
	if n := srv.count("/app.css"); n != 1 {
		t.Fatalf("server hits = %d, want 1", n)
	}
	if s := f.CacheStats(); s.Hits != 2 || s.Entries != 1 {
		t.Fatalf("stats = %+v", s)
	}
}

func TestCacheLazyOnZeroFetcherAndDisable(t *testing.T) {
	srv := newCountingServer(t, nil)
	ctx := context.Background()

	var f Fetcher
	f.Get(ctx, srv.URL+"/lazy.js")
	r, err := f.Get(ctx, srv.URL+"/lazy.js")
	if err != nil || !r.FromCache {
		t.Fatalf("zero Fetcher: err=%v fromCache=%v", err, r != nil && r.FromCache)
	}

	d := New()
	d.DisableCache = true
	d.Get(ctx, srv.URL+"/off.js")
	r, err = d.Get(ctx, srv.URL+"/off.js")
	if err != nil || r.FromCache {
		t.Fatalf("DisableCache: err=%v fromCache=%v", err, r.FromCache)
	}
	if n := srv.count("/off.js"); n != 2 {
		t.Fatalf("DisableCache server hits = %d, want 2", n)
	}
}

func TestCacheBypass(t *testing.T) {
	hdr := map[string]http.Header{
		"/nostore.css":   {"Content-Type": {"text/css"}, "Cache-Control": {"no-store"}},
		"/nocache.css":   {"Content-Type": {"text/css"}, "Cache-Control": {"public, no-cache"}},
		"/maxage0.css":   {"Content-Type": {"text/css"}, "Cache-Control": {"max-age=0"}},
		"/cookie.css":    {"Content-Type": {"text/css"}, "Set-Cookie": {"SID=abc; Path=/"}},
		"/page.html":     {"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"max-age=3600"}},
		"/login":         {"Content-Type": {"text/html"}},
		"/xhtml":         {"Content-Type": {"application/xhtml+xml"}},
		"/vary.css":      {"Content-Type": {"text/css"}, "Vary": {"Accept-Encoding, Cookie"}},
		"/pragma.css":    {"Content-Type": {"text/css"}, "Pragma": {"no-cache"}},
		"/api/data":      {"Content-Type": {"application/json"}},
		"/redirect.css":  nil, // 302 to /target.css
		"/notfound.css":  nil,
		"/immutable.htm": {"Content-Type": {"text/html"}, "Cache-Control": {"max-age=600, immutable"}},
	}
	srv := newCountingServer(t, hdr)
	f := New()
	ctx := context.Background()

	for _, p := range []string{"/nostore.css", "/nocache.css", "/maxage0.css", "/cookie.css", "/page.html",
		"/login", "/xhtml", "/vary.css", "/pragma.css", "/api/data", "/redirect.css"} {
		for i := 0; i < 2; i++ {
			r, err := f.Get(ctx, srv.URL+p)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			if r.FromCache {
				t.Errorf("%s: served from cache", p)
			}
		}
		if n := srv.count(p); n != 2 {
			t.Errorf("%s: server hits = %d, want 2", p, n)
		}
	}

	// HTML explicitly marked immutable is cacheable.
	f.Get(ctx, srv.URL+"/immutable.htm")
	if r, _ := f.Get(ctx, srv.URL+"/immutable.htm"); !r.FromCache {
		t.Error("immutable HTML not cached")
	}

	// POST, request-side no-cache and Authorization never use the cache.
	f.Get(ctx, srv.URL+"/app.css")
	for _, req := range []Request{
		{Method: http.MethodPost, URL: srv.URL + "/app.css", Body: []byte("x")},
		{URL: srv.URL + "/app.css", Header: http.Header{"Cache-Control": {"no-cache"}}},
		{URL: srv.URL + "/app.css", Header: http.Header{"Authorization": {"Bearer t"}}},
		{URL: srv.URL + "/app.css", Header: http.Header{"Range": {"bytes=0-1"}}},
	} {
		r, err := f.Do(ctx, req)
		if err != nil || r.FromCache {
			t.Errorf("%s %v: err=%v fromCache=%v", req.Method, req.Header, err, r != nil && r.FromCache)
		}
	}
	if n := srv.count("/app.css"); n != 5 {
		t.Errorf("/app.css hits = %d, want 5", n)
	}
}

func TestCacheTTLExpiry(t *testing.T) {
	hdr := map[string]http.Header{
		"/a30.css":  {"Content-Type": {"text/css"}, "Cache-Control": {"public, max-age=30"}},
		"/a1.css":   {"Content-Type": {"text/css"}, "Cache-Control": {"max-age=1"}},
		"/def.png":  {"Content-Type": {"image/png"}},
		"/year.js":  {"Content-Type": {"application/javascript"}, "Cache-Control": {"max-age=31536000, immutable"}},
		"/blob.bin": {"Content-Type": {"application/octet-stream"}},
	}
	srv := newCountingServer(t, hdr)
	clk := &testClock{t: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}
	f := New()
	f.Now = clk.Now
	ctx := context.Background()
	for p := range hdr {
		f.Get(ctx, srv.URL+p)
	}
	fresh := func(p string) bool {
		r, err := f.Get(ctx, srv.URL+p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		return r.FromCache
	}

	clk.Advance(5 * time.Second) // t=5s: max-age=1 is clamped up to 10s
	if !fresh("/a1.css") || !fresh("/a30.css") || !fresh("/def.png") {
		t.Fatal("entries expired early at 5s")
	}
	clk.Advance(6 * time.Second) // t=11s
	if fresh("/a1.css") {
		t.Error("/a1.css still cached past the 10s floor")
	}
	if !fresh("/a30.css") {
		t.Error("/a30.css expired before 30s")
	}
	clk.Advance(20 * time.Second) // t=31s
	if fresh("/a30.css") {
		t.Error("/a30.css still cached past max-age=30")
	}
	clk.Advance(4*time.Minute + 28*time.Second) // t=4m59s
	if !fresh("/def.png") || !fresh("/blob.bin") {
		t.Error("default-TTL entries expired before 5m")
	}
	clk.Advance(2 * time.Second) // t=5m01s
	if fresh("/def.png") {
		t.Error("/def.png cached past the 5m default")
	}
	clk.Advance(23 * time.Hour) // ~23h05m
	if !fresh("/year.js") {
		t.Error("/year.js expired before the 24h cap")
	}
	clk.Advance(time.Hour)
	if fresh("/year.js") {
		t.Error("/year.js cached past the 24h cap")
	}
}

func TestCacheTTLRules(t *testing.T) {
	mk := func(url string, h http.Header) *Response {
		return &Response{URL: url, StatusCode: 200, Header: h, Body: []byte("x")}
	}
	cases := []struct {
		url  string
		h    http.Header
		ttl  time.Duration
		keep bool
	}{
		{"https://a.example/x.css", http.Header{"Content-Type": {"text/css"}}, cacheDefaultTTL, true},
		{"https://a.example/x", http.Header{"Content-Type": {"font/woff2"}}, cacheDefaultTTL, true},
		{"https://a.example/x", http.Header{"Content-Type": {"application/wasm"}, "Cache-Control": {"max-age=120"}}, 2 * time.Minute, true},
		{"https://a.example/logo.svg", http.Header{"Content-Type": {"text/plain"}}, cacheDefaultTTL, true},
		{"https://a.example/x", http.Header{"Content-Type": {"text/plain"}}, 0, false},
		{"https://a.example/x.js", http.Header{"Content-Type": {"text/javascript"}, "Cache-Control": {"max-age=999999"}}, cacheMaxTTL, true},
		{"https://a.example/x.js", http.Header{"Content-Type": {"text/javascript"}, "Cache-Control": {"max-age=abc"}}, 0, false},
		{"https://a.example/x.js", http.Header{"Content-Type": {"text/javascript"}, "Cache-Control": {"No-Store"}}, 0, false},
		{"https://a.example/x.js", http.Header{"Content-Type": {"text/javascript"}, "Vary": {"*"}}, 0, false},
		{"https://a.example/i.html", http.Header{"Content-Type": {"text/html"}, "Cache-Control": {"immutable"}}, cacheDefaultTTL, true},
	}
	for _, c := range cases {
		ttl, ok := cacheTTL(c.url, mk(c.url, c.h))
		if ok != c.keep || ttl != c.ttl {
			t.Errorf("%s %v: got (%v,%v), want (%v,%v)", c.url, c.h, ttl, ok, c.ttl, c.keep)
		}
	}
	// Non-200, redirected and oversized responses are never kept.
	r := mk("https://a.example/x.css", http.Header{"Content-Type": {"text/css"}})
	r.StatusCode = 203
	if _, ok := cacheTTL(r.URL, r); ok {
		t.Error("203 kept")
	}
	r = mk("https://a.example/y.css", http.Header{"Content-Type": {"text/css"}})
	if _, ok := cacheTTL("https://a.example/x.css", r); ok {
		t.Error("redirected response kept")
	}
	r = mk("https://a.example/x.css", http.Header{"Content-Type": {"text/css"}})
	r.Body = make([]byte, CacheMaxEntry+1)
	if _, ok := cacheTTL(r.URL, r); ok {
		t.Error("oversized body kept")
	}
}

func TestLRUEviction(t *testing.T) {
	now := time.Now()
	exp := now.Add(time.Hour)
	res := func(n int) *Response {
		return &Response{URL: "u", StatusCode: 200, Body: make([]byte, n)}
	}

	// Entry-count bound: the least recently used entry goes first.
	c := newLRUCache(1<<20, 3, 1<<20)
	c.put("a", res(10), exp)
	c.put("b", res(10), exp)
	c.put("c", res(10), exp)
	if _, ok := c.get("a", now); !ok { // a is now most recent
		t.Fatal("a missing")
	}
	c.put("d", res(10), exp)
	if _, ok := c.get("b", now); ok {
		t.Error("b (LRU) not evicted")
	}
	for _, k := range []string{"a", "c", "d"} {
		if _, ok := c.get(k, now); !ok {
			t.Errorf("%s evicted", k)
		}
	}

	// Byte bound.
	c = newLRUCache(300, 100, 200)
	c.put("a", res(100), exp)
	c.put("b", res(100), exp)
	c.put("c", res(100), exp) // ~306 bytes with keys and URLs: a goes
	if _, ok := c.get("a", now); ok {
		t.Error("a not evicted by byte bound")
	}
	if s := c.stats(); s.Bytes > 300 || s.Entries != 2 {
		t.Errorf("stats after byte eviction = %+v", s)
	}

	// Oversized single entry is refused and evicts nothing.
	c.put("big", res(250), exp)
	if _, ok := c.get("big", now); ok {
		t.Error("oversized entry stored")
	}
	if s := c.stats(); s.Entries != 2 {
		t.Errorf("oversized put changed entries: %+v", s)
	}

	// Replacing a key keeps byte accounting exact.
	c = newLRUCache(1<<20, 10, 1<<20)
	c.put("a", res(100), exp)
	c.put("a", res(50), exp)
	if s := c.stats(); s.Entries != 1 || s.Bytes != entrySize("a", res(50)) {
		t.Errorf("replace accounting = %+v", s)
	}
	c.purge()
	if s := c.stats(); s.Entries != 0 || s.Bytes != 0 {
		t.Errorf("after purge = %+v", s)
	}
}

// waitWaiters blocks until n callers have joined the flight for key.
func waitWaiters(t *testing.T, f *Fetcher, key string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		f.flight.mu.Lock()
		c := f.flight.m[key]
		got := 0
		if c != nil {
			got = c.waiters
		}
		f.flight.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d waiters on %q", n, key)
}

func TestSingleflightDedupesConcurrentSubresources(t *testing.T) {
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-store") // shared in flight, still never cached
		_, _ = w.Write([]byte("console.log(1)"))
	}))
	defer srv.Close()

	f := New()
	target := srv.URL + "/bundle.js"
	const n = 8
	var wg sync.WaitGroup
	results := make([]*Response, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.GetFrom(context.Background(), target, srv.URL+"/")
		}(i)
	}
	key, _ := flightKey(Request{URL: target}, mustParse(t, target))
	waitWaiters(t, f, key, n-1)
	close(release)
	wg.Wait()

	if h := hits.Load(); h != 1 {
		t.Fatalf("server hits = %d, want 1", h)
	}
	for i := 0; i < n; i++ {
		if errs[i] != nil || string(results[i].Body) != "console.log(1)" {
			t.Fatalf("caller %d: err=%v body=%q", i, errs[i], results[i].Body)
		}
	}
	// Every caller owns its body.
	results[0].Body[0] = 'X'
	for i := 1; i < n; i++ {
		if results[i].Body[0] != 'c' {
			t.Fatalf("caller %d shares caller 0's body", i)
		}
	}
	if s := f.CacheStats(); s.Shared != n-1 || s.Entries != 0 {
		t.Fatalf("stats = %+v", s)
	}
}

func TestSingleflightLeaderCancelledWaiterRetries(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	defer srv.Close()

	f := New()
	target := srv.URL + "/logo.png"
	leaderCtx, cancel := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		_, err := f.Get(leaderCtx, target)
		leaderDone <- err
	}()
	key, _ := flightKey(Request{URL: target}, mustParse(t, target))
	for hits.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	waiterDone := make(chan *Response, 1)
	go func() {
		r, err := f.Get(context.Background(), target)
		if err != nil {
			t.Errorf("waiter: %v", err)
		}
		waiterDone <- r
	}()
	waitWaiters(t, f, key, 1)
	cancel()
	if err := <-leaderDone; err == nil {
		t.Fatal("cancelled leader returned no error")
	}
	r := <-waiterDone
	if r == nil || string(r.Body) != "png" {
		t.Fatalf("waiter result = %+v", r)
	}
	if h := hits.Load(); h != 2 {
		t.Fatalf("server hits = %d, want 2", h)
	}
}

func TestFlightKeyOnlyForPlainSubresources(t *testing.T) {
	u := mustParse(t, "https://a.example/page")
	if _, ok := flightKey(Request{URL: u.String()}, u); ok {
		t.Error("document request shared")
	}
	if _, ok := flightKey(Request{URL: u.String(), Dest: "script"}, u); !ok {
		t.Error("script request not shared")
	}
	js := mustParse(t, "https://a.example/app.js")
	if _, ok := flightKey(Request{URL: js.String(), Header: http.Header{"X-Csrf": {"t"}}}, js); ok {
		t.Error("request with custom header shared")
	}
	a, _ := flightKey(Request{URL: js.String()}, js)
	b, _ := flightKey(Request{URL: js.String(), OmitCredentials: true}, js)
	if a == b {
		t.Error("credentialed and uncredentialed requests share a key")
	}
}

func TestTrackerBlocklist(t *testing.T) {
	blocked := []string{
		"https://collector.github.com/github/collect",
		"https://www.googletagmanager.com/gtm.js?id=GTM-X",
		"https://www.google-analytics.com/analytics.js",
		"https://region1.analytics.google.com/g/collect",
		"https://analytics.google.com/g/collect",
		"https://securepubads.g.doubleclick.net/tag/js/gpt.js",
		"https://pagead2.googlesyndication.com/pagead/js/adsbygoogle.js",
		"https://www.googleadservices.com/pagead/conversion.js",
		"https://connect.facebook.net/en_US/sdk.js",
		"https://static.hotjar.com/c/hotjar-1.js",
		"https://script.hotjar.com/modules.js",
		"https://cdn.segment.com/analytics.js/v1/x/analytics.min.js",
		"https://api.segment.io/v1/t",
		"https://www.clarity.ms/tag/abc",
		"https://bat.bing.com/bat.js",
		"https://o123.ingest.sentry.io/api/1/envelope/",
		"https://browser.sentry-cdn.com/7.0.0/bundle.min.js",
		"https://js-agent.newrelic.com/nr-1.js",
		"https://bam.nr-data.net/1/abc",
		"https://edge.fullstory.com/s/fs.js",
		"https://api-js.mixpanel.com/track",
		"https://cdn.amplitude.com/libs/amplitude.js",
		"https://plausible.io/js/script.js",
		"https://secure.quantserve.com/quant.js",
		"https://sb.scorecardresearch.com/beacon.js",
		"https://static.ads-twitter.com/uwt.js",
		"https://analytics.tiktok.com/i18n/pixel/events.js",
		"https://GOOGLETAGMANAGER.COM./gtm.js",
	}
	for _, u := range blocked {
		if !IsTrackerURL(u) {
			t.Errorf("not blocked: %s", u)
		}
	}
	allowed := []string{
		"https://accounts.google.com/v3/signin/identifier",
		"https://accounts.google.com/ServiceLogin?continue=https://www.youtube.com/",
		"https://gstatic.com/x.js",
		"https://ssl.gstatic.com/accounts/ui/logo.png",
		"https://www.gstatic.com/_/mss/boq-identity/_/js/k=boq.js",
		"https://fonts.gstatic.com/s/roboto/v30/x.woff2",
		"https://www.youtube.com/watch?v=abc",
		"https://youtube.com/",
		"https://m.youtube.com/s/player/base.js",
		"https://rr1---sn-abc.googlevideo.com/videoplayback?id=1",
		"https://i.ytimg.com/vi/abc/hqdefault.jpg",
		"https://github.com/login",
		"https://github.com/session",
		"https://api.github.com/graphql",
		"https://github.githubassets.com/assets/app.js",
		"https://avatars.githubusercontent.com/u/1?v=4",
		"https://raw.githubusercontent.com/o/r/main/README.md",
		"https://en.wikipedia.org/wiki/Go_(programming_language)",
		"https://upload.wikimedia.org/x.png",
		"https://www.google.com/search?q=go",
		"https://example.com/analytics/page", // path words alone are not trackers
	}
	for _, u := range allowed {
		if IsTrackerURL(u) {
			t.Errorf("wrongly blocked: %s", u)
		}
	}
}

func TestTrackerBlockingSkipsNetworkAndCache(t *testing.T) {
	f := New()
	f.BlockTrackers = true
	r, err := f.Get(context.Background(), "https://www.googletagmanager.com/gtm.js")
	if err != nil || r.StatusCode != 204 || f.BlockedCount.Load() != 1 {
		t.Fatalf("blocked fetch: err=%v status=%d count=%d", err, r.StatusCode, f.BlockedCount.Load())
	}
	if s := f.CacheStats(); s.Entries != 0 {
		t.Fatalf("blocked response cached: %+v", s)
	}
}

func TestBuildClientPoolTuning(t *testing.T) {
	f := New()
	wt, ok := f.client().Transport.(*wrappedTransport)
	if !ok {
		t.Fatalf("unexpected transport type %T", f.client().Transport)
	}
	tr, ok := wt.base.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected base transport type %T", wt.base)
	}
	if tr.MaxIdleConns != 128 || tr.MaxIdleConnsPerHost != 16 || tr.MaxConnsPerHost != 16 || tr.IdleConnTimeout != 90*time.Second {
		t.Fatalf("pool = %d/%d/%d/%v", tr.MaxIdleConns, tr.MaxIdleConnsPerHost, tr.MaxConnsPerHost, tr.IdleConnTimeout)
	}
}

func TestSetCookieJarPurgesCache(t *testing.T) {
	srv := newCountingServer(t, nil)
	f := New()
	f.Get(context.Background(), srv.URL+"/a.css")
	if f.CacheStats().Entries != 1 {
		t.Fatal("not cached")
	}
	f.SetCookieJar(f.Cookies)
	if f.CacheStats().Entries != 0 {
		t.Fatal("SetCookieJar did not purge")
	}
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
