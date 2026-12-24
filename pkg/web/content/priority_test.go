package content

import (
	"bytes"
	"context"
	"crypto/tls"
	"image"
	"image/color"
	"image/png"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What each part of a page is asked for with, as Chromium's ComputeLoadPriority
// has it.
func TestPriorities(t *testing.T) {
	const page = `<!doctype html><link rel=stylesheet href="/first.css"><link rel=stylesheet href="/low.css" fetchpriority=low>
		<link rel=preload as=font href="/a.woff2" crossorigin><style>div { width: 9px; height: 9px; background: url(/back.png) }</style>
		<script src="/first.js"></script><script src="/async.js" async></script><script src="/defer.js" defer></script>
		<script src="/unimportant.js" fetchpriority=low></script><script src="/important.js" defer fetchpriority=high></script>
		<body><div></div><img src="/small.png" width=10 height=10><img src="/1.png"><img src="/2.png"><img src="/low.png" fetchpriority=low>
		<img src="/high.png" fetchpriority=high><script src="/late.js"></script><link rel=stylesheet href="/late.css">
		<script type=module src="/late.mjs"></script><img src="/6.png"><img src="/7.png">
		<script>
			const s = document.createElement("script"); s.src = "/made.js"; document.head.append(s);
			fetch("/plain"); fetch("/unimportant", { priority: "low" });
			window.fetch = () => { throw 1 };
			document.title = [navigator.sendBeacon("/beacon", new Uint8Array([255, 0, 1])), navigator.sendBeacon("/big", "x".repeat(65537))].join();
		</script>`
	want := map[string]string{
		"/page": "u=0, i", "/first.css": "u=0", "/low.css": "u=1", "/a.woff2": "u=1", "/back.png": "i", "/first.js": "u=1", "/async.js": "", "/defer.js": "",
		"/unimportant.js": "", "/important.js": "u=1", "/small.png": "i", "/1.png": "u=2, i", "/2.png": "u=2, i", "/low.png": "i", "/high.png": "u=1, i",
		"/late.js": "u=2", "/late.css": "u=2", "/late.mjs": "u=1", "/6.png": "u=2, i", "/7.png": "i", "/made.js": "", "/plain": "u=1, i", "/unimportant": "i", "/beacon": "u=4, i",
	}
	pic := image.NewRGBA(image.Rect(0, 0, 200, 200))
	pic.Set(1, 1, color.White)
	var picture bytes.Buffer
	if err := png.Encode(&picture, pic); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		mu.Lock()
		got[r.URL.Path] = r.Header.Get("Priority")
		if r.URL.Path == "/beacon" && (body.String() != "\xff\x00\x01" || r.Header.Get("Content-Type") != "") {
			t.Errorf("the beacon has %q of type %q", body.String(), r.Header.Get("Content-Type"))
		}
		mu.Unlock()
		switch {
		case r.URL.Path == "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(page))
		case strings.HasSuffix(r.URL.Path, ".png"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(picture.Bytes())
		case strings.HasSuffix(r.URL.Path, ".css"):
			w.Header().Set("Content-Type", "text/css")
		default:
			w.Header().Set("Content-Type", "text/javascript")
		}
	}))
	defer srv.Close()
	f := fetch.New()
	f.Client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, ServerName: "example.com"},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", srv.Listener.Addr().String())
		}}}
	p, err := LoadWithOptions(t.Context(), "https://site.test/page", Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= len(want) {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if title := p.Title; title != "true,false" {
		t.Errorf("sendBeacon said %q", title)
	}
	for _, path := range slices.Sorted(maps.Keys(want)) {
		if have, asked := got[path]; !asked || have != want[path] {
			t.Errorf("%s: %q (asked: %v), want %q", path, have, asked, want[path])
		}
	}
	if _, sent := got["/big"]; sent {
		t.Error("a beacon of more than 64 KB was sent")
	}
}
