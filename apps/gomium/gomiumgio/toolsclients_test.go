package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The Application panel shows which tabs a service worker controls, also those that the
// tools aren't with, and brings them to the front.
func TestToolsClients(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sw.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte("oninstall = () => skipWaiting(); onactivate = (e) => e.waitUntil(clients.claim())"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Page ` + r.URL.Path + `</title><h1>One</h1><script>navigator.serviceWorker.register("/sw.js")</script>`))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	first := r.win.tab()
	r.win.openTab(srv.URL+"/two", true)
	second := r.win.tab()
	controlled := func() {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); r.win.tab().web.page == nil || r.eval("String(navigator.serviceWorker.controller !== null)") != "true"; r.run() {
			if time.Now().After(end) {
				t.Fatal("the worker doesn't control the page")
			}
		}
	}
	controlled()
	r.win.setCur(0)
	r.run()
	controlled()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	tools := first.tools
	tools.front.Show("resources")
	r.toolsSay("Service workers")
	if got, _, err := tools.tab.WebPage().Runtime.EvalText(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
		if (n.tagName === "LI" && n.textContent.trim() === "Service workers") return n;
		for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
		const n = find(document.body); n?.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true, detail: 1 })); return String(!!n); })()`, "test"); err != nil || got != "true" {
		t.Fatal(got, err)
	}
	text := r.toolsSay("Clients", srv.URL+"/one", srv.URL+"/two")
	if i, j := strings.Index(text, "Clients"), strings.LastIndex(text, srv.URL+"/two"); j < i {
		t.Errorf("the second tab isn't among the clients: %s", text)
	}
	shot(t, r.win, "tools-clients", image.Pt(1264, 892))
	// As in Chromium, a page that is loaded again goes from the list until the tools begin
	// anew or a worker claims it.
	listed := func() string {
		t.Helper()
		got, _, err := tools.tab.WebPage().Runtime.EvalText(`(() => { const all = []; const find = (n) => { if (n.classList?.contains("service-worker-client")) all.push(n.textContent.trim().split("/").pop()); if (n.shadowRoot) find(n.shadowRoot); for (const c of n.children || []) find(c); };
			find(document.body); return all.sort().join(); })()`, "test")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := listed(); got != "one,two" {
		t.Errorf("the clients are %s", got)
	}
	first.reload()
	for end := time.Now().Add(10 * time.Second); listed() != "two"; r.run() {
		if time.Now().After(end) {
			t.Fatalf("after a reload the clients are %s", listed())
		}
	}
	raised := 0
	r.win.opt.Raise = func() { raised++ }
	got, _, err := tools.tab.WebPage().Runtime.EvalText(`(() => { const all = []; const find = (n) => { if (n.classList?.contains("service-worker-client")) all.push(n); if (n.shadowRoot) find(n.shadowRoot); for (const c of n.children || []) find(c); };
		find(document.body); const of = all.find((n) => n.textContent.includes("/two")); of?.querySelector("devtools-button").click(); return all.length + " " + !!of; })()`, "test")
	if err != nil || got != "1 true" {
		t.Fatalf("clients: %s %v", got, err)
	}
	for end := time.Now().Add(10 * time.Second); r.win.tab() != second; r.run() {
		if time.Now().After(end) {
			t.Fatal("the button doesn't show the other tab")
		}
	}
	if raised != 1 {
		t.Errorf("raised %d times", raised)
	}
}
