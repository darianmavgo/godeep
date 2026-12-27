package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Where a service worker's answer leads, the page follows it, and not for ever.
func TestWorkerRedirects(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, `oninstall = () => skipWaiting(); onactivate = (e) => e.waitUntil(clients.claim());
				onfetch = (e) => { const p = new URL(e.request.url).pathname;
					if (p === "/a") e.respondWith(Response.redirect("/b"));
					if (p === "/c") e.respondWith(Response.redirect("/served"));
					if (p === "/round") e.respondWith(Response.redirect("/round"));
					if (p === "/b") e.respondWith(new Response("made " + e.request.method)); };`)
		case "/served":
			asked.Add(1)
			io.WriteString(w, "served")
		default:
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!doctype html><title>waits</title><script>(async () => {
				const s = navigator.serviceWorker, there = new Promise((r) => { s.oncontrollerchange = r; });
				await s.register("/sw.js");
				if (!s.controller) await there;
				const get = (u, o) => fetch(u, o).then((r) => r.text().then((x) => x + " " + r.status), (e) => e.name);
				const l = [await get("/a"), await get("/a", { method: "POST", body: "x" }), await get("/c"), await get("/round")];
				document.title = l.join(", ");
			})().catch((e) => { document.title = "failed " + e; });</script>`)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true, Broadcast: NewBroadcastBus()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if got, _ = p.EvalV8(t.Context(), "document.title"); !strings.Contains(got, "waits") {
			break
		}
	}
	if want := "made GET 200, made GET 200, served 200, TypeError"; !strings.Contains(got, want) || asked.Load() != 1 {
		t.Errorf("got %s, and the server was asked %d times", got, asked.Load())
	}
}
