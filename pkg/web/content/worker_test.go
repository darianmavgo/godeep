package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

var workerCases = []scriptCase{
	{"echo", `async () => { const w = new Worker("/echo.js"); w.postMessage({ a: [1, , 3], m: new Map([[1, new Set([2n])]]), d: new Date(5), u: undefined, n: -0, s: "\ud800" });
		const e = await heard(w); const d = e.data; w.terminate();
		return [d.a.length, 1 in d.a, d.m.get(1).has(2n), d.d.getTime(), "u" in d, Object.is(d.n, -0), d.s === "\ud800", e.origin === ""].join() }`, "3,false,true,5,true,true,true,true"},
	{"cycle and buffer", `async () => { const w = new Worker("/echo.js"), b = new Uint8Array([1, 2, 3]), o = { b, half: new Uint8Array(b.buffer, 1, 1) }; o.o = o;
		w.postMessage(o, [b.buffer]); const { data: d } = await heard(w); w.terminate();
		return [b.length, d.o === d, d.b.join("-"), d.half.buffer === d.b.buffer, d.half[0]].join() }`, "0,true,1-2-3,true,2"},
	{"global object", `async () => { const w = blob("postMessage([self instanceof DedicatedWorkerGlobalScope, self instanceof EventTarget, typeof window, typeof document, typeof Window, String(self), location.protocol, name, navigator instanceof WorkerNavigator, typeof onmessage].join())", { name: "Ann" });
		return (await heard(w)).data }`, "true,true,undefined,undefined,undefined,[object DedicatedWorkerGlobalScope],blob:,Ann,true,object"},
	{"importScripts", `async () => { const w = new Worker("/dir/importer.js?a#b"); return (await heard(w)).data }`, "7,8,NetworkError,SyntaxError,TypeError: thrown,/dir/importer.js,?a,#b"},
	{"module", `async () => { const w = new Worker("/dir/module.js", { type: "module" }); return (await heard(w)).data }`, "9,undefined,TypeError"},
	{"fetch and timers", `async () => { const w = blob("onmessage = async (e) => { const r = await fetch(e.data); const t = await r.text(); setTimeout(() => requestAnimationFrame(() => postMessage(t)), 5) }"); w.postMessage(location.origin + "/lib.js"); return (await heard(w)).data }`, "var lib = 7;"},
	{"terminate a loop", `async () => { const w = blob("postMessage(1); for (;;);"); await heard(w); w.terminate(); const v = blob("postMessage('next')"); return (await heard(v)).data }`, "next"},
	{"close", `async () => { const w = blob("postMessage('one'); close(); setTimeout(() => postMessage('two'), 0)"); const l = []; await new Promise((r) => w.onmessage = (e) => r(l.push(e.data))); w.onmessage = (e) => l.push(e.data); await new Promise((r) => setTimeout(r, 500)); return l.join() }`, "one"},
	{"error", `async () => { const w = blob("\n\nthrow new RangeError('oh')"); const e = await new Promise((r) => w.onerror = (...a) => { a[0].preventDefault(); r(a[0]) }); return [e.message, e.lineno, e.error, e instanceof ErrorEvent].join() }`, "Uncaught RangeError: oh,3,,true"},
	{"handled error", `async () => { const w = blob("onerror = (m) => { postMessage(m); return true }; throw 5"); return (await heard(w)).data }`, "Uncaught 5"},
	{"not there", `async () => { const w = new Worker("/none.js"); const e = await new Promise((r) => w.onerror = r); return e.type + (e instanceof ErrorEvent) }`, "errorfalse"},
	{"not a script", `async () => { const w = new Worker("/"); const e = await new Promise((r) => w.onerror = r); return e.type }`, "error"},
	{"another origin", `async () => { try { new Worker("http://other.test/a.js") } catch (e) { return e.name } }`, "SecurityError"},
	{"port", `async () => { const w = blob("onmessage = (e) => { const p = e.ports[0]; p.onmessage = (m) => p.postMessage(m.data * 2) }"); const c = new MessageChannel(); c.port1.postMessage(4); w.postMessage("take", [c.port2]); return (await heard(c.port1)).data }`, "8"},
	{"port between workers", `async () => { const a = blob("onmessage = (e) => e.ports[0].postMessage('from a')"), b = blob("onmessage = (e) => { e.ports[0].onmessage = (m) => postMessage(m.data + ' to b') }"); const c = new MessageChannel(); a.postMessage(0, [c.port1]); b.postMessage(0, { transfer: [c.port2] }); return (await heard(b)).data }`, "from a to b"},
	{"worker in a worker", `async () => { const w = blob("const v = new Worker(URL.createObjectURL(new Blob(['postMessage(self.name)'])), { name: 'inner' }); v.onmessage = (e) => postMessage(e.data)"); return (await heard(w)).data }`, "inner"},
	{"shared", `async () => { const url = "/shared.js", a = new SharedWorker(url, "n"), b = new SharedWorker(url, "n"), c = new SharedWorker(url, "m"); const l = []; for (const w of [a, b, c]) l.push((await heard(w.port)).data); return l.join() }`, "1,2,1"},
	{"no clone", `async () => { const l = []; for (const f of [() => 1, Symbol("s"), document.body, new WeakMap, Promise.resolve(), new MessageChannel().port1]) { try { structuredClone(f); l.push("cloned") } catch (e) { l.push(e.name) } } return l.join() }`, "DataCloneError,DataCloneError,DataCloneError,DataCloneError,DataCloneError,DataCloneError"},
	{"clone", `async () => { class C { x = 1 } const e = new TypeError("t"); e.extra = 1; const v = structuredClone({ c: new C, e, r: /a/gi, b: new Blob(["hi"], { type: "text/x" }), f: Object(false) }); return [v.c.constructor === Object, v.e instanceof TypeError, v.e.message, v.e.extra, v.r, await v.b.text(), v.b.type, typeof v.f].join() }`, "true,true,t,,/a/gi,hi,text/x,object"},
	{"broadcast", `async () => { const c = new BroadcastChannel("x"); const w = blob("const c = new BroadcastChannel('x'); c.onmessage = (e) => c.postMessage(e.data.get(1) + 1); postMessage(0)"); await heard(w); c.postMessage(new Map([[1, 2]])); return (await heard(c)).data }`, "3"},
	{"own window", `async () => { const o = { a: new Uint8Array(2) }; postMessage(o, "*"); o.a[0] = 9; const e = await heard(window); return [e.data.a[0], e.source === window, e.origin === location.origin].join() }`, "0,true,true"},
}

func TestWorkers(t *testing.T) {
	mux := http.NewServeMux()
	js := func(path, src string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, src)
		})
	}
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><body><script>
			const heard = (w) => new Promise((r) => { w.onmessage = r });
			const blob = (s, o) => new Worker(URL.createObjectURL(new Blob([s])), o);
		</script>`)
	})
	js("/echo.js", `onmessage = (e) => postMessage(e.data)`)
	js("/lib.js", `var lib = 7;`)
	js("/dir/two.js", `let two = 8; function f() { return two }`)
	js("/dir/bad.js", `var x = ;`)
	js("/dir/throws.js", `throw new TypeError("thrown")`)
	js("/dir/importer.js", `importScripts("../lib.js", "two.js"); const l = [lib, two];
		for (const u of ["none.js", "bad.js"]) try { importScripts(u) } catch (e) { l.push(e.name) }
		try { importScripts("throws.js") } catch (e) { l.push(e) }
		postMessage(l.concat(location.pathname, location.search, location.hash).join())`)
	js("/dir/nine.js", `export default 9`)
	js("/dir/module.js", `import nine from "./nine.js"; let e = ""; try { importScripts("x") } catch (x) { e = x.name } postMessage([nine, typeof this, e].join())`)
	js("/shared.js", `let n = 0; onconnect = (e) => e.ports[0].postMessage(++n)`)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	runCases(t, srv.URL, workerCases)
}

// TestWorkerRelativeAddresses has a worker, which has no document, take addresses
// relative to its script.
func TestWorkerRelativeAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/in/w.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`const say = (f) => { try { return f(); } catch (e) { return String(e); } };
postMessage([say(() => new Request("a.js?x=1", { cache: "reload" }).url), say(() => new WebSocket("s").url), say(() => { const x = new XMLHttpRequest(); x.open("GET", "b"); return "open"; })].join("|"));`))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><script>var got = ""; new Worker("in/w.js").onmessage = (e) => { got = e.data.replaceAll(location.host, "H"); };</script>`))
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "http://H/in/a.js?x=1|ws://H/in/s|open"
	var v any
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if v, err = p.EvalV8(t.Context(), "got"); err != nil || v != "" {
			break
		}
	}
	if err != nil || v != want {
		t.Errorf("got %v %v, want %s", v, err, want)
	}
}

// TestWorkerThroughEmptyFrame has a frame without an address share the origin of
// its page: what it makes blob: addresses of runs as a worker.
func TestWorkerThroughEmptyFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><body><iframe id=s sandbox=allow-scripts srcdoc="<script>parent.postMessage(origin+' '+URL.createObjectURL(new Blob([])).slice(0,10),'*')</script>"></iframe><script>
var got = [], boxed = "";
onmessage = (e) => { boxed = e.data; };
const blob = (w) => new w.Blob(["postMessage('runs')"]);
const run = (n, make) => new Promise((r) => { let w; const say = (x) => { got.push(n + " " + x); r(); };
	try { w = make(); } catch (e) { say(e); return; } w.onmessage = (e) => say(e.data); w.onerror = () => say("error"); });
const f = document.createElement("iframe"); document.body.append(f); const w = f.contentWindow;
(async () => {
	got.push(w.origin === origin && w.location.origin === "null");
	await run("theirs", () => new Worker(w.URL.createObjectURL(blob(w))));
	await run("our blob", () => new Worker(w.URL.createObjectURL(blob(window))));
	await run("their Worker", () => new w.Worker(URL.createObjectURL(blob(window))));
	await run("revoked", () => { const u = URL.createObjectURL(blob(window)); URL.revokeObjectURL(u); return new Worker(u); });
	got.push("end");
})();</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "true|theirs runs|our blob runs|their Worker runs|revoked error|end|null blob:null/"
	var v any
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if v, err = p.EvalV8(t.Context(), `got.concat(boxed).join("|")`); err != nil || v == want {
			break
		}
		p.Tick() // the frames have their turns
	}
	if err != nil || v != want {
		t.Errorf("got %v %v\nwant %s", v, err, want)
	}
}
