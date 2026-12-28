package gomiumgio

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/fetch"
)

// Two windows of a browser have cookies, workers and channels together, as in
// Chromium. One goes on when the other is closed, or has a script that keeps it
// busy.
func TestWindowsShareProfile(t *testing.T) {
	s := newWebSite(t)
	s.at("app.test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.SetCookie(w, &http.Cookie{Name: "visit", Value: "1", Path: "/"}) // of the session: in no file
		_, _ = io.WriteString(w, `<!doctype html><title>-</title><script>
			const c = new BroadcastChannel("c"), shared = new SharedWorker("/shared.js");
			c.onmessage = (e) => { document.title = "heard " + e.data; };
			const count = () => fetch("/count").then((r) => r.text()).then((n) => { document.title = "count " + n; });
			const meet = () => { shared.port.onmessage = (e) => { document.title = "shared " + e.data; }; shared.port.postMessage(0); };
			(async () => {
				const s = navigator.serviceWorker;
				await s.register("/sw.js");
				if (!s.controller) await new Promise((r) => { s.oncontrollerchange = r; });
				await count();
			})();
		</script>`)
	})
	script := func(at, js string) {
		s.at("app.test"+at, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, js)
		})
	}
	script("/sw.js", `let n = 0; oninstall = () => skipWaiting(); onactivate = (e) => e.waitUntil(clients.claim());
		onfetch = (e) => { if (new URL(e.request.url).pathname === "/count") e.respondWith(new Response(String(++n))); };`)
	script("/shared.js", "let n = 0; onconnect = (e) => { const p = e.ports[0]; p.onmessage = () => p.postMessage(++n); };")

	st, all := s.profile(), new(Profiles)
	open := func(name string) *browser {
		p := all.Use(name, func() *fetch.Fetcher { return s.fetcher(t) })
		return s.window(t, Options{Profile: p, Store: st}, "https://app.test/")
	}
	a := open("one")
	a.title("count 1")
	b := open("one")
	b.title("count 2") // of the same worker
	if got := s.cookiesOf("GET https://app.test/ "); got != "visit=1" {
		t.Errorf("the second window sent the cookies %q", got)
	}
	if n := len(s.asked("GET https://app.test/shared.js")); n != 1 {
		t.Errorf("the shared worker was fetched %d times", n)
	}
	a.eval("meet()")
	a.title("shared 1")
	b.eval("meet()")
	b.title("shared 2")
	b.eval("c.postMessage(1)")
	a.title("heard 1")

	apart := open("two")
	apart.title("count 1")

	// Nobody draws a or takes its messages, as when its script doesn't end.
	busy := make(chan struct{})
	page := a.win.tab().web.page
	go func() {
		defer close(busy)
		_, _ = page.EvalV8(t.Context(), "for (const end = Date.now() + 3000; Date.now() < end;); 0")
	}()
	time.Sleep(200 * time.Millisecond)
	b.eval("c.postMessage(2); count()")
	b.title("count 3")
	b.eval("location.reload()")
	b.title("count 4")
	b.eval("meet()")
	b.title("shared 3")
	select {
	case <-busy:
		t.Error("the other window waited for the script to end")
	default:
	}
	<-busy
	a.title("heard 2")

	a.quit()
	b.eval("count()")
	b.title("count 5")
	b.eval("shared.port.postMessage(0)") // the other window had started that worker
	b.title("shared 4")
	b.quit()
	if len(all.open) != 1 {
		t.Errorf("%d profiles are open, not 1", len(all.open))
	}
	open("one").title("count 1") // a new run of the worker
}
