package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What a service worker puts in a cache, its pages find there, and a worker that
// skips waiting takes over from the one before.
func TestServiceWorkerCachesAndTakesOver(t *testing.T) {
	version := make(chan string, 1)
	version <- "one"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sw.js":
			v := <-version
			version <- v
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `oninstall = (e) => { skipWaiting(); e.waitUntil(caches.open("c").then((c) => c.put("/kept", new Response("`+v+`", { headers: { "x-v": "`+v+`" } })))); };
			onactivate = (e) => e.waitUntil(clients.claim());
			onfetch = (e) => { if (e.request.url.includes("kept")) e.respondWith(caches.match(e.request, { ignoreSearch: true })); };`)
		case "/two":
			<-version
			version <- "two"
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<body><p id=out>-</p><script>(async () => {
				const sw = navigator.serviceWorker, out = [], change = () => new Promise((r) => sw.addEventListener("controllerchange", r, { once: true }));
				let c = change();
				const reg = await sw.register("/sw.js");
				await c;
				out.push(sw.controller.state !== "installing", await (await fetch("/kept?q")).text(), await (await caches.match("/kept")).text());
				const old = sw.controller;
				await fetch("/two");
				c = change();
				await reg.update();
				await c;
				out.push(old !== sw.controller, old.state, (await fetch("/kept")).headers.get("x-v"), (await (await caches.open("c")).keys()).length);
				document.getElementById("out").textContent = out.join();
			})().catch((e) => { document.getElementById("out").textContent = "failed: " + e; });</script>`)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	text := "-"
	for end := time.Now().Add(10 * time.Second); strings.HasPrefix(text, "-") && time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		p.Tick()
		text = p.Doc.ByID("out").TextContent()
	}
	if want := "true,one,one,true,redundant,two,1"; text != want {
		t.Errorf("the page got %q, want %q", text, want)
	}
}
