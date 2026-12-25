package gomiumgio

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
)

// The pages of these tests ran in Chromium 162 too, on a server of this computer;
// what they expect is what they did there.

const pagesWorker = `
const L = [];
let version = 1, shown;
oninstall = (e) => { skipWaiting(); e.waitUntil(caches.open("c").then((c) => c.add("/shell"))); };
onactivate = (e) => e.waitUntil((version === 3 ? registration.navigationPreload.enable() : Promise.resolve()).then(() => clients.claim()));
onmessage = (e) => { if (e.data === "shown") { shown(" in parts"); return; } e.source.postMessage(L.splice(0)); };
onfetch = (e) => {
	const r = e.request, u = new URL(r.url);
	if (r.mode === "navigate") L.push([u.pathname + u.search, r.method, r.destination, r.redirect, r.credentials, r.cache, r.referrer.replace(origin, ""),
		(e.clientId ? "c" : "-") + (e.resultingClientId ? "r" : "-") + (r.isHistoryNavigation ? "h" : e.isReload ? "l" : "-")].join(" "));
	const html = (s) => new Response(s, { headers: { "Content-Type": "text/html; charset=utf-8" } });
	const told = (p) => { L.push("preload " + p.type + " " + p.status); return p; };
	const shell = () => caches.match("/shell");
	switch (u.pathname) {
	case "/version": e.respondWith(new Response(String(version))); break;
	case "/cached": e.respondWith(shell()); break;
	case "/offline": e.respondWith(fetch(r).catch(shell)); break;
	case "/made": e.respondWith(html("<title>made</title><script src=/step.js></" + "script>")); break;
	case "/redir": e.respondWith(Response.redirect("/made?r")); break;
	case "/pass": case "/pass-redir": e.respondWith(fetch(r)); break;
	case "/bad": e.respondWith(Response.error()); break;
	case "/id": e.respondWith(html("<title>" + e.resultingClientId + "</title><script src=/step.js></" + "script>")); break;
	case "/early": case "/early-redir": case "/early-down": e.respondWith(e.preloadResponse.then(told, (x) => { L.push("preload " + x.name); return shell(); })); break;
	case "/stream": {
		const enc = new TextEncoder();
		e.respondWith(html(new ReadableStream({ async start(c) {
			// The rest comes when a script of the first part has run, however late that is.
			const wait = new Promise((r) => { shown = r; setTimeout(r, 10000, " at once"); });
			c.enqueue(enc.encode("<title>stream</title><script>navigator.serviceWorker.controller.postMessage('shown');</" + "script><p>"));
			c.enqueue(enc.encode("<script>document.title += '" + await wait + "';</" + "script><script src=/step.js defer></" + "script>"));
			c.close();
		} })));
	} break;
	}
};`

const pagesStep = `(async () => {
	const s = navigator.serviceWorker;
	if (location.pathname === "/start") {
		await s.register("/sw.js");
		if (!s.controller) await new Promise((r) => { s.oncontrollerchange = r; });
	}
	const log = await new Promise((r) => { s.onmessage = (e) => r(e.data); s.controller ? s.controller.postMessage("log") : r(["no controller"]); });
	const n = performance.getEntriesByType("navigation")[0];
	const id = await fetch("/version").then((r) => r.text());
	await fetch("/say", { method: "POST", body: [location.pathname + location.search, document.title.replace(/^[0-9a-f-]{36}$/, "ID"), "from " + document.referrer.replace(origin, ""),
		n.type, n.redirectCount, n.workerStart > 0, n.responseStatus, ...log, "v" + id].join("; ") });
})()`

// pagesSite is app.test with those pages, and gives a function that opens the
// next one by do and returns what it says, with the requests of the server for it.
func pagesSite(t *testing.T, version string) (*webSite, chan string) {
	s := newWebSite(t)
	said := make(chan string, 8)
	s.at("app.test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/say":
			b, _ := io.ReadAll(r.Body)
			said <- string(b)
			return
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, strings.Replace(pagesWorker, "let version = 1", "let version = "+version, 1))
			return
		case "/step.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, pagesStep)
			return
		case "/server-redir", "/early-redir":
			http.Redirect(w, r, "/made?server", http.StatusFound)
			return
		case "/pass-redir":
			http.Redirect(w, r, "/plain?after", http.StatusFound)
			return
		case "/offline", "/early-down":
			panic(http.ErrAbortHandler)
		}
		_, _ = io.WriteString(w, "<title>"+r.URL.Path+" "+r.Header.Get("Service-Worker-Navigation-Preload")+"</title><script src=/step.js></script>")
	})
	return s, said
}

func (b *browser) says(said chan string) (got string) {
	b.t.Helper()
	if !b.wait(20*time.Second, func() bool {
		select {
		case got = <-said:
			return true
		default:
			return false
		}
	}) {
		b.t.Fatalf("the page says nothing: %q, %v", b.win.tab().title(), b.win.tab().err)
	}
	return got
}

func TestPagesFromServiceWorker(t *testing.T) {
	s, said := pagesSite(t, "1")
	st := s.profile()
	b := s.open(t, st, "https://app.test/start")
	b.loadsAgain()
	if got := b.says(said); got != "/start; /start; from ; navigate; 0; false; 200; v1" {
		t.Errorf("the first page: %s", got)
	}
	for _, c := range []struct{ js, want, asked string }{
		{`location.href = "/cached"`, "/cached; /shell; from /start; navigate; 0; true; 200; /cached GET document manual include default /start cr-; v1", ""},
		{`location.href = "/redir"`, "/made?r; made; from /cached; navigate; 1; true; 200; /redir GET document manual include default /cached cr-; /made?r GET document manual include default /cached cr-; v1", ""},
		{`location.href = "/server-redir"`, "/made?server; made; from /made?r; navigate; 1; true; 200; /server-redir GET document manual include default /made?r cr-; /made?server GET document manual include default /made?r cr-; v1", "GET /server-redir"},
		{`location.href = "/plain"`, "/plain; /plain; from /made?server; navigate; 0; true; 200; /plain GET document manual include default /made?server cr-; v1", "GET /plain"},
		{`location.href = "/pass"`, "/pass; /pass; from /plain; navigate; 0; true; 200; /pass GET document manual include default /plain cr-; v1", "GET /pass"},
		{`location.href = "/pass-redir"`, "/plain?after; /plain; from /pass; navigate; 1; true; 200; /pass-redir GET document manual include default /pass cr-; /plain?after GET document manual include default /pass cr-; v1", "GET /pass-redir, GET /plain?after"},
		{`location.href = "/id"`, "/id; ID; from /plain?after; navigate; 0; true; 200; /id GET document manual include default /plain?after cr-; v1", ""},
		{`location.reload()`, "/id; ID; from /id; reload; 0; true; 200; /id GET document manual include no-cache /id crl; v1", ""},
		{`const f = document.createElement("form"); f.method = "post"; f.action = "/plain?post"; document.documentElement.append(f); f.submit()`,
			"/plain?post; /plain; from /id; navigate; 0; true; 200; /plain?post POST document manual include no-cache /id cr-; v1", "POST /plain?post"},
		{`location.href = "/stream"`, "/stream; stream in parts; from /plain?post; navigate; 0; true; 200; /stream GET document manual include default /plain?post cr-; v1", ""},
		{`location.href = "/offline"`, "/offline; /shell; from /stream; navigate; 0; true; 200; /offline GET document manual include default /stream cr-; v1", "GET /offline"},
	} {
		before := len(s.asked(""))
		b.eval(c.js)
		if got := b.says(said); got != c.want {
			t.Errorf("%s:\n%s, not\n%s", c.js, got, c.want)
		}
		var asked []string
		for _, r := range s.asked("")[before:] {
			r = strings.Replace(r, "https://app.test", "", 1)
			if r, _, _ = strings.Cut(r, " ["); !strings.HasSuffix(r, "/step.js") && !strings.HasSuffix(r, "/say") && !strings.HasSuffix(r, "/favicon.ico") && !strings.HasSuffix(r, "/sw.js") {
				asked = append(asked, r)
			}
		}
		if c.asked == "GET /offline" { // a connection that broke is tried again
			asked = slices.Compact(asked)
		}
		if got := strings.Join(asked, ", "); got != c.asked {
			t.Errorf("%s: the server was asked for %q, not %q", c.js, got, c.asked)
		}
	}
	// A script goes back to every entry, also to one that the Back button passes by.
	b.eval(`history.back()`)
	if got, want := b.says(said), "/stream; stream in parts; from /plain?post; back_forward; 0; true; 200; /stream GET document manual include force-cache /plain?post crh; v1"; got != want {
		t.Errorf("back:\n%s, not\n%s", got, want)
	}
	b.eval(`location.href = "/bad"`)
	if !b.wait(10*time.Second, func() bool { return b.win.tab().err != nil }) {
		t.Error("there is no error when the worker answers with one")
	}
	b.quit()

	// The browser starts again: the worker is there from the first page on.
	b = s.open(t, st, "https://app.test/cached")
	if got := b.says(said); got != "/cached; /shell; from ; navigate; 0; true; 200; /cached GET document manual include default  -r-; v1" {
		t.Errorf("after a restart: %s", got)
	}
	// The way back.
	if err := settings.ForPackage[bool](st, gomium.ConfigPackage).Put(t.Context(), "worker_pages", false); err != nil {
		t.Fatal(err)
	}
	b.eval(`location.href = "/made"`)
	if got := b.says(said); got != "/made; /made; from /cached; navigate; 0; false; 200; v1" {
		t.Errorf("with worker_pages off: %s", got)
	}
}

func TestNavigationPreload(t *testing.T) {
	s, said := pagesSite(t, "3")
	b := s.open(t, s.profile(), "https://app.test/start")
	b.says(said)
	for _, c := range [][2]string{
		{"/early", "/early; /early true; from /start; navigate; 0; true; 200; /early GET document manual include default /start cr-; preload basic 200; v3"},
		{"/cached", "/cached; /shell; from /early; navigate; 0; true; 200; /cached GET document manual include default /early cr-; v3"},
		{"/plain", "/plain; /plain; from /cached; navigate; 0; true; 200; /plain GET document manual include default /cached cr-; v3"},
		{"/early-redir", "/made?server; made; from /plain; navigate; 1; true; 200; /early-redir GET document manual include default /plain cr-; preload opaqueredirect 0; /made?server GET document manual include default /plain cr-; v3"},
		{"/early-down", "/early-down; /shell; from /made?server; navigate; 0; true; 200; /early-down GET document manual include default /made?server cr-; preload NetworkError; v3"},
	} {
		b.eval(`location.href = "` + c[0] + `"`)
		if got := b.says(said); got != c[1] {
			t.Errorf("%s:\n%s, not\n%s", c[0], got, c[1])
		}
	}
	if n := len(s.asked("GET https://app.test/early ")); n != 1 {
		t.Errorf("the server was asked for /early %d times", n)
	}
}

// A new version of the worker takes over during a visit, and brings the next page.
func TestWorkerUpdatedDuringVisit(t *testing.T) {
	s, said := pagesSite(t, "1")
	b := s.open(t, s.profile(), "https://app.test/start")
	b.says(said)
	s.at("app.test/sw.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, strings.Replace(pagesWorker, "let version = 1", "let version = 2", 1))
	})
	b.eval(`navigator.serviceWorker.oncontrollerchange = () => { location.href = "/made"; }; navigator.serviceWorker.ready.then((r) => r.update())`)
	if got := b.says(said); got != "/made; made; from /start; navigate; 0; true; 200; /made GET document manual include default /start cr-; v2" {
		t.Errorf("after the update: %s", got)
	}
}

// eval runs js in the page of the tab.
func (b *browser) eval(js string) {
	b.t.Helper()
	if !b.wait(10*time.Second, func() bool { return !b.win.tab().loading && b.win.tab().web.page != nil }) {
		b.t.Fatal("the page is not there")
	}
	if _, err := b.win.tab().web.page.EvalV8(b.t.Context(), "{ "+js+" }; 0"); err != nil {
		b.t.Fatalf("%s: %v", js, err)
	}
}
