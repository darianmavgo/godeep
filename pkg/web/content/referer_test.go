package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// Subresources (style sheets, scripts, images, frames, CSS url()s) carry the
// Referer Chromium sends under strict-origin-when-cross-origin, and the
// Network log records it for godev webref netdiff.
func TestSubresourceReferer(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	record := func(prefix string, r *http.Request) {
		mu.Lock()
		seen[prefix+r.URL.Path] = r.Header.Get("Referer")
		mu.Unlock()
	}
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("cdn", r)
		switch r.URL.Path {
		case "/lib.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`window.libLoaded = true;`))
		case "/cdn.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`p { color: red; }`))
		}
	}))
	defer cdn.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("", r)
		switch r.URL.Path {
		case "/site.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`body { margin: 0; }`))
		case "/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`window.appLoaded = true;`))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><head>
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="` + cdn.URL + `/cdn.css">
<script src="/app.js"></script>
<script src="` + cdn.URL + `/lib.js"></script>
</head><body><p>hi</p></body></html>`))
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/page?q=1#frag", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	full := srv.URL + "/page?q=1"
	want := map[string]string{
		"/page":       "", // the navigation itself has no referrer
		"/site.css":   full,
		"/app.js":     full,
		"cdn/cdn.css": srv.URL + "/",
		"cdn/lib.js":  srv.URL + "/",
	}
	mu.Lock()
	for k, w := range want {
		if got, ok := seen[k]; !ok || got != w {
			t.Errorf("%s: Referer = %q (requested %v), want %q", k, got, ok, w)
		}
	}
	mu.Unlock()

	logged := map[string]string{}
	for _, e := range p.Network {
		logged[e.URL] = e.Referer
	}
	if got := logged[srv.URL+"/app.js"]; got != full {
		t.Errorf("Network log Referer for app.js = %q, want %q", got, full)
	}
	if got := logged[cdn.URL+"/lib.js"]; got != srv.URL+"/" {
		t.Errorf("Network log Referer for lib.js = %q, want %q", got, srv.URL+"/")
	}
}

// CSS url(...) references (background-image, mask-image) in external stylesheets
// resolve relative to the stylesheet URL and send the stylesheet URL as Referer
// (subject to strict-origin-when-cross-origin / page Referrer-Policy), while
// inline <style> url(...) references send the document URL as Referer.
func TestCSSStylesheetURLRefererAndResolution(t *testing.T) {
	pngBytes := solidPNG(t, magenta, 8, 8)
	var mu sync.Mutex
	seenRef := map[string]string{}
	seenOrigin := map[string]string{}
	record := func(prefix string, r *http.Request) {
		mu.Lock()
		seenRef[prefix+r.URL.Path] = r.Header.Get("Referer")
		seenOrigin[prefix+r.URL.Path] = r.Header.Get("Origin")
		mu.Unlock()
	}

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("cdn", r)
		switch r.URL.Path {
		case "/cdn-bg.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("", r)
		switch r.URL.Path {
		case "/static/css/site.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`
				.bg { width: 8px; height: 8px; background-image: url(../img/bg.png); }
				.icon { width: 8px; height: 8px; mask-image: url(/w/icon.png); }
				.cdn { width: 8px; height: 8px; background-image: url(` + cdn.URL + `/cdn-bg.png); }
			`))
		case "/static/img/bg.png", "/w/icon.png", "/inline.png", "/doc-img.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/wiki/Go":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><head>
<link rel="stylesheet" href="/static/css/site.css?v=1">
<style>.inl { width: 8px; height: 8px; background-image: url(/inline.png); }</style>
</head><body>
<div class="bg"></div>
<div class="icon"></div>
<div class="cdn"></div>
<div class="inl"></div>
<img src="/doc-img.png">
</body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/wiki/Go", Options{ViewportWidth: 800, NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	docURL := srv.URL + "/wiki/Go"
	sheetURL := srv.URL + "/static/css/site.css?v=1"

	wantRef := map[string]string{
		"/static/css/site.css": docURL,
		"/static/img/bg.png":   sheetURL,      // relative ../img/bg.png resolved against stylesheet + sheet Referer
		"/w/icon.png":          sheetURL,      // mask-image sends sheet Referer
		"cdn/cdn-bg.png":       srv.URL + "/", // cross-origin from stylesheet -> strict-origin-when-cross-origin
		"/inline.png":          docURL,        // inline <style> sends document Referer
		"/doc-img.png":         docURL,        // <img> sends document Referer
	}
	mu.Lock()
	for k, w := range wantRef {
		if got, ok := seenRef[k]; !ok || got != w {
			t.Errorf("%s: Referer = %q (requested=%v), want %q", k, got, ok, w)
		}
	}
	if got := seenOrigin["/w/icon.png"]; got != srv.URL {
		t.Errorf("/w/icon.png (mask-image): Origin = %q, want %q", got, srv.URL)
	}
	mu.Unlock()

	loggedRef := map[string]string{}
	loggedOrig := map[string]string{}
	for _, e := range p.Network {
		loggedRef[e.URL] = e.Referer
		loggedOrig[e.URL] = e.Origin
	}
	if got := loggedRef[srv.URL+"/static/img/bg.png"]; got != sheetURL {
		t.Errorf("Network log Referer for bg.png = %q, want %q", got, sheetURL)
	}
	if got := loggedRef[srv.URL+"/w/icon.png"]; got != sheetURL {
		t.Errorf("Network log Referer for icon.png = %q, want %q", got, sheetURL)
	}
	if got := loggedOrig[srv.URL+"/w/icon.png"]; got != srv.URL {
		t.Errorf("Network log Origin for icon.png = %q, want %q", got, srv.URL)
	}
	if got := loggedRef[srv.URL+"/doc-img.png"]; got != docURL {
		t.Errorf("Network log Referer for doc-img.png = %q, want %q", got, docURL)
	}
}

// External stylesheet url(...) fetches follow the stylesheet's own
// Referrer-Policy response header (defaulting to strict-origin-when-cross-origin),
// independent of the document's <meta name="referrer" content="origin"> (as on HN).
func TestCSSStylesheetOwnReferrerPolicyIndependentOfDocumentMeta(t *testing.T) {
	pngBytes := solidPNG(t, magenta, 8, 8)
	var mu sync.Mutex
	seenRef := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenRef[r.URL.Path] = r.Header.Get("Referer")
		mu.Unlock()
		switch r.URL.Path {
		case "/news.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`.tri { width: 8px; height: 8px; background: url("triangle.png") no-repeat; }`))
		case "/strict.css":
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Referrer-Policy", "no-referrer")
			_, _ = w.Write([]byte(`.noref { width: 8px; height: 8px; background: url("noref.png") no-repeat; }`))
		case "/triangle.png", "/noref.png", "/logo.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/news":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><head>
<meta name="referrer" content="origin">
<link rel="stylesheet" href="/news.css?v=abc">
<link rel="stylesheet" href="/strict.css">
</head><body>
<div class="tri"></div>
<div class="noref"></div>
<img src="/logo.png">
</body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/news", Options{ViewportWidth: 800, NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	mu.Lock()
	defer mu.Unlock()
	if got, want := seenRef["/logo.png"], srv.URL+"/"; got != want {
		t.Errorf("/logo.png Referer = %q, want %q (document meta origin)", got, want)
	}
	if got, want := seenRef["/triangle.png"], srv.URL+"/news.css?v=abc"; got != want {
		t.Errorf("/triangle.png Referer = %q, want %q (full stylesheet URL)", got, want)
	}
	if got := seenRef["/noref.png"]; got != "" {
		t.Errorf("/noref.png Referer = %q, want empty (stylesheet Referrer-Policy: no-referrer)", got)
	}
}

// <link rel="preload" as="style|script|image|font"> preloads declared assets
// and deduplicates URLs already referenced by <link rel="stylesheet"> or <img>.
func TestHTMLPreloadScanner(t *testing.T) {
	pngBytes := solidPNG(t, magenta, 8, 8)
	var mu sync.Mutex
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		counts[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/dup.css", "/extra.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`body { margin: 0; }`))
		case "/pre.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`/* preloaded */`))
		case "/hero.png", "/dup.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/font.woff2":
			w.Header().Set("Content-Type", "font/woff2")
			_, _ = w.Write([]byte("wOF2"))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><head>
<link rel="preload" href="/dup.css" as="style">
<link rel="stylesheet" href="/dup.css">
<link rel="preload" href="/extra.css" as="style">
<link rel="preload" href="/pre.js" as="script">
<link rel="preload" href="/hero.png" as="image">
<link rel="preload" href="/dup.png" as="image">
<link rel="preload" href="/font.woff2" as="font" crossorigin>
</head><body><img src="/dup.png"></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 800, NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// As in Chromium, preloads don't hold up the load event ("Preload requests
	// should not block the load event", resource_fetcher.cc), so they may be
	// asked for after it.
	paths := []string{"/dup.css", "/extra.css", "/pre.js", "/hero.png", "/dup.png", "/font.woff2"}
	asked := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(counts)
	}
	for end := time.Now().Add(10 * time.Second); asked() < len(paths)+1 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range paths {
		if got := counts[path]; got != 1 {
			t.Errorf("%s requested %d times, want 1", path, got)
		}
	}
}

// A file preloaded but never answered doesn't keep the page from loading.
func TestPreloadDoesNotHoldTheLoad(t *testing.T) {
	asked, end := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/font.woff2" {
			close(asked)
			<-end
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><link rel="preload" href="/font.woff2" as="font" crossorigin><p>shown`))
	}))
	defer srv.Close()
	defer close(end)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatalf("the load waited for the preload: %v", err)
	}
	defer p.Close()
	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		t.Error("the preload was never asked for")
	}
}
