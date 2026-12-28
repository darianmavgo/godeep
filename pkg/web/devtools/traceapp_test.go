package devtools

import (
	"image"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// TestTraceApp saves a recording with its scripts, and loads it: the Performance panel
// opens a window for that, which shows it.
func TestTraceApp(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<!doctype html><title>one</title><h1>Hello</h1><script src=a.js></script>",
		"/a.js": "function busy() { for (const end = Date.now() + 20; Date.now() < end;); }\nbusy(); setInterval(busy, 100)"})+"/")
	ws := content.NewWindows(func() {})
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Window: ws.New(), AsyncImages: true}, b, Window{}, "timeline")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	var app *Frontend
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	run := func(f *Frontend, js string) string {
		t.Helper()
		s, _, err := f.Page.Runtime.EvalText(js, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	until := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			b.tick()
			b.page.RenderViewport(img, 1, nil)
			f.Page.Tick()
			if app != nil {
				app.Page.Tick()
			}
			if done() {
				return
			}
		}
		t.Log(run(f, deepText), f.Page.ConsoleSnapshot())
		t.Fatalf("never: %s", what)
	}
	until("panel", func() bool { return strings.Contains(run(f, deepText), "Largest Contentful Paint") })
	run(f, `import('./panels/timeline/timeline.js').then((m) => { globalThis.panel = m.TimelinePanel.TimelinePanel.instance(); panel.recordReload(); }); ""`)
	until("recording", func() bool { return strings.Contains(run(f, deepText), "Bottom-up") })
	run(f, `import('./models/workspace/workspace.js').then((w) => {
		const m = w.FileManager.FileManager.instance();
		m.save = (name, data) => { globalThis.kept = [name, data]; return Promise.resolve(true) }; m.close = () => {};
		panel.saveToFile({ includeResourceContent: true, includeSourceMaps: false, addModifications: true, shouldCompress: true });
	}); ""`)
	until("file", func() bool { return run(f, "String(!!globalThis.kept)") == "true" })
	run(f, `panel.loadFromFile(new File([Uint8Array.from(atob(kept[1].base64), (c) => c.charCodeAt(0))], kept[0], { type: "application/gzip" })); ""`)
	var ask content.WindowAsk
	until("window", func() bool {
		for _, ask = range ws.Take() {
			return true
		}
		return false
	})
	if ask.Do != content.WindowOpen || ask.URL != TraceApp || ask.From.Origin != "devtools://devtools" {
		t.Fatalf("%v %q from %q", ask.Do, ask.URL, ask.From.Origin)
	}
	opt := content.Options{ViewportWidth: 1200, ViewportHeight: 700, Window: ask.Window, AsyncImages: true}
	if app, err = HostTrace(t.Context(), &opt, Window{}); err != nil {
		t.Fatal(err)
	}
	if app.Page, err = content.LoadWithOptions(t.Context(), ask.URL, opt); err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	text := ""
	defer func() {
		if t.Failed() {
			t.Log(text)
			for _, m := range app.Page.ConsoleSnapshot() {
				t.Log(m)
			}
		}
		shot(t, app.Page, "traceapp")
	}()
	until("recording in its window", func() bool {
		text = run(app, deepText)
		return strings.Contains(text, "Bottom-up") && strings.Contains(text, "LCP breakdown")
	})
}
