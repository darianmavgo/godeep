package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"godeep/pkg/web/fetch"
)

// Scripts use the document in an iframe of their own origin, and it theirs.
func TestFrameBridge(t *testing.T) {
	p := loadHTML(t, `<!doctype html><title>outer</title><body><p id=o>out</p>
<iframe id=f width=300 height=150 srcdoc="<!doctype html><title>inner</title><body><p id=i>in</p><iframe srcdoc='x'></iframe>
<script>window.n = 5; window.list = [1, 2]; function add(a, b) { return a + b } window.hits = [];
addEventListener('message', (e) => hits.push(e.data + (e.source === parent)));
document.getElementById('i').addEventListener('click', (e) => hits.push(e.type + e.target.id));
window.up = () => parent.document.title + parent.document.getElementById('o').textContent + (frameElement === parent.document.getElementById('f'));
</script>"></iframe></body>`)
	for _, c := range [][2]string{
		{`globalThis.f = document.getElementById("f"); globalThis.w = f.contentWindow; globalThis.d = f.contentDocument; d.title + d.getElementById("i").textContent`, "innerin"},
		{`"" + (w.document === d) + (d.defaultView === w) + (w.parent === window) + (w.top === window) + (w.frameElement === f) + (window[0] === w) + (w.self === w) + (w.window === w)`, "truetruetruetruetruetruetruetrue"},
		{`w.n + w.list.length + w.add(2, 3) + w.length`, "13"},
		{`w.up()`, "outerouttrue"},
		{`d.body instanceof w.HTMLElement`, "true"},
		{`d.querySelectorAll("p").length + [...d.querySelectorAll("p")].map((e) => e.id).join() + (d.body.scrollHeight > 0)`, "1itrue"},
		{`getComputedStyle(d.body).display + w.getComputedStyle(d.getElementById("i")).display`, "blockblock"},
		{`d.getElementById("i").click(); w.hits.join()`, "clicki"},
		{`d.getElementById("i").dispatchEvent(new MouseEvent("click", { bubbles: true })); w.hits.length`, "2"},
		{`globalThis.seen = []; d.addEventListener("click", (e) => seen.push(e.target.id + (e.currentTarget === d))); d.getElementById("i").click(); seen.join()`, "itrue"},
		{`globalThis.e = document.createElement("b"); e.textContent = "new"; e.id = "n"; e.onclick = function () { seen.push(this.id) }; d.body.appendChild(e); d.getElementById("n").textContent + d.body.querySelectorAll("b").length`, "new1"},
		{`(e.parentNode === d.body) + "" + (e.ownerDocument === d) + (d.getElementById("n") === e) + (document.getElementById("n") === null)`, "truetruetruetrue"},
		{`d.getElementById("n").click(); seen.at(-1)`, "ntrue"},
		{`seen.includes("n")`, "true"},
		{`w.eval("kids = document.getElementById(\"n\").childNodes; all = document.getElementsByTagName(\"u\")"); w.kids.length + "" + w.all.length`, "10"},
		{`e.append(document.createElement("u"), "x"); w.kids.length + "" + w.all.length`, "31"},
		{`e.textContent = "later"; d.body.textContent.includes("later")`, "true"},
		{`d.body.innerHTML = "<i>all</i>"; d.body.firstChild.tagName + d.body.childNodes.length`, "I1"},
	} {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
	// A window that a script has kept is still there when the frame is not.
	if got, err := p.EvalV8(t.Context(), `f.remove(); typeof w + (f.contentWindow === null)`); err != nil || got != "objecttrue" {
		t.Errorf("after remove: %s, %v", got, err)
	}
}

// An iframe without an address has a page that scripts can fill.
func TestBlankFrame(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f width=300 height=150></iframe></body>`)
	for _, c := range [][2]string{
		{`globalThis.f = document.getElementById("f"); globalThis.d = f.contentDocument; d.body.innerHTML = "<p id=x>hello</p>"; d.getElementById("x").offsetHeight > 0`, "true"},
		{`d.readyState + d.URL + (f.contentWindow.document === d) + (d.defaultView.frameElement === f)`, "completeabout:blanktruetrue"},
		{`const s = d.createElement("script"); s.textContent = "window.ran = 7"; d.body.appendChild(s); f.contentWindow.ran`, "7"},
		{`const q = document.createElement("script"); q.textContent = "window.ran = 8"; d.body.appendChild(q); f.contentWindow.ran + typeof window.ran`, "8undefined"},
	} {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
}

// What is in a frame of another origin, or in a sandbox, is not for scripts.
func TestFrameBridgeSandbox(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f width=300 height=150 sandbox="allow-scripts" srcdoc="<p id=i>in</p>"></iframe></body>`)
	got, err := p.EvalV8(t.Context(), `const f = document.getElementById("f"); let r = String(f.contentDocument); try { r += f.contentWindow.document.getElementById("i") } catch (e) { r += e.name } r`)
	if err != nil || got != "nullSecurityError" {
		t.Errorf("%s, %v", got, err)
	}
}

// A page of another origin and what is in it are closed to scripts, both
// ways, and so is one that a frame has been sent on to.
func TestFrameBridgeOrigins(t *testing.T) {
	inner := `<!doctype html><p id=secret>x</p><script>
let r = []; for (const f of [() => parent.document.title, () => top.document.title, () => frameElement.id]) { try { r.push(String(f())) } catch (e) { r.push("no") } }
parent.postMessage(r.join(), "*")</script>`
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/holds" { // a frame of its own in it
			io.WriteString(w, `<!doctype html><iframe srcdoc="<script>let s; try { s = parent.name + '/' + (top === parent) + '/' + top.document.title } catch (e) { s = parent.name + '/false/no' } parent.parent.postMessage(s, '*')</script>"></iframe><script>name = "middle"</script>`)
			return
		}
		io.WriteString(w, inner)
	}))
	defer other.Close()
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, other.URL+"/", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><title>own</title><script>window.got = []; onmessage = (e) => got.push(e.data)</script>
<iframe id=a src="`+other.URL+`/"></iframe><iframe id=b src="/away"></iframe>`)
	}))
	defer own.Close()
	p, err := LoadHTMLWithOptions(t.Context(), own.URL+"/", mustGet(t, own.URL+"/"), Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	evals(t, p, [][2]string{
		{`["a", "b"].map((id) => { const f = document.getElementById(id); let r = String(f.contentDocument); try { r += f.contentWindow.document } catch (e) { r += e.name } return r }).join()`, "nullSecurityError,nullSecurityError"},
		{`got.length + got.join("|").replace(/undefined|null|no/g, "-")`, "2-,-,-|-,-,-"},
		{`Object.keys(p = frames[0]).includes("secret") + (() => { try { return typeof frames[0].secret; } catch (e) { return e.name; } })()`, "falseSecurityError"},
	})
}

func mustGet(t *testing.T, address string) string {
	t.Helper()
	res, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// In frames in frames of one origin, top is the page around all of them.
func TestFrameBridgeNested(t *testing.T) {
	p := loadHTML(t, `<!doctype html><title>outer</title><iframe id=f srcdoc="<title>middle</title><iframe id=g srcdoc='<title>inner</title><script></script>'></iframe><script></script>"></iframe>`)
	evals(t, p, [][2]string{
		{`globalThis.w = f.contentWindow; globalThis.v = w.frames[0]; v.document.title + v.parent.document.title + v.top.document.title`, "innermiddleouter"},
		{`"" + (v.top === window) + (v.parent === w) + (v.parent.parent === window) + (w.top === w.parent)`, "truetruetruetrue"},
	})
	sealed := loadHTML(t, `<!doctype html><iframe sandbox="allow-scripts" srcdoc="<iframe id=g srcdoc='<title>inner</title><script></script>'></iframe><script>onload = () => parent.postMessage(String(g.contentDocument), '*')</script>"></iframe><script>onmessage = (e) => { globalThis.got = e.data }</script>`)
	evals(t, sealed, [][2]string{{`got`, "null"}})
}

// A page whose History methods were replaced uses those of a blank frame for
// its own history, as YouTube does.
func TestFrameHistory(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f src="about:blank" sandbox="allow-same-origin" style="display:none"></iframe></body>`)
	for _, c := range [][2]string{
		{`globalThis.w = document.getElementById("f").contentWindow; history.pushState = History.prototype.pushState = () => { throw Error("replaced") };
		  w.history.pushState.bind(window.history)({ a: 1 }, "", "/x?y=2"); location.href + JSON.stringify(history.state) + history.length + w.location.href`, `https://fields.test/x?y=2{"a":1}2about:blank`},
		{`w.History.prototype.replaceState.call(history, { a: 2 }, "", "z"); location.href + JSON.stringify(history.state) + history.length`, `https://fields.test/z{"a":2}2`},
		{`globalThis.at = []; addEventListener("popstate", (e) => at.push(location.pathname)); w.history.back.call(history); at.join()`, ""}, // it is there in a task of its own, as in Chromium
		{`location.pathname + at.join()`, "//"},
		{`globalThis.o = { a: 1 }; history.replaceState(o, ""); o.a = 2; history.state.a`, "1"},
		{`w.document.baseURI + new w.Request("/r").url`, "https://fields.test/https://fields.test/r"},
		{`try { w.history.pushState(1, "", "/q") } catch (e) { e.name + w.location.href }`, "SecurityErrorabout:blank"},
	} {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
		p.Tick()
	}
}

// A script of a frame can put its own getter in place of the contentWindow of
// the page around it, as those of advertisements do. It asks the original, and
// the browser itself never asks the getter.
func TestContentWindowReplaced(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=other name=far sandbox="allow-scripts" srcdoc="<p>other"></iframe><iframe id=near srcdoc="<p>near<script>
const it = parent.HTMLIFrameElement.prototype, d = parent.Object.getOwnPropertyDescriptor(it, 'contentWindow'), real = d.get;
parent.asked = 0; const get = function () { parent.asked++; if (parent.asked > 50) throw new Error('without end'); return real.call(this) };
parent.Object.defineProperty(it, 'contentWindow', { get, configurable: true, enumerable: true });</script>"></iframe></body>`)
	evals(t, p, [][2]string{
		{`document.getElementById("other").contentWindow === window[0]`, "true"},
		{`asked`, "1"},
		{`document.getElementById("near").contentWindow === window[1] && window.far === window[0]`, "true"},
		{`asked`, "2"},
		{`String(document.getElementById("near").contentWindow.parent.frames[0] === window[0]) + asked`, "true3"},
	})
}
