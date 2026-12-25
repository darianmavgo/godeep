package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

// A frame in a frame reaches the windows above it, each of another site:
// their order, what may be read of them, messages and the answers to them.
// All as Chromium 162 has it.
func TestWindowsAbove(t *testing.T) {
	var top, middle, inner *httptest.Server
	page := func(markup func() string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, markup())
		}))
		t.Cleanup(s.Close)
		return s
	}
	inner = page(func() string {
		return `<!doctype html><script>
const r = [], t = (f) => { try { r.push(String(f())) } catch (e) { r.push(e.message) } };
t(() => [parent === top, parent.parent === top, top.parent === top, parent.self === parent, top.length, parent.length, Object.keys(top)].join());
t(() => { let w = window, at; for (let i = 0; !at && i < 9; i++) { try { if (w.frames.__here) at = w } catch {} if (w === top) break; w = w.parent } return at === top });
t(() => parent.name); t(() => { top.x = 1 }); t(() => "document" in top); t(() => parent.location.href);
onmessage = (e) => { r.push(e.data + (e.source === top)); top.postMessage(r, "*") };
top.postMessage("no", "http://other.test"); parent.parent.postMessage("ask", "` + top.URL + `");</script>`
	})
	middle = page(func() string { return `<!doctype html><iframe src="` + inner.URL + `"></iframe>` })
	top = page(func() string {
		return `<!doctype html><iframe name=__here></iframe><script>got = [];
onmessage = (e) => { got.push(e.data); if (e.data === "ask") e.source.postMessage("yes", e.origin) }</script><iframe src="` + middle.URL + `"></iframe>`
	})
	p, err := LoadHTMLWithOptions(t.Context(), top.URL+"/", mustGet(t, top.URL+"/"), Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	no := func(what string) string {
		return what + `Blocked a frame with origin "` + inner.URL + `" from accessing a cross-origin frame.`
	}
	evals(t, p, [][2]string{
		{`got.flat().join("|")`, strings.Join([]string{"ask", "false,true,true,true,2,1,0,1", "true", no("Failed to read a named property 'name' from 'Window': "),
			no("Failed to set a named property 'x' on 'Window': "), no(""), no("Failed to read a named property 'href' from 'Location': "), "yestrue"}, "|")},
	})
}

// A picture has its blob if the address is revoked when the script has ended.
func TestBlobRevokedSoon(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><script>const got = [];
for (const when of ["now", "microtask", "promise", "timer"]) {
	const u = URL.createObjectURL(new Blob(["<svg xmlns='http://www.w3.org/2000/svg'/>"], { type: "image/svg+xml" })), i = new Image();
	i.onload = () => got.push(when + " loaded"); i.onerror = () => got.push(when + " failed"); i.src = u;
	const drop = () => URL.revokeObjectURL(u);
	({ now: drop, microtask: () => queueMicrotask(drop), promise: () => Promise.resolve().then(drop), timer: () => setTimeout(drop) })[when]();
}
</script></body>`)
	evals(t, p, [][2]string{{`got.sort().join()`, "microtask loaded,now failed,promise loaded,timer loaded"}})
}

// What began to load from a blob: address gets it, though the script revokes the
// address at once. A picture asks a moment later, and doesn't.
func TestBlobRevokedAtOnce(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><script>const got = [];
const blob = (text, type) => URL.createObjectURL(new Blob([text], { type }));
const put = (tag, key, u, more) => { const e = Object.assign(document.createElement(tag), more); e.onload = () => got.push(tag); e.onerror = () => got.push(tag + " error"); e[key] = u; document.body.append(e); URL.revokeObjectURL(u) };
put("script", "src", blob("window.ran = 1", "text/javascript"));
put("link", "href", blob("body { color: red }", "text/css"), { rel: "stylesheet" });
put("iframe", "src", blob("x", "text/html"));
put("img", "src", blob("<svg xmlns='http://www.w3.org/2000/svg'/>", "image/svg+xml"));
const u = blob("text"), x = new XMLHttpRequest(); x.open("GET", u); URL.revokeObjectURL(u); x.onload = () => got.push("xhr " + x.responseText); x.send();
const w = blob("postMessage(1)", "text/javascript"); new Worker(w).onmessage = () => got.push("worker"); URL.revokeObjectURL(w);
</script></body>`)
	evals(t, p, [][2]string{{`got.sort().join()`, "iframe,img error,link,script,worker,xhr text"}})
}
