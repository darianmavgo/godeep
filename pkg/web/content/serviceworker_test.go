package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestServiceWorkerGoroutineLifecycleFetchAndMessaging(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write([]byte(`
			let installed = false;
			self.addEventListener("install", (e) => {
				e.waitUntil(Promise.resolve().then(() => { installed = true; }));
			});
			self.addEventListener("activate", (e) => {
				e.waitUntil(clients.claim());
			});
			self.addEventListener("fetch", (e) => {
				if (e.request.url.endsWith("/api/intercepted")) {
					e.respondWith(new Response(JSON.stringify({ from: "sw", installed }), {
						status: 200,
						headers: { "Content-Type": "application/json", "X-SW": "yes" }
					}));
				}
			});
			self.addEventListener("message", (e) => {
				e.source.postMessage({ pong: (e.data && e.data.ping || 0) + 1 });
			});
		`))
	})
	mux.HandleFunc("/api/real", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("from-server"))
	})
	mux.HandleFunc("/api/intercepted", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("server-fallback"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><div id="out">pending</div><script>
			(async () => {
				const el = document.getElementById("out");
				el.textContent = "step1:register";
				const reg = await navigator.serviceWorker.register("/sw.js");
				el.textContent = "step2:ready";
				const readyReg = await navigator.serviceWorker.ready;
				if (!navigator.serviceWorker.controller) await new Promise((r) => navigator.serviceWorker.addEventListener("controllerchange", r));
				el.textContent = "step3:fetch1";
				const r1 = await fetch("/api/intercepted");
				const t1 = await r1.text();
				const h1 = r1.headers.get("x-sw");
				el.textContent = "step4:fetch2";
				const r2 = await fetch("/api/real");
				const t2 = await r2.text();

				el.textContent = "step5:msg";
				const pong = await new Promise((resolve) => {
					navigator.serviceWorker.addEventListener("message", (ev) => resolve(ev.data.pong));
					navigator.serviceWorker.controller.postMessage({ ping: 41 });
				});

				el.textContent = "step6:unreg";
				const unreg = await reg.unregister();
				const r3 = await fetch("/api/intercepted");
				const t3 = await r3.text();

				el.textContent = JSON.stringify({
					scopeOK: reg.scope.endsWith("/") && readyReg === reg,
					t1, h1, t2, pong, unreg, t3,
					controllerAfter: navigator.serviceWorker.controller !== null && (await navigator.serviceWorker.getRegistration()) === undefined,
				});
			})().catch((e) => {
				document.getElementById("out").textContent = "ERR:" + e;
			});
		</script></body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	deadline := time.Now().Add(5 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		p.Tick()
		if el := p.Doc.ByID("out"); el != nil {
			out = el.TextContent()
			if strings.HasPrefix(out, "{") || strings.HasPrefix(out, "ERR:") {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	for _, want := range []string{
		`"scopeOK":true`,
		`\"from\":\"sw\"`,
		`\"installed\":true`,
		`"h1":"yes"`,
		`"t2":"from-server"`,
		`"pong":42`,
		`"unreg":true`,
		`"t3":"{\"from\":\"sw\",\"installed\":true}"`,
		`"controllerAfter":true`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("service worker output missing %s:\n%s\nJSErrors: %v\nConsole: %v", want, out, p.JSErrors, p.Console)
		}
	}
}
