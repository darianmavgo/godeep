package gomiumgio

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A page over https gets nothing over http, but for pictures, which are asked
// for over https instead.
func TestSecurityMixedContent(t *testing.T) {
	s := newWebSite(t)
	s.at("cdn.test/lib.js", script(`window.lib = 1`))
	s.at("cdn.test/a.css", func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Content-Type", "text/css") })
	tells := `<script>parent.postMessage("frame", "*")</script>`
	s.page("cdn.test/frame", tells)
	s.at("cdn.test/data", func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Access-Control-Allow-Origin", "*") })
	s.at("app.test/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://cdn.test/data", http.StatusFound)
	})
	s.at("app.test/frame-away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://cdn.test/frame", http.StatusFound)
	})
	s.page("app.test/inner", `<script>onmessage = (e) => parent.postMessage(e.data, "*")</script><iframe src="http://cdn.test/frame"></iframe>`)
	const body = `<title>...</title><script>window.told = []; onmessage = (e) => told.push(e.data)</script>
		<iframe src="http://cdn.test/frame"></iframe><iframe src="/frame-away"></iframe><iframe src="/inner"></iframe>`
	s.page("app.test/", `<!doctype html>`+body+`<link rel=stylesheet href="http://cdn.test/a.css"><script src="http://cdn.test/lib.js"></script><img src="http://cdn.test/pic.png">
		<script>(async () => { const r = [typeof lib]; for (const u of ["http://cdn.test/data", "/away"]) r.push(await fetch(u).then(() => "read", (e) => e.name));
			r.push(await new Promise((done) => { try { const w = new WebSocket("ws://cdn.test/"); w.onerror = () => done("refused"); w.onopen = () => done("open"); } catch (e) { done("refused"); } }));
			setTimeout(() => { document.title = r.concat(told).join() }, 700) })()</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("undefined,TypeError,TypeError,refused")
	if got := s.asked("GET http://"); len(got) > 0 {
		t.Errorf("asked over http: %v", got)
	}
	if len(s.asked("GET https://cdn.test/pic.png")) == 0 {
		t.Error("the picture was not asked for over https")
	}
	b.quit()

	// A page over http may.
	s.page("app.test/old", `<!doctype html>`+body+`<script>setTimeout(() => { document.title = "told " + told.length }, 1500)</script>`)
	b = s.open(t, s.profile(), "http://app.test/old")
	b.wait(10*time.Second, func() bool { return strings.HasPrefix(b.win.tab().title(), "told") })
	if got := b.win.tab().title(); got != "told 3" {
		t.Errorf("a page over http: %s, want 3 frames", got)
	}
}
