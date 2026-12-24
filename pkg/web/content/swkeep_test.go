package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// A service worker and its cache are there after the browser has been closed,
// and a new version of the script is found when a page comes.
func TestServiceWorkersAreKept(t *testing.T) {
	var version atomic.Value
	version.Store("one")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sw.js":
			v := version.Load().(string)
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `importScripts("/lib.js");
			oninstall = (e) => { skipWaiting(); e.waitUntil(caches.open("c").then((c) => c.put("/kept", new Response(new Uint8Array([104, 105, 0, 255]), { headers: { "x-v": lib + "`+v+`" } })))); };
			onactivate = (e) => e.waitUntil(clients.claim());
			onfetch = (e) => { if (e.request.url.includes("kept")) e.respondWith(caches.match(e.request)); };`)
		case "/lib.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `var lib = "lib-";`)
		case "/kept":
			http.NotFound(w, r)
		case "/first":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<title>-</title><script>(async () => {
				const taken = new Promise((yes) => navigator.serviceWorker.oncontrollerchange = yes);
				await navigator.serviceWorker.register("/sw.js");
				await taken;
				await (await caches.open("gone")).put("/x", new Response("x"));
				await caches.delete("gone");
				while (navigator.serviceWorker.controller.state !== "activated") await new Promise((yes) => setTimeout(yes, 5));
				document.title = "installed";
			})().catch((e) => document.title = "failed " + e)</script>`)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<title>-</title><script>(async () => {
				const c = navigator.serviceWorker.controller;
				const get = async () => { const r = await fetch("/kept"); return r.status + " " + r.headers.get("x-v") + " " + new Uint8Array(await r.arrayBuffer()).join(); };
				document.title = [c && c.state, await get(), (await caches.keys()).join()].join(" | ");
				if (!c) return;
				navigator.serviceWorker.oncontrollerchange = async () => document.title = "new " + await get();
			})().catch((e) => document.title = "failed " + e)</script>`)
		}
	}))
	defer srv.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	var bus *BroadcastBus
	open := func(path string) *Page {
		t.Helper()
		p, err := LoadWithOptions(t.Context(), srv.URL+path, Options{Fetcher: fetch.New(), WallClock: true, Store: st, Broadcast: bus})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	title := func(p *Page, want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(10 * time.Second); got != want && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			p.Tick()
			v, _ := p.EvalV8(context.Background(), "document.title")
			got = v
			if strings.HasPrefix(got, "failed") {
				break
			}
		}
		if got != want {
			t.Errorf("the page says %q, want %q", got, want)
		}
	}
	bus = NewBroadcastBus()
	p := open("/first")
	title(p, "installed")
	_ = p.Close()

	bus = NewBroadcastBus() // the browser is opened again
	p = open("/")
	title(p, "activated | 200 lib-one 104,105,0,255 | c")
	_ = p.Close()

	version.Store("two")
	bus = NewBroadcastBus()
	p = open("/")
	title(p, "new 200 lib-two 104,105,0,255")
	_ = p.Close()

	// A site without a page makes room for others; one with a page doesn't.
	bus = NewBroadcastBus()
	h := bus.serviceWorkers()
	h.mu.Lock()
	h.open(t.Context(), st, "https://other.test")
	h.cached += maxCaches
	made := h.room(&Page{origin: "https://other.test"}, 10)
	h.cached -= maxCaches
	left := h.cached
	h.mu.Unlock()
	h.save()
	if made || left != 0 {
		t.Errorf("room for more than the most: %v, %d bytes left of a site without a page", made, left)
	}
	if w, c, err := st.WebWorkers(t.Context(), settings.WebWorkerSite{Origin: srv.URL}); err != nil || len(w)+len(c) > 0 {
		t.Error("the database still has", len(w), len(c), err)
	}
}
