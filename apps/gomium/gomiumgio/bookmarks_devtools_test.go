package gomiumgio

import (
	"context"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func openWithStore(t *testing.T, st *settings.Store, target string) *Tab {
	t.Helper()
	var closed bool
	opt := localOptions(&closed)
	opt.Store = st
	win := New(theme(), opt, target)
	t.Cleanup(win.Closed)
	settle(t, win)
	return win.tab()
}

func TestBookmarksHistoryAndBuiltInPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/alpha":
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>Alpha Docs</title></head><body><h1>Alpha</h1></body></html>`)
		case "/beta":
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>Beta &lt;Guide&gt;</title></head><body><h1>Beta</h1></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := settings.Open(memfs.New("GODEEPDATA"))
	alphaURL := srv.URL + "/alpha"
	betaURL := srv.URL + "/beta"

	// 1. Start on chrome://newtab — internal URLs are skipped from history and cannot be bookmarked.
	tab := openWithStore(t, st, HomeURL)
	if tab.IsBookmarked() {
		t.Fatalf("chrome://newtab should not be bookmarked")
	}
	if tab.ToggleBookmark() {
		t.Fatalf("ToggleBookmark on chrome://newtab should return false")
	}
	ctx := context.Background()
	if hist, err := st.WebHistoryList(ctx, 20); err != nil || len(hist) != 0 {
		t.Fatalf("chrome://newtab should not be recorded in history, got %+v (err=%v)", hist, err)
	}

	// 2. Visit /alpha and /beta — both recorded in godeep.db history.
	tab.navigate(alphaURL, true)
	settle(t, tab.win)
	if tab.err != nil || tab.title() != "Alpha Docs" {
		t.Fatalf("load /alpha: err=%v title=%q", tab.err, tab.title())
	}

	// Toggle bookmark with Cmd+D via Gio frame router.
	var (
		router input.Router
		ops    op.Ops
	)
	size := image.Pt(1100, 760)
	runFrame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
		}
		tab.win.Frame(gtx)
		router.Frame(&ops)
	}
	runFrame()
	runFrame()

	router.Queue(key.Event{Name: "D", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	if !tab.IsBookmarked() {
		t.Fatalf("expected Cmd+D to bookmark %s", alphaURL)
	}
	bms, err := st.WebBookmarks(ctx)
	if err != nil || len(bms) != 1 || bms[0].URL != alphaURL || bms[0].Title != "Alpha Docs" {
		t.Fatalf("persisted bookmarks = %+v, err=%v", bms, err)
	}

	// Visit /beta too.
	tab.navigate(betaURL, true)
	settle(t, tab.win)
	hist, err := st.WebHistoryList(ctx, 20)
	if err != nil || len(hist) != 2 {
		t.Fatalf("persisted history = %+v, err=%v", hist, err)
	}

	// 3. Cmd+Y navigates to chrome://history and renders clickable entries.
	router.Queue(key.Event{Name: "Y", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	settle(t, tab.win)
	if tab.currentURL() != HistoryURL {
		t.Fatalf("after Cmd+Y, currentURL = %q, want %q", tab.currentURL(), HistoryURL)
	}
	if tab.web.page == nil || tab.title() != "Gomium — History" {
		t.Fatalf("history page title = %q, page = %v", tab.title(), tab.web.page)
	}
	if img := tab.PaintWebViewport(image.Pt(1024, 680), 1); img == nil || countDistinctColors(img) < 3 {
		t.Fatalf("history page failed to paint")
	}
	h0 := tab.web.page.Doc.ByID("hist-0")
	if h0 == nil {
		t.Fatalf("missing #hist-0 link on chrome://history")
	}
	if href := h0.Get("href"); href != alphaURL && href != betaURL {
		t.Fatalf("unexpected #hist-0 href = %q", href)
	}

	// 4. Cmd+Shift+B navigates to chrome://bookmarks and renders clickable bookmark links.
	router.Queue(key.Event{Name: "B", Modifiers: key.ModShortcut | key.ModShift, State: key.Press})
	runFrame()
	settle(t, tab.win)
	if tab.currentURL() != BookmarksURL {
		t.Fatalf("after Cmd+Shift+B, currentURL = %q, want %q", tab.currentURL(), BookmarksURL)
	}
	if tab.web.page == nil || tab.title() != "Gomium — Bookmarks" {
		t.Fatalf("bookmarks page title = %q, page = %v", tab.title(), tab.web.page)
	}
	if img := tab.PaintWebViewport(image.Pt(1024, 680), 1); img == nil || countDistinctColors(img) < 3 {
		t.Fatalf("bookmarks page failed to paint")
	}
	bm0 := tab.web.page.Doc.ByID("bm-0")
	if bm0 == nil || bm0.Get("href") != alphaURL {
		t.Fatalf("expected #bm-0 href %q, got %v", alphaURL, bm0)
	}

	// 5. A fresh Window opened on the same godeep.db sees the persisted bookmarks & history.
	tab2 := openWithStore(t, st, alphaURL)
	if !tab2.IsBookmarked() {
		t.Fatalf("new window did not load persisted bookmark for %s", alphaURL)
	}
	if len(tab2.win.HistoryEntries()) < 2 {
		t.Fatalf("new window did not load persisted history: %+v", tab2.win.HistoryEntries())
	}
	// Toggle bookmark off.
	if tab2.ToggleBookmark() {
		t.Fatalf("second ToggleBookmark should remove bookmark")
	}
	if bms, err := st.WebBookmarks(ctx); err != nil || len(bms) != 0 {
		t.Fatalf("expected 0 bookmarks after toggle off, got %+v (err=%v)", bms, err)
	}
}

func TestAutocompleteFilteringAndOverlay(t *testing.T) {
	bms := []settings.WebBookmark{
		{URL: "https://go.dev/doc", Title: "Go Documentation"},
		{URL: "https://github.com/darianmavgo/godeep", Title: "GoDeep Kernel"},
	}
	hist := []settings.WebHistoryEntry{
		{URL: "https://go.dev/doc", Title: "Go Documentation", VisitCount: 5},
		{URL: "https://golang.org/pkg", Title: "Go Packages", VisitCount: 2},
		{URL: "https://news.ycombinator.com", Title: "Hacker News", VisitCount: 3},
		{URL: "https://example.com/go-guide", Title: "Guide to Go", VisitCount: 1},
		{URL: "https://pkg.go.dev/net/http", Title: "net/http package", VisitCount: 1},
		{URL: "https://go.dev/blog", Title: "The Go Blog", VisitCount: 1},
		{URL: "https://go.dev/play", Title: "Go Playground", VisitCount: 1},
		{URL: "https://go.dev/tour", Title: "A Tour of Go", VisitCount: 1},
		{URL: "https://go.dev/ref/spec", Title: "The Go Specification", VisitCount: 1},
	}

	// Empty query returns nil.
	if got := filterSuggestions("   ", bms, hist, maxAutocompleteItems); len(got) != 0 {
		t.Fatalf("empty query returned %+v", got)
	}

	// Query "go" deduplicates https://go.dev/doc (as bookmark), ranks bookmarks first, caps at 8.
	got := filterSuggestions("go", bms, hist, maxAutocompleteItems)
	if len(got) != maxAutocompleteItems {
		t.Fatalf("len(filterSuggestions(\"go\")) = %d, want %d", len(got), maxAutocompleteItems)
	}
	if got[0].URL != "https://go.dev/doc" || got[0].Kind != suggestBookmark {
		t.Fatalf("first suggestion = %+v, want bookmark https://go.dev/doc", got[0])
	}
	seen := map[string]bool{}
	for _, s := range got {
		if seen[s.URL] {
			t.Fatalf("duplicate suggestion URL %q in %+v", s.URL, got)
		}
		seen[s.URL] = true
	}

	// Gio frame test for dropdown open, Down arrow selection, Escape dismiss.
	st := settings.Open(memfs.New("GODEEPDATA"))
	ctx := context.Background()
	for _, b := range bms {
		_ = st.WebBookmarkPut(ctx, b.URL, b.Title)
	}
	for _, h := range hist {
		_ = st.WebHistoryPut(ctx, h.URL, h.Title)
	}
	tab := openWithStore(t, st, HomeURL)

	var (
		router input.Router
		ops    op.Ops
	)
	size := image.Pt(1100, 760)
	runFrame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
		}
		tab.win.Frame(gtx)
		router.Frame(&ops)
	}
	runFrame()
	// Focus URL bar via Cmd+L, type query, verify dropdown opens and renders cleanly.
	router.Queue(key.Event{Name: "L", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	tab.bar.SetText("go")
	tab.updateAutocomplete()
	if !tab.ac.open || len(tab.ac.items) != maxAutocompleteItems {
		t.Fatalf("autocomplete not open or wrong count: open=%v n=%d", tab.ac.open, len(tab.ac.items))
	}
	runFrame()

	// Down arrow highlights index 0.
	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	runFrame()
	if tab.ac.selected != 0 {
		t.Fatalf("after DownArrow, ac.selected = %d, want 0", tab.ac.selected)
	}

	// Escape dismisses dropdown.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	runFrame()
	if tab.ac.open {
		t.Fatalf("expected Escape to dismiss autocomplete dropdown")
	}
}

func TestDevToolsF12AndLiveJSEval(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>DevTools Live</title></head><body>
			<h1 id="msg">initial</h1>
			<script>
				console.log("boot-log");
				console.warn("boot-warn");
				console.error("boot-err");
			</script>
		</body></html>`)
	}))
	defer srv.Close()

	tab := open(t, srv.URL+"/")
	if tab.err != nil || tab.web.page == nil {
		t.Fatalf("load page: err=%v page=%v", tab.err, tab.web.page)
	}

	var (
		router input.Router
		ops    op.Ops
	)
	size := image.Pt(1100, 760)
	runFrame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
		}
		tab.win.Frame(gtx)
		router.Frame(&ops)
	}
	runFrame()
	runFrame()

	// F12 opens DevTools drawer.
	router.Queue(key.Event{Name: key.NameF12, State: key.Press})
	runFrame()
	if !tab.devtools.open {
		t.Fatalf("expected F12 to open DevTools drawer")
	}

	// Evaluate live JS expression + DOM mutation via EvalDevTools.
	res, err := tab.EvalDevTools("6 * 7")
	if err != nil || res != "42" {
		t.Fatalf("EvalDevTools(6*7) = %q, %v", res, err)
	}
	_, err = tab.EvalDevTools(`document.getElementById("msg").textContent = "from-devtools"`)
	if err != nil {
		t.Fatalf("EvalDevTools DOM mutation error: %v", err)
	}
	if got := tab.web.page.Doc.ByID("msg").TextContent(); got != "from-devtools" {
		t.Fatalf("#msg text = %q, want %q", got, "from-devtools")
	}

	// Verify console log/warn/error/eval/result entries exist.
	levels := map[string]int{}
	for _, e := range tab.web.page.ConsoleSnapshot() {
		levels[e.Level]++
	}
	for _, want := range []string{"log", "warn", "error", "eval", "result"} {
		if levels[want] == 0 {
			t.Errorf("missing console level %q in snapshot %+v", want, tab.web.page.ConsoleSnapshot())
		}
	}

	// Render frame with DevTools open and verify F12 closes it.
	runFrame()
	router.Queue(key.Event{Name: key.NameF12, State: key.Press})
	runFrame()
	if tab.devtools.open {
		t.Fatalf("expected second F12 to close DevTools drawer")
	}

	// Verify HTML escaping on built-in pages (no unescaped script tags).
	htmlOut := bookmarksPageHTML([]settings.WebBookmark{{
		URL:   `https://example.com/?a=1&b="2"`,
		Title: `<script>alert(1)</script>`,
	}})
	if strings.Contains(htmlOut, "<script>alert(1)</script>") {
		t.Fatalf("bookmarksPageHTML did not escape title")
	}
	if !strings.Contains(htmlOut, fmt.Sprintf("&lt;script&gt;alert(1)&lt;/script&gt;")) {
		t.Fatalf("bookmarksPageHTML missing escaped title")
	}
}
