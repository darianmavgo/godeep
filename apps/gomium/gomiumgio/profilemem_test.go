package gomiumgio

import (
	"io"
	"net/http"
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// A closed window gives its page back, though what it had started or joined
// goes on for the windows that are left.
func TestClosedWindowGivesPageBack(t *testing.T) {
	s := newWebSite(t)
	s.at("app.test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><title>-</title><script>
			const c = new BroadcastChannel("c"), shared = new SharedWorker("/shared.js");
			c.onmessage = (e) => { document.title = "heard " + e.data; };
			addEventListener("storage", () => {});
			shared.port.onmessage = (e) => { document.title = "ready " + e.data; };
			const s = navigator.serviceWorker, ready = new Promise((r) => { s.oncontrollerchange = r; });
			const o = indexedDB.open("d", 1);
			o.onupgradeneeded = () => o.result.createObjectStore("s");
			o.onsuccess = () => s.register("/sw.js").then(() => s.controller || ready).then(() => shared.port.postMessage(0));
		</script>`)
	})
	script := func(at, js string) {
		s.at("app.test"+at, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, js)
		})
	}
	script("/sw.js", `oninstall = () => skipWaiting(); onactivate = (e) => e.waitUntil(clients.claim());`)
	script("/shared.js", "let n = 0; onconnect = (e) => { const p = e.ports[0]; p.onmessage = () => p.postMessage(++n); };")

	st, all := s.profile(), new(Profiles)
	open := func() *browser {
		p := all.Use("one", func() *fetch.Fetcher { return s.fetcher(t) })
		return s.window(t, Options{Profile: p, Store: st}, "https://app.test/")
	}
	closed := func(want string) weak.Pointer[content.Page] {
		w := open()
		w.title(want)
		page := weak.Make(w.win.tab().web.page)
		w.quit()
		w.win, w.r = nil, nil
		return page
	}
	// The first has started the workers, the second has only joined them.
	first := open()
	first.title("ready 1")
	kept := open()
	kept.title("ready 2")
	pages := map[string]weak.Pointer[content.Page]{"that joined": closed("ready 3"), "that started them": weak.Make(first.win.tab().web.page)}
	first.quit()
	first.win, first.r = nil, nil
	first = nil
	for name, page := range pages {
		for wait := 10 * time.Millisecond; page.Value() != nil; wait *= 2 {
			if wait > 3*time.Second {
				t.Errorf("the page of the window %s is still there", name)
				break
			}
			runtime.GC()
			time.Sleep(wait)
		}
	}
	kept.eval("shared.port.postMessage(0)")
	kept.title("ready 4")
}
