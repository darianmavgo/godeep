package gomiumgio

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/devtools"
)

// The Performance panel opens a recording that was saved with its scripts in a tab of its
// own, whether or not the tools are docked. A site can't open that page.
func TestToolsTrace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, "function busy() { for (const end = Date.now() + 20; Date.now() < end;); }\nbusy(); setInterval(busy, 100)")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><title>One</title><h1>One</h1><script src=a.js></script>
			<button style="position:fixed;left:0;top:0;width:200px;height:200px" onclick="window.got = String(open('`+devtools.TraceApp+`') === null || 'a window')">open</button>`)
	}))
	defer srv.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/")

	tab := r.win.tab()
	r.click(float32(tab.viewX+50), float32(tab.viewY+50))
	for range 60 {
		r.run()
	}
	if got := r.eval("String(window.got)"); !strings.Contains(got, "true") && !strings.Contains(got, "a window") {
		t.Fatalf("the button: %s", got)
	}
	if n := r.win.Tabs(); n != 1 {
		t.Fatalf("a site has opened a page of the tools: %d tabs", n)
	}

	tab.openTools("timeline", nil)
	r.toolsSay("Largest Contentful Paint")
	r.toolsRun(`import('./panels/timeline/timeline.js').then((m) => { globalThis.panel = m.TimelinePanel.TimelinePanel.instance(); panel.recordReload(); }); ""`)
	r.toolsSay("Bottom-up")
	r.toolsRun(`import('./models/workspace/workspace.js').then((w) => {
		const m = w.FileManager.FileManager.instance();
		m.save = (name, data) => { globalThis.kept = [name, data]; return Promise.resolve(true) }; m.close = () => {};
		panel.saveToFile({ includeResourceContent: true, includeSourceMaps: false, addModifications: true, shouldCompress: true });
	}); ""`)
	r.until("a file", func() bool { return r.toolsRun(`globalThis.kept ? "yes" : "no"`) == "yes" })
	r.toolsRun(`panel.loadFromFile(new File([Uint8Array.from(atob(kept[1].base64), (c) => c.charCodeAt(0))], kept[0], { type: "application/gzip" })); ""`)
	r.until("a tab", func() bool { return r.win.Tabs() == 2 })
	app := r.win.tab()
	if app == tab || r.win.tabOf(app.seat) != 1 {
		t.Fatal("it isn't shown beside its page")
	}
	text := ""
	for end := time.Now().Add(60 * time.Second); !strings.Contains(text, "Bottom-up") || !strings.Contains(text, "LCP breakdown"); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the recording isn't shown but %q, %v", text, app.err)
		}
		r.frame(16*time.Millisecond, r.win.Frame)
		if p := app.WebPage(); p != nil && !app.loading {
			var err error
			if text, err = p.EvalConsole(toolsText); err != nil {
				t.Fatal(err)
			}
		}
	}
	shot(t, r.win, "tools-trace", image.Pt(1264, 892))
	r.win.awaitHistory(t.Context())
	for _, h := range r.win.historyEntries {
		if strings.HasPrefix(h.URL, "devtools:") {
			t.Error("it is in the history")
		}
	}

	r.press("W", key.ModShortcut)
	r.until("the page again", func() bool { return r.win.Tabs() == 1 })
	tab.navigate(devtools.TraceApp, true)
	r.until("no page", func() bool { return !tab.loading })
	if tab.err == nil {
		t.Error("its address opens it")
	}
}
