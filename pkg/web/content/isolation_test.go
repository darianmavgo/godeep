package content

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestSwapsGroup(t *testing.T) {
	const none, same, plus, popups, noopener = "", "same-origin", openerAndEmbedder, "same-origin-allow-popups", "noopener-allow-popups"
	for _, c := range []struct {
		from, to          string
		sameOrigin, first bool
		want              bool
	}{
		{none, none, false, false, false}, {none, same, true, true, true}, {none, noopener, true, false, true},
		{same, none, true, true, true}, {same, same, true, false, false}, {same, same, false, false, true}, {same, plus, true, false, true},
		{plus, plus, true, true, false}, {plus, none, true, true, true}, {plus, plus, false, true, true},
		{popups, none, false, true, false}, {popups, none, true, false, true}, {popups, popups, true, false, false}, {popups, same, true, true, true},
		{noopener, none, false, false, false}, {noopener, noopener, true, true, true}, {noopener, noopener, true, false, false}, {noopener, noopener, false, false, true},
	} {
		if got := swapsGroup(c.from, c.to, c.sameOrigin, c.first); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// An address says in its query which headers its answer has.
func TestCrossOriginIsolation(t *testing.T) {
	const both = "coop=same-origin&coep=require-corp"
	var mu sync.Mutex
	said := map[string]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for name, header := range map[string]string{"coop": "Cross-Origin-Opener-Policy", "coep": "Cross-Origin-Embedder-Policy",
			"corp": "Cross-Origin-Resource-Policy", "pp": "Permissions-Policy"} {
			if v := q.Get(name); v != "" {
				w.Header().Set(header, v)
			}
		}
		const tell = `self.tell = (id, more) => fetch("https://a.test/said?id=" + id + "&v=" + self.crossOriginIsolated + "," + (typeof SharedArrayBuffer) + (more || ""), { mode: "no-cors" });`
		switch r.URL.Path {
		case "/said":
			mu.Lock()
			said[q.Get("id")] = q.Get("v")
			mu.Unlock()
			w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><title>x</title><script>%s tell("%s")</script>%s`, tell, q.Get("id"), q.Get("body"))
		case "/worker.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprintf(w, `%s tell("%s")`, tell, q.Get("id"))
		case "/x.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `window.ran = true`)
		}
	}))
	defer srv.Close()
	f := fetch.New()
	defer f.Close()
	f.Client = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	const yes, no, nothing = "true,function", "false,undefined", ""
	esc := strings.NewReplacer("&", "%26", "#", "%23", " ", "%20", "+", "%2B", `"`, "%22", ";", "%3B").Replace
	frame := func(attrs, address string) string { return `<iframe ` + attrs + ` src="` + address + `"></iframe>` }
	for _, c := range []struct {
		name, headers, body string
		page, inner         string
	}{
		{"none", "", "", no, nothing},
		{"both", both, "", yes, nothing},
		{"credentialless", "coop=same-origin&coep=credentialless", "", yes, nothing},
		{"only the opener policy", "coop=same-origin", "", no, nothing},
		{"only the embedder policy", "coep=require-corp", "", no, nothing},
		{"popups", "coop=same-origin-allow-popups&coep=require-corp", "", no, nothing},
		{"forbidden by itself", both + "&pp=cross-origin-isolated=()", "", no, nothing},
		{"own frame", both, frame("", "/page?id=inner&coep=require-corp"), yes, yes},
		{"own frame without the header", both, frame("", "/page?id=inner"), yes, nothing},
		{"other frame", both, frame("", "https://b.test/page?id=inner&coep=require-corp&corp=cross-origin"), yes, no},
		{"other frame, allowed", both, frame(`allow="cross-origin-isolated"`, "https://b.test/page?id=inner&coep=require-corp&corp=cross-origin"), yes, yes},
		{"other frame without corp", both, frame("", "https://b.test/page?id=inner&coep=require-corp"), yes, nothing},
		{"frame of a page that isn't", "", frame("", "/page?id=inner&"+both), no, no},
		{"srcdoc", both, `<iframe srcdoc="<script>parent.tell('inner', '/' + self.crossOriginIsolated + typeof SharedArrayBuffer)</script>"></iframe>`, yes, "true,function/truefunction"},
		{"worker", both, `<script>new Worker("/worker.js?id=inner&coep=require-corp")</script>`, yes, yes},
		{"worker without the header", both, `<script>new Worker("/worker.js?id=inner").onerror = () => tell("failed")</script>`, yes, nothing},
		{"blob worker", both, `<script>new Worker(URL.createObjectURL(new Blob(['fetch("https://a.test/said?id=inner&v=" + self.crossOriginIsolated + "," + typeof SharedArrayBuffer)'])))</script>`, yes, yes},
		{"worker of a page that isn't", "", `<script>new Worker("/worker.js?id=inner&coep=require-corp")</script>`, no, no},
		{"shared worker", both, `<script>new SharedWorker("/worker.js?id=inner&coep=require-corp")</script>`, yes, no},
		{"script without corp", both, `<script src="https://b.test/x.js"></script><script>if (window.ran) tell("inner")</script>`, yes, nothing},
		{"script with corp", both, `<script src="https://b.test/x.js?corp=cross-origin"></script><script>if (window.ran) tell("inner")</script>`, yes, yes},
		{"script, credentialless", "coop=same-origin&coep=credentialless", `<script src="https://b.test/x.js"></script><script>if (window.ran) tell("inner")</script>`, yes, yes},
	} {
		t.Run(c.name, func(t *testing.T) {
			mu.Lock()
			said = map[string]string{}
			mu.Unlock()
			heard := func(id string) (string, bool) {
				mu.Lock()
				defer mu.Unlock()
				v, ok := said[id]
				return v, ok
			}
			p, err := Load(t.Context(), "https://a.test/page?id=page&"+c.headers+"&body="+esc(c.body), f)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			fails := c.name == "worker without the header"
			for range 1000 { // a worker speaks when it is ready
				_, spoke := heard("inner")
				_, failed := heard("failed")
				if spoke || failed || c.inner == nothing && !fails {
					break
				}
				p.Tick()
				time.Sleep(20 * time.Millisecond)
			}
			page, _ := heard("page")
			if inner, _ := heard("inner"); page != c.page || inner != c.inner {
				t.Errorf("the page has %q, want %q; in it %q, want %q", page, c.page, inner, c.inner)
			}
			if _, failed := heard("failed"); failed != fails {
				t.Errorf("a worker failed: %v", failed)
			}
		})
	}
}

// The scripts of one origin in an isolated tab share memory, and nobody else gets
// it, whoever it is sent to.
func TestSharedMemory(t *testing.T) {
	// The worker or frame changes the first number of what it gets, and wakes who
	// waits there. It says what it got: a number, or that it couldn't read it.
	const other = `
		onmessage = (e) => {
			const b = e.data.buffer || e.data, v = new Int32Array(b);
			const was = Atomics.exchange(v, 0, 7);
			Atomics.notify(v, 0);
			(self.parent && self.parent !== self ? parent : self).postMessage(["got", was, b.byteLength].join(), "*");
		};
		onmessageerror = () => { (self.parent && self.parent !== self ? parent : self).postMessage("refused", "*") };`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "plain" {
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		}
		w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		switch r.URL.Path {
		case "/worker.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, strings.ReplaceAll(other, `, "*"`, ""))
		case "/shared.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `onconnect = (c) => { const p = c.ports[0]; p.onmessage = () => p.postMessage("got"); p.onmessageerror = () => p.postMessage("refused"); p.postMessage("ready") }`)
		case "/bc.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `new BroadcastChannel("c").onmessage = (e) => postMessage(["got", Atomics.exchange(new Int32Array(e.data), 0, 7), e.data.byteLength].join()); postMessage("ready")`)
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><script>%s</script>`, other)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><title>x</title><script>
				self.mem = () => self.crossOriginIsolated ? new SharedArrayBuffer(8) : new WebAssembly.Memory({ initial: 1, maximum: 1, shared: true }).buffer;
				self.heard = (o) => new Promise((ok) => { o.onmessage = (e) => ok(e.data); });
				self.tried = (f) => { try { return f() } catch (e) { return e.name + ": " + e.message } };
			</script>`)
		}
	}))
	defer srv.Close()
	f := fetch.New()
	defer f.Close()
	f.Client = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	const frame = `async (at, allow) => {
		const f = document.createElement("iframe"); f.src = at; f.allow = allow || ""; const b = mem(), v = new Int32Array(b); v[0] = 3;
		await new Promise((ok) => { f.onload = ok; document.body.append(f) });
		const a = heard(self); f.contentWindow.postMessage(b, "*"); return [await a, v[0]] + "" }`
	const refusal = "SharedArrayBuffer transfer requires self.crossOriginIsolated."
	for _, c := range []struct{ name, page, script, want string }{
		{"worker", "", `const w = new Worker("/worker.js"), b = mem(), v = new Int32Array(b); v[0] = 3; const a = heard(w); w.postMessage(b); return [await a, v[0]]`, "got,3,8,7"},
		{"waiting for a worker", "", `const w = new Worker("/worker.js"), v = new Int32Array(mem()); const a = Atomics.waitAsync(v, 0, 0).value; w.postMessage(v); return [await a, v[0]]`, "ok,7"},
		{"WebAssembly in a worker", "", `const w = new Worker("/worker.js"), m = new WebAssembly.Memory({ initial: 1, maximum: 2, shared: true }), v = new Int32Array(m.buffer); v[0] = 4; const a = heard(w); w.postMessage(m); return [await a, v[0]]`, "got,4,65536,7"},
		{"broadcast", "", `const w = new Worker("/bc.js"), v = new Int32Array(mem()); v[0] = 5; await heard(w); const a = heard(w); new BroadcastChannel("c").postMessage(v.buffer); return [await a, v[0]]`, "got,5,8,7"},
		{"clone", "", `const v = new Int32Array(mem()), c = structuredClone({ a: v, b: v.buffer }); c.a[0] = 9; return [v[0], c.a.buffer === c.b, c.b !== v.buffer]`, "9,true,true"},
		{"storage", "", `return tried(() => history.pushState(mem(), ""))`, "DataCloneError: Failed to execute 'pushState' on 'History': A SharedArrayBuffer can not be serialized for storage."},
		{"frame", "", `return (` + frame + `)("/frame")`, "got,3,8,7"},
		{"frame of another origin", "", `return (` + frame + `)("https://b.test/frame", "cross-origin-isolated")`, "refused,3"},
		{"shared worker", "", `const p = new SharedWorker("/shared.js").port; await heard(p); const a = heard(p); p.postMessage(mem()); return a`, "refused"},
		{"clone in a page that isn't isolated", "?plain", `return tried(() => structuredClone(mem()))`, "DataCloneError: Failed to execute 'structuredClone' on 'Window': " + refusal},
		{"worker of a page that isn't isolated", "?plain", `const w = new Worker("/worker.js?plain"); return tried(() => w.postMessage(mem()))`, "DataCloneError: Failed to execute 'postMessage' on 'Worker': " + refusal},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := Load(t.Context(), "https://a.test/"+c.page, f)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if err := p.Runtime.Eval(`(async () => {`+c.script+`})().then((v) => { document.title = "=" + v }, (e) => { document.title = "=" + e })`, "test"); err != nil {
				t.Fatal(err)
			}
			got := ""
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.HasPrefix(got, "="); time.Sleep(10 * time.Millisecond) {
				p.Tick()
				got, _ = p.Doc.Title()
			}
			if got != "="+c.want {
				t.Errorf("got  %s\nwant =%s", got, c.want)
			}
		})
	}
}

// What a page kept of another site without being able to read it, a page with an
// embedder policy gets out of the cache only if that site allows it.
func TestCachedAnswersOfOthers(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, header := range map[string]string{"coep": "Cross-Origin-Embedder-Policy", "corp": "Cross-Origin-Resource-Policy"} {
			if v := r.URL.Query().Get(name); v != "" {
				w.Header().Set(header, v)
			}
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><title>x</title><script></script>")
	}))
	defer srv.Close()
	f := fetch.New()
	defer f.Close()
	f.Client = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	p, err := Load(t.Context(), "https://a.test/", f)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const refused = "TypeError: Failed Cross-Origin-Resource-Policy check."
	if err := p.Runtime.Eval(`(async () => {
		const c = await caches.open("c"), out = [];
		for (const [name, url, credentials] of [["open", "https://b.test/?corp=cross-origin", "include"], ["silent", "https://b.test/", "include"], ["omit", "https://b.test/?2", "omit"]]) {
			const r = await fetch(url, { mode: "no-cors", credentials });
			await c.put("/" + name, name === "silent" ? r.clone() : r);
		}
		await c.put("/own", new Response("own"));
		for (const coep of ["", "require-corp", "credentialless"]) {
			const f = document.createElement("iframe");
			await new Promise((r) => { f.onload = r; f.src = "/?coep=" + coep; document.body.append(f); });
			for (const name of ["open", "silent", "omit", "own"]) {
				out.push(await f.contentWindow.caches.match("/" + name).then((r) => r.type, String));
			}
			out.push(await f.contentWindow.caches.open("c").then((c) => c.matchAll()).then((l) => l.length, String));
		}
		return out.join("|");
	})().then((v) => { document.title = "=" + v }, (e) => { document.title = "=" + e })`, "test"); err != nil {
		t.Fatal(err)
	}
	got := ""
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && !strings.HasPrefix(got, "="); time.Sleep(10 * time.Millisecond) {
		p.Tick()
		got, _ = p.Doc.Title()
	}
	want := "=opaque|opaque|opaque|default|4|opaque|" + refused + "|" + refused + "|default|" + refused + "|opaque|" + refused + "|opaque|default|" + refused
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
