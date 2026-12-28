package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
	"weak"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
)

// A page that is closed is freed, with its JavaScript engine, whatever its
// scripts left running or registered.
func TestClosedPagesAreFreed(t *testing.T) {
	for _, x := range []struct{ name, script string }{
		{"plain", `window.keep = document.body`},
		{"timers", `setInterval(() => window.n = 1, 5); setTimeout(() => 1, 1e6); requestAnimationFrame(function f() { requestAnimationFrame(f) })`},
		{"promises", `window.p = new Promise(() => {}); (async () => { await p; window.x = 1 })()`},
		{"canvas", `window.c = document.createElement('canvas').getContext('2d'); c.fillRect(0, 0, 5, 5); c.fillText('hi', 1, 9)`},
		{"registry", `window.k = {}; window.r = new FinalizationRegistry(() => {}); r.register(k, k2 = {}); r.register(document.body, 1)`},
		{"weak", `window.w = new WeakRef(document.body); window.m = new WeakMap([[document.body, window]])`},
		{"observers", `new MutationObserver(() => window).observe(document, { childList: true, subtree: true });
			new ResizeObserver(() => window).observe(document.body); new IntersectionObserver(() => window).observe(document.body)`},
		{"channels", `window.mc = new MessageChannel(); mc.port1.onmessage = () => window; mc.port2.postMessage(1);
			window.bc = new BroadcastChannel('x'); bc.onmessage = () => window`},
		{"worker", `window.wk = new Worker(URL.createObjectURL(new Blob(['setInterval(() => postMessage(1), 5)']))); wk.onmessage = () => window.got = 1`},
		{"frame", `const f = document.createElement('iframe'); f.srcdoc = '<script>parent.fromFrame = window; setInterval(() => 1, 5)<\/script>'; document.body.append(f)`},
		{"storage", `localStorage.a = 1; const q = indexedDB.open('leak', 1); q.onupgradeneeded = () => q.result.createObjectStore('s'); q.onsuccess = () => window.db = q.result`},
		{"streams", `window.rs = new ReadableStream({ pull() {} }); window.rd = rs.getReader(); rd.read(); window.ab = new AbortController; AbortSignal.timeout(1e6)`},
		{"wasm", `window.wm = new WebAssembly.Instance(new WebAssembly.Module(new Uint8Array([0,97,115,109,1,0,0,0])))`},
		{"events", `addEventListener('scroll', () => window); customElements.define('x-y', class extends HTMLElement { connectedCallback() { window.el = this } }); document.body.append(document.createElement('x-y'))`},
		{"intl", `window.d = new Intl.DateTimeFormat('fr', { dateStyle: 'full' }); d.format(new Date); /a(b)/.exec('ab'); window.perf = performance.now()`},
		{"image", `window.im = new Image; im.onload = () => window; im.src = 'data:image/gif;base64,R0lGODlhAQABAPAAAAAAAAAAACH5BAEAAAAALAAAAAABAAEAAAICRAEAOw=='; new Audio()`},
		{"error", `window.e = new Error('x'); setTimeout(() => { throw e }); Promise.reject(e)`},
	} {
		t.Run(x.name, func(t *testing.T) {
			rt := func() weak.Pointer[js.Runtime] {
				p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", `<!doctype html><body><p>x</p><script>`+x.script+`</script></body>`,
					Options{ViewportWidth: 300, ViewportHeight: 200, WallClock: true})
				if err != nil {
					t.Fatal(err)
				}
				for range 10 {
					p.Tick()
					p.LayoutBox(300, nil)
					time.Sleep(3 * time.Millisecond)
				}
				w := weak.Make(p.Runtime)
				if err := p.Close(); err != nil {
					t.Error(err)
				}
				for _, e := range p.ConsoleSnapshot() {
					t.Log(e.Level, e.Text)
				}
				return w
			}()
			for i := 0; rt.Value() != nil; i++ {
				if i == 40 {
					t.Fatal("the engine of the closed page is still there")
				}
				runtime.GC()
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}

// The same for a page closed while it waits for the network, and for one
// whose load is given up halfway.
func TestPagesClosedInTransferAreFreed(t *testing.T) {
	asked := make(chan bool, 1)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fetch":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!doctype html><body><script>window.a = fetch('/slow').then(() => window); const x = new XMLHttpRequest; x.onload = () => window; x.open('GET', '/slow'); x.send()</script><img src=/slow></body>`)
		case "/script":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!doctype html><body><canvas id=c></canvas><script>window.x = c.getContext('2d')</script><script src=/slow.js></script></body>`)
		default:
			if r.URL.Path == "/slow.js" {
				asked <- true
			}
			select {
			case <-r.Context().Done():
			case <-stop:
			}
		}
	}))
	defer srv.Close()
	defer close(stop)
	for _, path := range []string{"/fetch", "/script"} {
		t.Run(path[1:], func(t *testing.T) {
			f := func() weak.Pointer[fetch.Fetcher] {
				f := fetch.New()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if path == "/script" {
					go func() { <-asked; cancel() }()
				}
				p, err := LoadWithOptions(ctx, srv.URL+path, Options{Fetcher: f, ViewportWidth: 300, ViewportHeight: 200, WallClock: true, AsyncImages: true})
				if err == nil {
					for range 5 {
						p.Tick()
						time.Sleep(3 * time.Millisecond)
					}
					p.Close()
				}
				if err != nil {
					t.Log("load:", err)
				}
				return weak.Make(f)
			}()
			for i := 0; f.Value() != nil; i++ {
				if i == 100 {
					t.Fatal("the page is still there")
				}
				runtime.GC()
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
