package content

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What a page sends and gets through a service worker is the same bytes: the
// worker passes on compressed requests as sites send them.
func TestServiceWorkerKeepsBytes(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `addEventListener("activate", (e) => e.waitUntil(clients.claim()));
			addEventListener("fetch", (e) => {
				if (e.request.url.includes("/new")) e.respondWith(fetch(new Request(e.request)));
				else if (e.request.url.includes("/api")) e.respondWith(fetch(e.request));
			});`)
		case "/api", "/new", "/plain":
			b, _ := io.ReadAll(r.Body)
			if zr, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
				b, _ = io.ReadAll(zr)
			}
			mu.Lock()
			got[r.URL.Path] = r.Method + " " + r.Header.Get("Content-Type") + " " + r.Header.Get("Content-Encoding") + " " + r.Header.Get("Cookie") + " " + string(b)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0, 255, 128, 13, 10, 0xc3})
		default:
			w.Header().Set("Set-Cookie", "a=b")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<body>-<script>(async () => {
				await navigator.serviceWorker.register("/sw.js"); await navigator.serviceWorker.ready;
				if (!navigator.serviceWorker.controller) await new Promise((r) => navigator.serviceWorker.addEventListener("controllerchange", r));
				const out = [];
				for (const to of ["/api", "/new", "/plain"]) {
					const zip = new Blob(['{"id":"é"}']).stream().pipeThrough(new CompressionStream("gzip"));
					const body = new Uint8Array(await new Response(zip).arrayBuffer());
					const r = await fetch(to, { method: "POST", body, mode: "same-origin", headers: { "Content-Type": "application/json", "Content-Encoding": "gzip" } });
					out.push(r.status, r.type, [...new Uint8Array(await r.arrayBuffer())].join(" "));
				}
				document.body.textContent = out.join();
			})().catch((e) => { document.body.textContent = "failed: " + e; });</script>`)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const back = "200,basic,0 255 128 13 10 195"
	text := "-"
	for end := time.Now().Add(10 * time.Second); strings.HasPrefix(text, "-") && time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		p.Tick()
		text = p.Doc.First("body").TextContent()
	}
	if text != back+","+back+","+back {
		t.Errorf("the page got %q", text)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, to := range []string{"/api", "/new", "/plain"} {
		if want := `POST application/json gzip a=b {"id":"é"}`; got[to] != want {
			t.Errorf("%s got %q, want %q", to, got[to], want)
		}
	}
}
