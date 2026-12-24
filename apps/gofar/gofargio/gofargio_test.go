package gofargio

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"godeep/apps/gofar"
	"godeep/pkg/panel"
)

// shot lays out the window and draws it on the CPU, as pkg/gioapp does.
// With GOFAR_SHOTS=DIR it also writes DIR/name.png to look at.
func shot(t *testing.T, w *Window, name string, size image.Point) *image.RGBA {
	t.Helper()
	var (
		router input.Router
		ops    op.Ops
		r      cpurender.Renderer
	)
	img := image.NewRGBA(image.Rectangle{Max: size})
	for range 2 { // the second frame sees the first's input areas
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		w.Frame(gtx)
		router.Frame(&ops)
	}
	r.Render(img, &ops)
	if dir := os.Getenv("GOFAR_SHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	return img
}

func theme() *material.Theme {
	return panel.Theme(rgb(0x2b2d31), rgb(0x00bcd7), rgb(0x00bcd7), nil, nil)
}

func localOptions(closed *bool) Options {
	read := os.ReadFile
	return Options{
		Open: func(ctx context.Context, target string) (*gofar.Document, error) {
			return gofar.OpenPage(ctx, target, read, nil)
		},
		Images: func(ctx context.Context, doc *gofar.Document, put func(string, image.Image)) {
			gofar.LoadImages(ctx, doc, read, nil, put)
		},
		Go:    func(_ string, fn func()) { go fn() },
		Close: func() { *closed = true },
	}
}

// settle waits until no tab of win is loading and nothing has woken it
// for 300 ms (images come after a page).
func settle(t *testing.T, win *Window) {
	t.Helper()
	receive := func() {
		for _, tb := range win.tabs {
			tb.receive()
		}
	}
	busy := func() bool {
		for _, tb := range win.tabs {
			if tb.loading {
				return true
			}
		}
		return false
	}
	deadline := time.After(10 * time.Second)
	for busy() {
		select {
		case <-win.Wake():
			receive()
		case <-deadline:
			t.Fatal("still loading after 10 s")
		}
	}
	for quiet := time.After(300 * time.Millisecond); ; {
		select {
		case <-win.Wake():
			receive()
			continue
		case <-quiet:
		}
		break
	}
}

// open makes a window on target and waits for its page and images; it
// returns the window's tab.
func open(t *testing.T, target string) *Tab {
	t.Helper()
	var closed bool
	win := New(theme(), localOptions(&closed), target)
	t.Cleanup(win.Closed)
	settle(t, win)
	return win.tab()
}

func TestPageWindow(t *testing.T) {
	dir := t.TempDir()
	const pix = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	page := filepath.Join(dir, "page.html")
	if err := os.WriteFile(page, []byte(`<!doctype html><title>Test page</title><body>
		<header><h1>GoFar</h1><p>A <a href="other.html">link</a>, <b>bold</b>, <em>italic</em> and <code>code</code> in one paragraph that is long enough to wrap onto a second line in the column.</p></header>
		<main><h2>A list</h2><ul><li>one</li><li>two<ol><li>nested</li></ol></li></ul>
		<blockquote><p>Quoted text.</p></blockquote>
		<img src="data:image/png;base64,`+pix+`" width="120" height="40" alt="dot">
		<table><tr><th>key</th><th>value</th></tr><tr><td>a</td><td>1</td></tr></table>
		<pre>func main() {
	println("hi")
}</pre>
		<section><div><article><div><p>Five layers down: <a href="deep.html">still a link</a></p></div></article></div></section></main></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	w := open(t, page)
	if w.err != nil {
		t.Fatal(w.err)
	}
	if w.web.page == nil {
		t.Fatalf("expected HTML page to load through pkg/web/content")
	}
	if w.title() != "Test page" {
		t.Errorf("title = %q, want %q", w.title(), "Test page")
	}
	if done, total, finished := w.web.page.AsyncImageProgress(); !finished || done != 1 || total != 1 {
		t.Errorf("image stream = %d/%d finished=%v, want 1/1 finished", done, total, finished)
	}
	// Images stream in after the page and are attached by the next frame.
	shot(t, w.win, "page", image.Pt(1100, 760))
	if len(w.web.page.Replaced) != 1 {
		t.Errorf("got %d decoded replaced images, want 1", len(w.web.page.Replaced))
	}
	if w.web.box == nil || !w.web.cacheValid {
		t.Errorf("expected cached web viewport render (box=%v cacheValid=%v)", w.web.box != nil, w.web.cacheValid)
	}
}

func TestTabs(t *testing.T) {
	dir := t.TempDir()
	pages := map[string]string{
		"a.html": `<title>Alpha</title><h1>A</h1><p><a href="b.html">to b</a></p>`,
		"b.html": `<title>Beta</title><h1>B</h1>`,
		"c.html": `<title>Gamma</title><h1>C</h1>`,
	}
	for name, body := range pages {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var closed bool
	win := New(theme(), localOptions(&closed), filepath.Join(dir, "a.html"))
	t.Cleanup(win.Closed)
	win.openTab(filepath.Join(dir, "b.html"), false) // a ⌘-click: behind
	win.openTab(filepath.Join(dir, "c.html"), true)  // a ⌘⇧-click: shown
	settle(t, win)
	if win.Tabs() != 3 || win.cur != 2 {
		t.Fatalf("%d tabs, showing %d", win.Tabs(), win.cur)
	}
	var titles []string
	for _, tb := range win.tabs {
		titles = append(titles, tb.title())
	}
	if got := strings.Join(titles, ","); got != "Alpha,Beta,Gamma" {
		t.Errorf("tabs %s (the one in the back must load too)", got)
	}
	shot(t, win, "tabs", image.Pt(1100, 500))

	// Each tab keeps its own history.
	win.selectTab(0)
	win.tab().navigate(filepath.Join(dir, "b.html"), true)
	settle(t, win)
	if len(win.tabs[0].history) != 2 || len(win.tabs[2].history) != 1 {
		t.Errorf("histories %d and %d", len(win.tabs[0].history), len(win.tabs[2].history))
	}
	win.closeTab(0)
	if win.Tabs() != 2 || win.cur != 0 || win.tab().title() != "Beta" {
		t.Errorf("after closing the shown first tab: %d tabs, showing %d (%s)", win.Tabs(), win.cur, win.tab().title())
	}
	win.closeTab(1)
	win.closeTab(0)
	if !closed {
		t.Error("closing the last tab didn't close the window")
	}
}

// A file of another app's is handed over, and the tab stays where it is.
func TestOpenFileHandsOver(t *testing.T) {
	page := writeHTML(t, "a.html", `<!doctype html><title>A</title><p>a`)
	var closed bool
	var got []string
	opt := localOptions(&closed)
	opt.OpenFile = func(target string) bool {
		if !strings.HasSuffix(target, ".db") {
			return false
		}
		got = append(got, target)
		return true
	}
	win := New(theme(), opt, page)
	t.Cleanup(win.Closed)
	settle(t, win)
	w := win.tab()
	shown, n := w.addressNow(), len(w.history)
	w.navigate("/tmp/x.db", true)
	win.OpenTab("file:///tmp/y.db", true)
	w.navigate("https://127.0.0.1:1/z.db", true) // the web's stays the browser's
	if w.cancel != nil {
		w.cancel()
	}
	if want := []string{"/tmp/x.db", "file:///tmp/y.db"}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("handed over %q, want %q", got, want)
	}
	if len(win.tabs) != 1 {
		t.Errorf("%d tabs, want 1", len(win.tabs))
	}
	if w.history[n-1] != shown || len(w.history) != n+1 {
		t.Errorf("history %q", w.history)
	}
}
