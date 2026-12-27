package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The Application panel tests whether the page is kept for the Back button, and says why
// one isn't.
func TestToolsBackForward(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		text := "<!doctype html><title>Kept</title><h1>One</h1>"
		if r.URL.Path == "/channel" {
			text += `<script>window.c = new BroadcastChannel("c"); c.onmessage = () => {}</script>`
		}
		_, _ = w.Write([]byte(text))
	}))
	defer srv.Close()
	for _, c := range []struct{ path, want string }{
		{"/one", "Successfully served from back/forward cache"},
		{"/channel", "BroadcastChannel instance with registered listeners"},
	} {
		r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+c.path)
		r.press(key.NameF12, 0)
		r.toolsSay("Elements", "Styles")
		tools := r.win.tab().tools
		tools.front.Show("resources")
		r.toolsSay("Back/forward cache")
		click := func(what string) {
			t.Helper()
			for range 300 {
				got, _, err := tools.tab.WebPage().Runtime.EvalText(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
					if (/^(LI|DEVTOOLS-BUTTON)$/.test(n.tagName) && n.textContent.trim() === `+strconv.Quote(what)+`) return n;
					for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
					const n = find(document.body); if (!n) return "";
					if (n.tagName === "LI") n.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true, detail: 1 })); else n.click();
					return "clicked"; })()`, "test")
				if err != nil {
					t.Fatal(err)
				}
				if got == "clicked" {
					return
				}
				r.run()
			}
			t.Fatalf("no %q", what)
		}
		click("Back/forward cache")
		r.toolsSay("Test back/forward cache")
		click("Test back/forward cache")
		r.toolsSay(c.want)
		shot(t, r.win, "tools-kept"+c.path[1:], image.Pt(1264, 892))
	}
}
