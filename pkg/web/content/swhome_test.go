package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A service worker goes on when its page is gone, also in the middle of being
// installed. It ends when it has nothing to do, not before what an event waits
// for is done, and with its home.
func TestServiceWorkerOutlivesPage(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	mayGo := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/javascript")
		switch r.URL.Path {
		case "/sw.js":
			_, _ = io.WriteString(w, `importScripts("/lib.js");
				let n = 0;
				oninstall = () => skipWaiting();
				onactivate = (e) => e.waitUntil(clients.claim());
				onfetch = (e) => {
					const p = new URL(e.request.url).pathname;
					if (p === "/count") e.respondWith(new Response(String(++n)));
					if (p === "/long") {
						e.respondWith(new Response("long"));
						e.waitUntil(new Promise((r) => setTimeout(r, 700)).then(() => { n += 100; }));
					}
				};`)
		case "/lib.js":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-mayGo:
			case <-r.Context().Done():
			}
			_, _ = io.WriteString(w, "var lib = 1")
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>-</title><script>
				const get = (u) => fetch(u).then((r) => r.text());
				(async () => {
					const s = navigator.serviceWorker;
					await s.register("/sw.js");
					if (!s.controller) await new Promise((r) => { s.oncontrollerchange = r; });
					document.title = await get("/count");
				})().catch((e) => { document.title = "failed " + e; });
			</script>`)
		}
	}))
	defer srv.Close()

	var running sync.WaitGroup
	bus := NewBroadcastBus()
	bus.Outlive(t.Context(), func(fn func(context.Context)) { running.Go(func() { fn(t.Context()) }) })
	bus.home.idle = time.Minute // the pages may take their time
	eval := func(p *Page, js string) string { s, _ := p.EvalV8(t.Context(), js); return s }
	open := func() *Page {
		p, err := LoadWithOptions(t.Context(), srv.URL+"/page", Options{Fetcher: fetch.New(), WallClock: true, Broadcast: bus})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	until := func(p *Page, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s: %q", what, eval(p, "document.title"))
			}
			p.Tick()
		}
	}
	title := func(p *Page, want string) {
		t.Helper()
		until(p, want, func() bool { return eval(p, "document.title") == want })
	}

	p := open()
	until(p, "request for lib.js", func() bool { mu.Lock(); defer mu.Unlock(); return asked["/lib.js"] == 1 })
	_ = p.Close()
	close(mayGo)
	p = open()
	title(p, "1")
	_ = p.Close()
	p = open() // the same worker, which has counted
	title(p, "2")
	mu.Lock()
	if asked["/sw.js"] != 1 || asked["/lib.js"] != 1 || asked["/count"] != 0 {
		t.Errorf("the server was asked for %v", asked)
	}
	mu.Unlock()

	worker := func() *worker {
		h := bus.serviceWorkers()
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.regs[0].active.w
	}
	first := worker()
	first.mu.Lock()
	bus.home.idle = 300 * time.Millisecond // from its next event on
	first.mu.Unlock()
	eval(p, `get("/long").then((s) => { document.title = s; }); 0`)
	title(p, "long")
	time.Sleep(450 * time.Millisecond) // longer than it may be idle
	if first.isEnded() {
		t.Error("it ended while an event went on")
	}
	until(p, "end of the idle worker", first.isEnded)
	eval(p, `get("/count").then((s) => { document.title = s; }); 0`)
	title(p, "1") // begun again
	if worker() == first {
		t.Error("the same worker")
	}
	_ = p.Close()

	bus.Close()
	done := make(chan struct{})
	go func() { running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("something still runs after the home has ended")
	}
}

// What a service worker says after its page is gone is shown in the page that
// is there then, and in none if there is none.
func TestServiceWorkerTellsAnotherPage(t *testing.T) {
	bus := NewBroadcastBus()
	bus.Outlive(t.Context(), func(fn func(context.Context)) { go fn(t.Context()) })
	defer bus.Close()
	open := func() *Page {
		p, err := LoadHTMLWithOptions(t.Context(), "https://app.test/", "<!doctype html>", Options{Broadcast: bus})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := open()
	host := p.swHub().host(p)
	_ = p.Close()
	host.AddConsole("log", "nobody")
	q := open()
	defer q.Close()
	q.swHub()
	host.AddConsole("log", "hello")
	var all []string
	for _, c := range q.Console {
		all = append(all, c.Text)
	}
	if s := strings.Join(all, ","); s != "hello" {
		t.Errorf("the page shows %q", s)
	}
}
