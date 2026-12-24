package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A frame that shows no document has none for scripts either: one that refuses
// to be framed, that can't be reached, or that is deeper than is shown.
func TestShutFrames(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/refuses" {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		if r.URL.Path != "/empty" {
			io.WriteString(w, "<!doctype html><p>text")
		}
	}))
	defer other.Close()
	away := httptest.NewServer(http.NotFoundHandler())
	away.Close()
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/self" {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		io.WriteString(w, `<!doctype html><iframe id=a src="`+other.URL+`/refuses"></iframe><iframe id=b src="`+away.URL+`/"></iframe><iframe id=c src="`+other.URL+`/empty"></iframe><iframe id=d src="/self"></iframe><iframe id=e></iframe>`)
	}))
	defer own.Close()
	p, err := LoadHTMLWithOptions(t.Context(), own.URL+"/", mustGet(t, own.URL+"/"), Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	evals(t, p, [][2]string{
		{`globalThis.see = (f) => { let r = String(f.contentDocument) + "/"; for (const g of [() => f.contentWindow.document, () => f.contentWindow.location.href]) { try { r += g() } catch (e) { r += e.name } } return r }; [a, b, c, d].map(see).join()`, "null/SecurityErrorSecurityError,null/SecurityErrorSecurityError,null/SecurityErrorSecurityError,null/SecurityErrorSecurityError"},
		{`e.contentDocument.URL + e.contentWindow.location.href`, "about:blankabout:blank"},
		{`const n = document.createElement("iframe"); n.src = "` + other.URL + `/"; document.body.append(n); n.contentDocument.URL + n.contentWindow.location.href + n.contentDocument.body.innerHTML`, "about:blankabout:blank"},
	})
}

// A page from a file has no origin, but what it writes into a frame is its own.
func TestFrameOfAFile(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "file:///ram/a.html", `<!doctype html><iframe id=f srcdoc="<p id=i>in</p><script>window.said = 5</script>"></iframe><iframe id=s sandbox=allow-scripts srcdoc=x></iframe>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	evals(t, p, [][2]string{{`f.contentWindow.said + f.contentDocument.getElementById("i").textContent + s.contentDocument`, "5innull"}})
}

// What a script takes from a frame works for the page around it.
func TestFunctionsOfAFrame(t *testing.T) {
	p := loadHTML(t, `<!doctype html><iframe id=f></iframe><p id=x>1</p>`)
	evals(t, p, [][2]string{
		{`globalThis.w = f.contentWindow; globalThis.r = []; const a = w.JSON.parse('{"a":[1]}'); a.a[0] + w.JSON.stringify({b: [2]})`, `1{"b":[2]}`},
		{`w.addEventListener.call(window, "own", () => r.push("window")); w.EventTarget.prototype.addEventListener.call(x, "own", () => r.push("node")); dispatchEvent(new Event("own")); x.dispatchEvent(new Event("own")); r.join()`, "window,node"},
		{`w.document.querySelector.call(document, "p").id + w.Array.prototype.map.call([1, 2], (v) => v * 2)`, "x2,4"},
		{`w.setTimeout.call(window, () => r.push("timer"), 0); w.Promise.resolve(3).then((v) => r.push(v)); typeof w.fetch.call(window, "data:,abc").then`, "function"},
		{`w.Function.prototype.toString.call(function a() { return 1 }) + w.Object.prototype.toString.call(new Date)`, "function a() { return 1 }[object Date]"},
		{`w.fetch.call(window, "data:,abc").then((a) => a.text()).then((s) => r.push(s)); JSON.parse = null; w.JSON.parse("1") + ""`, "1"},
		{`window.addEventListener = null; w.addEventListener.call(window, "own", () => r.push("kept")); dispatchEvent(new Event("own")); r.at(-1)`, "kept"},
	})
	for i := 0; i < 40; i++ {
		p.Tick()
		time.Sleep(5 * time.Millisecond)
	}
	evals(t, p, [][2]string{{`r.sort().join()`, "3,abc,kept,node,timer,window,window"}})
}
