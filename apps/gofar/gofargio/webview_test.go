package gofargio

import (
	"context"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	weblayout "godeep/pkg/web/layout"
)

func hasNRGBAColor(img *image.NRGBA, want color.NRGBA) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.NRGBAAt(x, y) == want {
				return true
			}
		}
	}
	return false
}

func countDistinctColors(img *image.NRGBA) int {
	if img == nil {
		return 0
	}
	seen := map[color.NRGBA]struct{}{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			seen[img.NRGBAAt(x, y)] = struct{}{}
			if len(seen) >= 32 {
				return len(seen)
			}
		}
	}
	return len(seen)
}

func boxCenter(b *weblayout.Box) (float64, float64) {
	return b.X + b.W/2, b.Y + b.H/2
}

func TestWebViewStartPageHome(t *testing.T) {
	w := open(t, HomeURL)
	if w.err != nil {
		t.Fatalf("godeep://home load error: %v", w.err)
	}
	if w.web.page == nil {
		t.Fatalf("expected godeep://home to load as a pkg/web content.Page")
	}
	if len(w.web.page.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors on godeep://home: %v", w.web.page.JSErrors)
	}
	if len(w.web.page.Warnings) > 0 {
		t.Fatalf("unexpected warnings on godeep://home: %v", w.web.page.Warnings)
	}

	img := w.PaintWebViewport(image.Pt(1024, 720), 1)
	if img == nil || img.Bounds().Dx() != 1024 || img.Bounds().Dy() != 720 {
		t.Fatalf("unexpected painted viewport bounds: %v", img)
	}
	if n := countDistinctColors(img); n < 6 {
		t.Fatalf("expected rich rendered start page, got only %d distinct colors", n)
	}
	// Verify dark background, GoDeep cyan accent, and YouTube red badge pixels.
	for _, c := range []color.NRGBA{
		{0x18, 0x1a, 0x1f, 0xff}, // page background
		{0x00, 0xbc, 0xd7, 0xff}, // accent
		{0xff, 0x00, 0x33, 0xff}, // YouTube icon
		{0x20, 0x23, 0x2b, 0xff}, // quick-link card
	} {
		if !hasNRGBAColor(img, c) {
			t.Errorf("godeep://home viewport missing expected pixel color %+v", c)
		}
	}

	// Verify quick link boxes exist and hit-test to their exact target URLs.
	for id, wantHref := range map[string]string{
		"link-youtube":   "https://www.youtube.com",
		"link-github":    "https://github.com",
		"link-hn":        "https://news.ycombinator.com",
		"link-wikipedia": "https://en.wikipedia.org",
		"link-google":    "https://www.google.com",
		"link-godocs":    "https://pkg.go.dev",
		"link-banquet":   "godeep.db",
	} {
		node := w.web.page.Doc.ByID(id)
		if node == nil {
			t.Fatalf("missing quick link #%s", id)
		}
		b := findBoxForNode(w.web.box, node)
		if b == nil || b.W <= 0 || b.H <= 0 {
			t.Fatalf("quick link #%s has invalid layout box: %+v", id, b)
		}
		cx, cy := boxCenter(b)
		hit := w.HitTestWeb(cx, cy)
		a := ancestorTag(hit, "a")
		if a == nil {
			t.Fatalf("hit-testing #%s at (%.1f, %.1f) returned %v, not inside <a>", id, cx, cy, hit)
		}
		if got := resolveWebHref(w.web.page, a.Get("href")); got != wantHref {
			t.Errorf("#%s resolved href = %q, want %q", id, got, wantHref)
		}
	}

	// Full Gio window render and verify cached paint.ImageOp stays valid.
	shot(t, w.win, "home", image.Pt(1100, 760))
	if !w.web.cacheValid {
		t.Fatalf("expected cached paint.ImageOp after Gio frame")
	}
}

func TestWebViewYouTubeLikePage(t *testing.T) {
	dir := t.TempDir()
	ytFile := filepath.Join(dir, "youtube.html")
	markup := `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>YouTube — GoFar Watch</title>
<style>
  * { box-sizing: border-box; }
  body { margin: 0; background: #0f0f0f; color: #f1f1f1; font-family: sans-serif; }
  header { display: flex; align-items: center; gap: 12px; padding: 12px 20px; background: #181818; border-bottom: 1px solid #303030; }
  .layout { display: flex; gap: 20px; padding: 20px; }
  .player-col { flex: 2; }
  .rail { flex: 1; display: grid; grid-template-columns: 1fr; gap: 12px; }
  video { width: 640px; height: 360px; background: #000000; display: block; border-radius: 10px; }
  .card { display: flex; gap: 10px; padding: 10px; background: #212121; border-radius: 8px; }
  .sub-btn { padding: 8px 16px; border-radius: 18px; background: #cc0000; color: #ffffff; border: none; font-weight: bold; }
  .spacer { height: 700px; background: #141414; margin-top: 24px; padding: 16px; }
</style>
</head>
<body>
  <header>
    <svg width="28" height="20" viewBox="0 0 28 20">
      <rect x="0" y="0" width="28" height="20" rx="5" fill="#ff0000"/>
      <polygon points="11,5 11,15 20,10" fill="#ffffff"/>
    </svg>
    <strong>YouTube</strong>
  </header>
  <main class="layout">
    <section class="player-col">
      <video id="main-video" width="640" height="360" controls></video>
      <h1 id="video-title">Pure-Go Browser Demo</h1>
      <div id="player-status">loading...</div>
      <button id="sub-btn" class="sub-btn" type="button">Subscribe</button>
      <div id="comments"></div>
      <div class="spacer">More recommended videos below the fold</div>
    </section>
    <aside class="rail">
      <div class="card">
        <svg width="80" height="45" viewBox="0 0 80 45"><rect width="80" height="45" fill="#2b59c3"/></svg>
        <div><strong>Next Up #1</strong><p>Blink Layout Engine</p></div>
      </div>
      <div class="card">
        <svg width="80" height="45" viewBox="0 0 80 45"><rect width="80" height="45" fill="#1b8a5a"/></svg>
        <div><strong>Next Up #2</strong><p>QuickJS ES2023</p></div>
      </div>
    </aside>
  </main>
  <script>
    console.log("yt-boot-ok");
    document.getElementById("player-status").textContent = "HD 60fps ready";
    var c = document.createElement("p");
    c.id = "top-comment";
    c.textContent = "First comment from QuickJS";
    document.getElementById("comments").appendChild(c);
    document.getElementById("sub-btn").addEventListener("click", function() {
      this.textContent = "Subscribed";
      document.getElementById("player-status").textContent = "Subscribed to channel";
      console.log("subscribed-clicked");
    });
  </script>
</body>
</html>`
	if err := os.WriteFile(ytFile, []byte(markup), 0o644); err != nil {
		t.Fatal(err)
	}

	w := open(t, ytFile)
	if w.err != nil {
		t.Fatalf("load youtube-like page: %v", w.err)
	}
	if w.web.page == nil {
		t.Fatalf("expected content.Page")
	}
	if w.web.page.ScriptsRun != 1 || len(w.web.page.JSErrors) != 0 {
		t.Fatalf("ScriptsRun=%d JSErrors=%v", w.web.page.ScriptsRun, w.web.page.JSErrors)
	}
	if got := w.web.page.Doc.ByID("player-status").TextContent(); got != "HD 60fps ready" {
		t.Fatalf("player-status = %q, want %q", got, "HD 60fps ready")
	}
	if w.web.page.Doc.ByID("top-comment") == nil {
		t.Fatalf("expected JS-inserted #top-comment node")
	}

	// Verify console log recorded for DevTools.
	foundLog := false
	for _, entry := range w.web.page.ConsoleSnapshot() {
		if strings.Contains(entry.Text, "yt-boot-ok") {
			foundLog = true
		}
	}
	if !foundLog {
		t.Errorf("expected yt-boot-ok in page console, got %+v", w.web.page.ConsoleSnapshot())
	}

	img := w.PaintWebViewport(image.Pt(1100, 720), 1)
	if img == nil || countDistinctColors(img) < 6 {
		t.Fatalf("expected painted YouTube-like viewport, got %d colors", countDistinctColors(img))
	}
	// Check <video> element laid out cleanly.
	vidBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("main-video"))
	if vidBox == nil || vidBox.W < 300 || vidBox.H < 200 {
		t.Fatalf("unexpected <video> layout box: %+v", vidBox)
	}
	// Check SVG red logo and card colors rendered.
	if !hasNRGBAColor(img, color.NRGBA{0xff, 0x00, 0x00, 0xff}) {
		t.Errorf("expected red SVG logo pixel")
	}

	// Click Subscribe button via hit-test and verify QuickJS handler updates DOM.
	subBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("sub-btn"))
	if subBox == nil {
		t.Fatalf("missing #sub-btn layout box")
	}
	cx, cy := boxCenter(subBox)
	w.ClickWeb(cx, cy, 0)
	if got := w.web.page.Doc.ByID("sub-btn").TextContent(); got != "Subscribed" {
		t.Fatalf("after click #sub-btn text = %q, want %q", got, "Subscribed")
	}
	if got := w.web.page.Doc.ByID("player-status").TextContent(); got != "Subscribed to channel" {
		t.Fatalf("after click #player-status = %q, want %q", got, "Subscribed to channel")
	}

	// Test smooth vertical scrolling.
	if w.web.scrollMx <= 0 {
		t.Fatalf("expected scrollable overflow on tall page, docH=%.1f", w.web.docH)
	}
	w.scrollWebBy(250)
	if w.web.scrollY < 200 {
		t.Fatalf("scrollY = %.1f after scrollWebBy(250)", w.web.scrollY)
	}
	scrolledImg := w.PaintWebViewport(image.Pt(1100, 720), 1)
	if scrolledImg == nil || w.web.cacheScrollY < 200 {
		t.Fatalf("expected scrolled viewport repaint, cacheScrollY=%d", w.web.cacheScrollY)
	}
}

func TestWebViewGitHubLikePageAndLinkHitTest(t *testing.T) {
	dir := t.TempDir()
	repoFile := filepath.Join(dir, "repo.html")
	issuesFile := filepath.Join(dir, "issues.html")
	searchFile := filepath.Join(dir, "search.html")

	if err := os.WriteFile(issuesFile, []byte(`<!doctype html><title>Issues · godeep</title><body style="background:#0d1117;color:#e6edf3"><h1>Open Issues</h1><p>Daily driver M1 tracking.</p></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(searchFile, []byte(`<!doctype html><title>Search Results</title><body style="background:#0d1117;color:#e6edf3"><h1>Search Results</h1></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	repoHTML := `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>darianmavgo/godeep · GitHub</title>
<style>
  body { margin: 0; background: #0d1117; color: #e6edf3; font-family: sans-serif; }
  .gh-head { display: flex; align-items: center; gap: 16px; padding: 14px 24px; background: #161b22; border-bottom: 1px solid #30363d; }
  .gh-nav { display: flex; gap: 18px; padding: 10px 24px; background: #0d1117; border-bottom: 1px solid #21262d; }
  .gh-nav a { color: #58a6ff; text-decoration: none; padding: 6px 10px; display: inline-block; }
  .search-box { display: flex; gap: 8px; }
  input[type="text"] { width: 240px; height: 32px; padding: 4px 10px; background: #0d1117; color: #e6edf3; border: 1px solid #30363d; border-radius: 6px; }
  button { height: 32px; padding: 0 12px; background: #238636; color: #ffffff; border: none; border-radius: 6px; }
</style>
</head>
<body>
  <header class="gh-head">
    <strong>darianmavgo / godeep</strong>
    <form id="repo-search" class="search-box" action="search.html" method="GET">
      <input id="q" type="text" name="q" placeholder="Search repository...">
      <button id="search-submit" type="submit">Search</button>
    </form>
  </header>
  <nav class="gh-nav">
    <a id="code-link" href="repo.html">Code</a>
    <a id="issues-link" href="issues.html">Issues</a>
  </nav>
  <main style="padding:24px">
    <h1>GoDeep Operating System</h1>
    <p>Pure Go kernel, desktop, and GoFar web browser.</p>
  </main>
</body>
</html>`
	if err := os.WriteFile(repoFile, []byte(repoHTML), 0o644); err != nil {
		t.Fatal(err)
	}

	w := open(t, repoFile)
	if w.err != nil || w.web.page == nil {
		t.Fatalf("load github-like page failed: err=%v page=%v", w.err, w.web.page)
	}

	img := w.PaintWebViewport(image.Pt(1024, 680), 1)
	if img == nil || !hasNRGBAColor(img, color.NRGBA{0x0d, 0x11, 0x17, 0xff}) {
		t.Fatalf("expected GitHub dark background #0d1117 in painted viewport")
	}

	// 1. Click search input, type text, backspace, and verify DOM value.
	qNode := w.web.page.Doc.ByID("q")
	qBox := findBoxForNode(w.web.box, qNode)
	if qBox == nil || qBox.W <= 0 || qBox.H <= 0 {
		t.Fatalf("missing layout box for #q input: %+v", qBox)
	}
	qx, qy := boxCenter(qBox)
	w.ClickWeb(qx, qy, 0)
	if w.web.focused != qNode {
		t.Fatalf("clicking #q did not focus input (focused=%v)", w.web.focused)
	}
	w.TypeWebText("blinx")
	w.BackspaceWebText()
	w.TypeWebText("k")
	if got := qNode.Get("value"); got != "blink" {
		t.Fatalf("input value = %q, want %q", got, "blink")
	}
	// Verify focused input paints cleanly with caret/focus ring.
	if w.PaintWebViewport(image.Pt(1024, 680), 1) == nil {
		t.Fatalf("failed to repaint focused input")
	}

	// 2. Hit-test and click #issues-link -> resolves to issues.html and navigates!
	issuesNode := w.web.page.Doc.ByID("issues-link")
	issuesBox := findBoxForNode(w.web.box, issuesNode)
	if issuesBox == nil || issuesBox.W <= 0 || issuesBox.H <= 0 {
		t.Fatalf("missing layout box for #issues-link: %+v", issuesBox)
	}
	ix, iy := boxCenter(issuesBox)
	hit := w.HitTestWeb(ix, iy)
	if ancestorTag(hit, "a") != issuesNode {
		t.Fatalf("HitTestWeb(%.1f, %.1f) = %v, want inside #issues-link", ix, iy, hit)
	}
	navURL := w.ClickWeb(ix, iy, 0)
	if !strings.HasSuffix(navURL, "/issues.html") {
		t.Fatalf("resolved link target = %q, want suffix /issues.html", navURL)
	}
	settle(t, w.win)
	if w.err != nil || w.web.page == nil {
		t.Fatalf("navigating to issues.html failed: err=%v", w.err)
	}
	if w.title() != "Issues · godeep" {
		t.Fatalf("after clicking link, title = %q, want %q", w.title(), "Issues · godeep")
	}

	// 3. Back history navigates back to repo.html, then submit form -> search.html?q=blink.
	w.goBack(-1)
	settle(t, w.win)
	if w.title() != "darianmavgo/godeep · GitHub" {
		t.Fatalf("after goBack, title = %q", w.title())
	}
	w.EnsureWebLayout(1024, 680)
	qNode = w.web.page.Doc.ByID("q")
	w.setWebFocused(qNode)
	w.TypeWebText("blink")
	form := w.web.page.Doc.ByID("repo-search")
	dest := w.SubmitWebForm(form, nil)
	if !strings.Contains(dest, "search.html?q=blink") {
		t.Fatalf("form submission URL = %q, want search.html?q=blink", dest)
	}
}

func TestWebViewShortcutsAndDevTools(t *testing.T) {
	w := open(t, HomeURL)
	win := w.win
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
		win.Frame(gtx)
		router.Frame(&ops)
	}

	// Initial frames establish event areas.
	runFrame()
	runFrame()

	// Cmd+Shift+I toggles DevTools drawer.
	router.Queue(key.Event{Name: "I", Modifiers: key.ModShortcut | key.ModShift, State: key.Press})
	runFrame()
	if !win.tab().devtools.open {
		t.Fatalf("expected Cmd+Shift+I to open DevTools drawer")
	}

	// Evaluate a JS expression via DevTools console and render both Console and Network tabs.
	val, err := win.tab().web.page.EvalConsole("21 * 2")
	if err != nil || val != "42" {
		t.Fatalf("EvalConsole(21*2) = %q, %v", val, err)
	}
	runFrame()
	win.tab().devtools.tab = devTabNetwork
	runFrame()
	shot(t, win, "devtools", size)

	// Cmd+T opens a new tab on godeep://home.
	router.Queue(key.Event{Name: "T", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	settle(t, win)
	if win.Tabs() != 2 {
		t.Fatalf("after Cmd+T, Tabs() = %d, want 2", win.Tabs())
	}
	if win.tab().bar.Text() != HomeURL {
		t.Fatalf("new tab URL bar = %q, want %q", win.tab().bar.Text(), HomeURL)
	}

	// Cmd+W closes the new tab.
	router.Queue(key.Event{Name: "W", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	if win.Tabs() != 1 {
		t.Fatalf("after Cmd+W, Tabs() = %d, want 1", win.Tabs())
	}
}

func TestWebViewHoverOutlineTickAndFormPost(t *testing.T) {
	var gotBody, gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>Interact Test</title><style>
				body { margin: 0; font-family: sans-serif; background: #181a1f; color: #eef1f6; }
				a, input, button { display: block; width: 220px; height: 32px; margin: 6px; }
			</style></head><body>
				<h1 id="h1">Main Heading</h1>
				<a id="next" href="/page2">Page Two</a>
				<form id="post-form" method="POST" action="/submit">
					<input id="field" name="msg" type="text">
					<button id="send" type="submit">Send</button>
				</form>
				<div id="timer-out">waiting</div>
				<script>
					setTimeout(function() {
						document.getElementById("timer-out").textContent = "tick-fired";
					}, 10);
				</script>
			</body></html>`)
		case "/submit":
			gotCT = r.Header.Get("Content-Type")
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Posted</title><h1>OK</h1><p>`+gotBody+`</p>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	w := open(t, srv.URL+"/")
	if w.err != nil || w.web.page == nil {
		t.Fatalf("load %s failed: err=%v page=%v", srv.URL, w.err, w.web.page)
	}
	w.PaintWebViewport(image.Pt(900, 600), 1)

	// 1. HoverInfo routing: link -> pointer + resolved href, input -> text.
	linkBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("next"))
	if linkBox == nil {
		t.Fatalf("missing #next box")
	}
	lx, ly := boxCenter(linkBox)
	w.updateWebHover(lx, ly)
	if !w.web.hoverPtr || w.hover != srv.URL+"/page2" {
		t.Errorf("hover #next: ptr=%v hover=%q, want true %q", w.web.hoverPtr, w.hover, srv.URL+"/page2")
	}
	fieldBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("field"))
	if fieldBox == nil {
		t.Fatalf("missing #field box")
	}
	fx, fy := boxCenter(fieldBox)
	w.updateWebHover(fx, fy)
	if !w.web.hoverText {
		t.Errorf("hover #field: hoverText=%v, want true", w.web.hoverText)
	}

	// 2. Sidebar outline via Page.Outline.
	heads, links := w.webSideItems()
	if len(heads) != 1 || heads[0].label != "Main Heading" {
		t.Errorf("outline heads = %+v", heads)
	}
	if len(links) != 1 || links[0].label != "Page Two" {
		t.Errorf("outline links = %+v", links)
	}

	// 3. Page.Tick runs live setTimeout during Gio Frame.
	time.Sleep(30 * time.Millisecond)
	shot(t, w.win, "tick", image.Pt(900, 600))
	if got := w.web.page.Doc.ByID("timer-out").TextContent(); got != "tick-fired" {
		t.Errorf("after Tick in Frame, #timer-out = %q, want %q", got, "tick-fired")
	}

	// 4. Click input, type via Page.KeyInput, click submit -> content.LoadFormPost.
	w.ClickWeb(fx, fy, 0)
	w.TypeWebText("hello")
	sendBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("send"))
	if sendBox == nil {
		t.Fatalf("missing #send box")
	}
	sx, sy := boxCenter(sendBox)
	postURL := w.ClickWeb(sx, sy, 0)
	if postURL != srv.URL+"/submit" {
		t.Fatalf("ClickWeb(#send) = %q, want %q", postURL, srv.URL+"/submit")
	}
	settle(t, w.win)
	if w.err != nil || w.web.page == nil {
		t.Fatalf("POST load failed: err=%v", w.err)
	}
	if w.title() != "Posted" {
		t.Errorf("after POST, title = %q, want %q", w.title(), "Posted")
	}
	if gotBody != "msg=hello" || gotCT != "application/x-www-form-urlencoded" {
		t.Errorf("POST body=%q ct=%q, want msg=hello application/x-www-form-urlencoded", gotBody, gotCT)
	}
}

func TestFindInPageAndHoverCleanup(t *testing.T) {
	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "find.html")
	html := `<!doctype html><html><body style="margin:0">
		<a id="lnk" href="https://example.com" style="display:block;width:160px;height:24px">GoFar link</a>
		<p>First GoFar match on top.</p>
		<div style="height:1200px"></div>
		<p>Second gofar match far below.</p>
	</body></html>`
	if err := os.WriteFile(htmlPath, []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	w := open(t, htmlPath)
	if w.err != nil || w.web.page == nil {
		t.Fatalf("load %s failed: err=%v page=%v", htmlPath, w.err, w.web.page)
	}

	// Layout and verify hover + clearWebHover.
	w.EnsureWebLayout(800, 400)
	lnkBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("lnk"))
	if lnkBox == nil {
		t.Fatal("missing #lnk box")
	}
	lx, ly := boxCenter(lnkBox)
	w.updateWebHover(lx, ly)
	if !w.web.hoverPtr || w.hover != "https://example.com" {
		t.Fatalf("hover #lnk: ptr=%v hover=%q", w.web.hoverPtr, w.hover)
	}
	w.clearWebHover()
	if w.web.hoverPtr || w.hover != "" {
		t.Fatalf("clearWebHover did not clear hover state: ptr=%v hover=%q", w.web.hoverPtr, w.hover)
	}

	// FindInWeb (case-insensitive) should match 3 occurrences of "gofar".
	n := w.FindInWeb("gofar")
	if n != 3 {
		t.Fatalf("FindInWeb(\"gofar\") = %d, want 3", n)
	}
	if !w.find.open || w.find.cur != 0 {
		t.Fatalf("find state: open=%v cur=%d, want true 0", w.find.open, w.find.cur)
	}

	// Step to the 3rd match (far below y=1200) -> should scroll the viewport down.
	w.FindStep(1)
	w.FindStep(1)
	if w.find.cur != 2 {
		t.Fatalf("after 2 steps, cur=%d, want 2", w.find.cur)
	}
	if w.web.scrollY <= 500 {
		t.Errorf("expected scrollY > 500 for match below 1200px spacer, got %.1f", w.web.scrollY)
	}

	// Render a Gio frame with Find bar open and highlights painted.
	shot(t, w.win, "find-open", image.Pt(900, 500))

	// Step backwards wraps cleanly; CloseFind resets state.
	w.FindStep(-1)
	if w.find.cur != 1 {
		t.Errorf("after FindStep(-1), cur=%d, want 1", w.find.cur)
	}
	w.CloseFind()
	if w.find.open || len(w.find.matches) != 0 {
		t.Errorf("CloseFind did not reset state: open=%v matches=%d", w.find.open, len(w.find.matches))
	}
}

func TestNormalizeAddressBarTarget(t *testing.T) {
	existing := map[string]bool{
		"notes.txt": true,
		"local.md":  true,
	}
	exists := func(p string) bool { return existing[p] }

	cases := []struct {
		in   string
		want string
	}{
		{"", HomeURL},
		{"   ", HomeURL},
		{"godeep://home", "godeep://home"},
		{"https://example.com/a", "https://example.com/a"},
		{"http://example.com", "http://example.com"},
		{"file:///tmp/index.html", "file:///tmp/index.html"},
		{"godeep.db", "godeep.db"},
		{"sample.db/telemetry/-temperature[0:50]", "sample.db/telemetry/-temperature[0:50]"},
		{"/tmp/index.html", "/tmp/index.html"},
		{"./page.html", "./page.html"},
		{"../page.html", "../page.html"},
		{`C:\Users\dev\index.html`, `C:\Users\dev\index.html`},
		{"ram:notes.md", "ram:notes.md"},
		{"notes.txt", "notes.txt"},
		{"localhost", "http://localhost"},
		{"localhost:8080", "http://localhost:8080"},
		{"localhost:3000/api", "http://localhost:3000/api"},
		{"127.0.0.1:8080/health", "http://127.0.0.1:8080/health"},
		{"github.com", "https://github.com"},
		{"go.dev/doc", "https://go.dev/doc"},
		{"news.ycombinator.com", "https://news.ycombinator.com"},
		{"192.168.1.1", "https://192.168.1.1"},
		{"weather", "https://duckduckgo.com/?q=weather"},
		{"golang slices", "https://duckduckgo.com/?q=golang+slices"},
		{"go 1.27 release notes", "https://duckduckgo.com/?q=go+1.27+release+notes"},
		{"3.14", "https://duckduckgo.com/?q=3.14"},
	}

	for _, tc := range cases {
		if got := normalizeAddressBarTarget(tc.in, exists); got != tc.want {
			t.Errorf("normalizeAddressBarTarget(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWebViewPageZoom(t *testing.T) {
	w := open(t, HomeURL)
	win := w.win
	var (
		router input.Router
		ops    op.Ops
	)
	size := image.Pt(1100, 760)
	now := time.Now()
	runFrame := func(pxPerDp float32) {
		now = now.Add(16 * time.Millisecond)
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: pxPerDp, PxPerSp: pxPerDp},
			Constraints: layout.Exact(size),
		}
		win.Frame(gtx)
		router.Frame(&ops)
	}

	// Establish initial 100% layout at 2x Retina scale.
	runFrame(2)
	runFrame(2)
	if w.ZoomPercent() != 100 {
		t.Fatalf("initial ZoomPercent = %d, want 100", w.ZoomPercent())
	}
	baseViewW := w.web.viewW
	if baseViewW <= 0 {
		t.Fatalf("expected positive baseViewW, got %.1f", baseViewW)
	}

	// Cmd+= zooms in (100% -> 110%), shrinking CSS viewport width cleanly.
	router.Queue(key.Event{Name: "=", Modifiers: key.ModShortcut, State: key.Press})
	runFrame(2)
	if w.ZoomPercent() != 110 {
		t.Fatalf("after Cmd+=, ZoomPercent = %d, want 110", w.ZoomPercent())
	}
	if w.web.viewW >= baseViewW {
		t.Errorf("expected narrower CSS viewW when zoomed in: got %.1f vs base %.1f", w.web.viewW, baseViewW)
	}

	// Cmd++ (Shift+=) zooms in again (110% -> 125%).
	router.Queue(key.Event{Name: "+", Modifiers: key.ModShortcut | key.ModShift, State: key.Press})
	runFrame(2)
	if w.ZoomPercent() != 125 {
		t.Fatalf("after Cmd++, ZoomPercent = %d, want 125", w.ZoomPercent())
	}
	// Render a full frame with zoom badge visible in the toolbar.
	shot(t, win, "zoom-125", size)

	// Cmd+- zooms back out (125% -> 110%).
	router.Queue(key.Event{Name: "-", Modifiers: key.ModShortcut, State: key.Press})
	runFrame(2)
	if w.ZoomPercent() != 110 {
		t.Fatalf("after Cmd+-, ZoomPercent = %d, want 110", w.ZoomPercent())
	}

	// Cmd+0 resets to 100%.
	router.Queue(key.Event{Name: "0", Modifiers: key.ModShortcut, State: key.Press})
	runFrame(2)
	if w.ZoomPercent() != 100 {
		t.Fatalf("after Cmd+0, ZoomPercent = %d, want 100", w.ZoomPercent())
	}

	// Verify clamping at 50% and 200%.
	for range 20 {
		w.ZoomIn()
	}
	if w.ZoomPercent() != 200 {
		t.Fatalf("max ZoomPercent = %d, want 200", w.ZoomPercent())
	}
	for range 20 {
		w.ZoomOut()
	}
	if w.ZoomPercent() != 50 {
		t.Fatalf("min ZoomPercent = %d, want 50", w.ZoomPercent())
	}
	w.ResetZoom()
	if w.ZoomPercent() != 100 {
		t.Fatalf("ResetZoom() = %d, want 100", w.ZoomPercent())
	}
}

func TestWebViewKeyboardNavigationAndSmoothScroll(t *testing.T) {
	dir := t.TempDir()
	page1 := filepath.Join(dir, "long1.html")
	page2 := filepath.Join(dir, "long2.html")
	longHTML := func(title string) string {
		return `<!doctype html><html><head><title>` + title + `</title></head><body style="margin:0;background:#181a1f;color:#eef1f6">
			<h1>` + title + `</h1>
			<div style="height:2400px">Tall scrollable body</div>
			<p id="bottom">Bottom</p>
		</body></html>`
	}
	if err := os.WriteFile(page1, []byte(longHTML("Long One")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page2, []byte(longHTML("Long Two")), 0o644); err != nil {
		t.Fatal(err)
	}

	w := open(t, page1)
	win := w.win
	var (
		router input.Router
		ops    op.Ops
	)
	size := image.Pt(1000, 640)
	now := time.Now()
	runFrame := func() {
		now = now.Add(16 * time.Millisecond)
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
		}
		win.Frame(gtx)
		router.Frame(&ops)
	}
	settleScroll := func() {
		for range 40 {
			runFrame()
		}
	}

	runFrame()
	runFrame()
	if w.web.scrollMx < 1000 {
		t.Fatalf("expected tall scrollable page, scrollMx=%.1f", w.web.scrollMx)
	}

	// Space scrolls down smoothly.
	router.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	runFrame()
	if w.web.scrollY <= 0 {
		t.Fatalf("expected Space to begin scrolling immediately, scrollY=%.1f", w.web.scrollY)
	}
	settleScroll()
	afterSpace := w.web.scrollY
	if afterSpace < 300 {
		t.Fatalf("after Space settle, scrollY=%.1f, want >= 300", afterSpace)
	}

	// Shift+Space scrolls back up smoothly.
	router.Queue(key.Event{Name: key.NameSpace, Modifiers: key.ModShift, State: key.Press})
	settleScroll()
	if w.web.scrollY >= afterSpace-200 {
		t.Fatalf("after Shift+Space, scrollY=%.1f, want significantly less than %.1f", w.web.scrollY, afterSpace)
	}

	// End jumps to bottom.
	router.Queue(key.Event{Name: key.NameEnd, State: key.Press})
	settleScroll()
	if w.web.scrollY < w.web.scrollMx-2 {
		t.Fatalf("after End, scrollY=%.1f, want near scrollMx=%.1f", w.web.scrollY, w.web.scrollMx)
	}

	// Home jumps to top.
	router.Queue(key.Event{Name: key.NameHome, State: key.Press})
	settleScroll()
	if w.web.scrollY > 1 {
		t.Fatalf("after Home, scrollY=%.1f, want ~0", w.web.scrollY)
	}

	// Cmd+Down jumps to bottom, Cmd+Up jumps to top.
	router.Queue(key.Event{Name: key.NameDownArrow, Modifiers: key.ModShortcut, State: key.Press})
	settleScroll()
	if w.web.scrollY < w.web.scrollMx-2 {
		t.Fatalf("after Cmd+Down, scrollY=%.1f, want near scrollMx=%.1f", w.web.scrollY, w.web.scrollMx)
	}
	router.Queue(key.Event{Name: key.NameUpArrow, Modifiers: key.ModShortcut, State: key.Press})
	settleScroll()
	if w.web.scrollY > 1 {
		t.Fatalf("after Cmd+Up, scrollY=%.1f, want ~0", w.web.scrollY)
	}

	// Navigate to page2, then verify Cmd+[ (Back), Cmd+] (Forward), and Cmd+R (Reload).
	w.navigate(page2, true)
	settle(t, win)
	runFrame()
	if w.title() != "Long Two" {
		t.Fatalf("expected Long Two, got %q", w.title())
	}
	router.Queue(key.Event{Name: "[", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	settle(t, win)
	if w.title() != "Long One" {
		t.Fatalf("after Cmd+[, title = %q, want Long One", w.title())
	}
	router.Queue(key.Event{Name: "]", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	settle(t, win)
	if w.title() != "Long Two" {
		t.Fatalf("after Cmd+], title = %q, want Long Two", w.title())
	}
	prevSeq := w.seq
	router.Queue(key.Event{Name: "R", Modifiers: key.ModShortcut, State: key.Press})
	runFrame()
	settle(t, win)
	if w.seq <= prevSeq {
		t.Fatalf("expected Cmd+R to reload (seq %d -> %d)", prevSeq, w.seq)
	}

	// Wheel scroll (large delta) smoothly scrolls; small trackpad delta tracks 1:1.
	runFrame()
	w.scrollWebBy(-w.web.scrollY)
	runFrame()
	router.Queue(pointer.Event{
		Kind:     pointer.Scroll,
		Position: layout.FPt(image.Pt(500, 300)),
		Scroll:   layout.FPt(image.Pt(0, 12)),
	})
	runFrame()
	if w.web.scrollY < 10 || w.web.scrollY > 14 {
		t.Fatalf("fine trackpad scrollY = %.1f, want ~12", w.web.scrollY)
	}
}

func TestWebViewHoverURLPill(t *testing.T) {
	if got := hoverPreviewText("https://example.com/docs"); got != "https://example.com/docs" {
		t.Errorf("hoverPreviewText(regular) = %q", got)
	}
	ytURL := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	if got := hoverPreviewText(ytURL); !strings.Contains(got, "[Hardware Video]") || !strings.Contains(got, ytURL) {
		t.Errorf("hoverPreviewText(youtube) = %q, want [Hardware Video] and URL", got)
	}

	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "hover.html")
	html := `<!doctype html><html><body style="margin:0;background:#101216;color:#eef1f6">
		<a id="reg" href="https://pkg.go.dev/net/http" style="display:block;width:240px;height:30px">Go HTTP</a>
		<a id="yt" href="https://www.youtube.com/watch?v=dQw4w9WgXcQ" style="display:block;width:240px;height:30px">Watch Video</a>
	</body></html>`
	if err := os.WriteFile(htmlPath, []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	w := open(t, htmlPath)
	if w.err != nil || w.web.page == nil {
		t.Fatalf("load hover.html failed: err=%v", w.err)
	}

	size := image.Pt(1000, 640)
	baseImg := shot(t, w.win, "hover-none", size)

	// Hover regular link -> floating bottom-left URL preview pill renders.
	regBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("reg"))
	if regBox == nil {
		t.Fatal("missing #reg box")
	}
	rx, ry := boxCenter(regBox)
	w.updateWebHover(rx, ry)
	if w.hover != "https://pkg.go.dev/net/http" {
		t.Fatalf("hover #reg = %q", w.hover)
	}
	regImg := shot(t, w.win, "hover-reg", size)

	// Hover YouTube video link -> floating bottom-left pill renders with accent border & [Hardware Video].
	ytBox := findBoxForNode(w.web.box, w.web.page.Doc.ByID("yt"))
	if ytBox == nil {
		t.Fatal("missing #yt box")
	}
	yx, yy := boxCenter(ytBox)
	w.updateWebHover(yx, yy)
	if w.hover != ytURL {
		t.Fatalf("hover #yt = %q, want %q", w.hover, ytURL)
	}
	ytImg := shot(t, w.win, "hover-yt", size)

	// Verify the bottom-left area of the web viewport actually changed when hovering.
	// Note: sidebar is 255dp on left, statusBar is 22dp on bottom.
	diffCount := func(a, b *image.RGBA) int {
		diffs := 0
		for y := size.Y - 64; y < size.Y-24; y++ {
			for x := 260; x < 620; x++ {
				if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
					diffs++
				}
			}
		}
		return diffs
	}
	if d := diffCount(baseImg, regImg); d < 50 {
		t.Errorf("expected floating hover pill pixels for regular link, got only %d changed pixels", d)
	}
	if d := diffCount(baseImg, ytImg); d < 50 {
		t.Errorf("expected floating hover pill pixels for YouTube link, got only %d changed pixels", d)
	}
	if d := diffCount(regImg, ytImg); d < 20 {
		t.Errorf("expected YouTube [Hardware Video] pill to differ visually from regular pill, got only %d changed pixels", d)
	}
}

func TestWebViewLoginFormFlowAndCookiePersistence(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "_gh_sess", Value: "init-1", Path: "/", HttpOnly: true})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>Sign in</title><style>
				body { margin: 0; background: #0d1117; color: #f0f6fc; font-family: sans-serif; }
				input, button { display: block; width: 260px; height: 34px; margin: 8px 0; }
			</style></head><body>
				<form id="gh-form" method="post" action="/unused">
					<input type="hidden" name="authenticity_token" value="tok-xyz">
					<input id="login_field" name="login" type="text">
					<input id="password" name="password" type="password">
					<input id="sign_in" type="submit" formaction="/session" formmethod="post" name="commit" value="Sign in">
				</form>
				<input form="gh-form" type="hidden" name="ext" value="yes">
			</body></html>`)
		case "/session":
			if r.Header.Get("Origin") != srv.URL || r.Header.Get("Referer") != srv.URL+"/login" || r.Header.Get("Sec-Fetch-Site") != "same-origin" {
				http.Error(w, "422 CSRF header mismatch", http.StatusUnprocessableEntity)
				return
			}
			c, err := r.Cookie("_gh_sess")
			if err != nil || c.Value != "init-1" {
				http.Error(w, "422 missing session cookie", http.StatusUnprocessableEntity)
				return
			}
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.Form.Get("authenticity_token") != "tok-xyz" || r.Form.Get("login") != "octocat" || r.Form.Get("password") != "secret99" || r.Form.Get("ext") != "yes" {
				http.Error(w, "422 bad form data", http.StatusUnprocessableEntity)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "user_session", Value: "persisted-gh-token", Path: "/", HttpOnly: true, MaxAge: 3600})
			http.Redirect(w, r, "/dashboard", http.StatusFound)
		case "/dashboard":
			c, err := r.Cookie("user_session")
			if err != nil || c.Value != "persisted-gh-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>GitHub Dashboard</title><h1>Welcome octocat</h1>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	vol := memfs.New("GODEEPDATA")
	st := settings.Open(vol)
	opt := localOptions(nil)
	opt.Store = st

	win := New(theme(), opt, srv.URL+"/login")
	defer win.Closed()
	waitLoaded := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var ops op.Ops
			win.Frame(layout.Context{
				Ops:         &ops,
				Now:         time.Now(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(1024, 720)),
			})
			if !win.Loading() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for page load")
	}
	waitLoaded()

	tab := win.tab()
	if tab.err != nil || tab.web.page == nil {
		t.Fatalf("load /login failed: err=%v", tab.err)
	}
	tab.EnsureWebLayout(1024, 720)

	// Click #login_field, type username, press Tab -> #password, type password.
	loginNode := tab.web.page.Doc.ByID("login_field")
	passNode := tab.web.page.Doc.ByID("password")
	loginBox := findBoxForNode(tab.web.box, loginNode)
	if loginBox == nil {
		t.Fatal("missing #login_field layout box")
	}
	lx, ly := boxCenter(loginBox)
	tab.ClickWeb(lx, ly, 0)
	if tab.web.focused != loginNode {
		t.Fatalf("focused = %v, want #login_field", tab.web.focused)
	}
	tab.TypeWebText("octocat")
	tab.webKeyInput(content.KeyInputEvent{Key: "Tab"})
	if tab.web.focused != passNode {
		t.Fatalf("after Tab focused = %v, want #password", tab.web.focused)
	}
	tab.TypeWebText("secret99")

	// Verify password input is masked with bullet runes in layout.
	tab.EnsureWebLayout(1024, 720)
	passBox := findBoxForNode(tab.web.box, passNode)
	if passBox == nil {
		t.Fatal("missing #password layout box")
	}
	var masked string
	for _, ln := range passBox.Lines {
		for _, r := range ln.Runs {
			masked += r.Text
		}
	}
	if masked != "••••••••" {
		t.Fatalf("password display text = %q, want 8 bullets", masked)
	}

	// Submit via SubmitWebForm with submitter (tests formaction/formmethod/form="id"/Origin/Referer).
	form := tab.web.page.Doc.ByID("gh-form")
	btn := tab.web.page.Doc.ByID("sign_in")
	dest := tab.SubmitWebForm(form, btn)
	if dest != srv.URL+"/session" {
		t.Fatalf("SubmitWebForm dest = %q, want %q", dest, srv.URL+"/session")
	}
	waitLoaded()
	if tab.err != nil || tab.web.page == nil {
		t.Fatalf("post-login load error: %v", tab.err)
	}
	if tab.web.page.Title != "GitHub Dashboard" || tab.web.page.URL != srv.URL+"/dashboard" {
		t.Fatalf("unexpected post-login page: url=%q title=%q", tab.web.page.URL, tab.web.page.Title)
	}

	// Verify persistent login cookie survived in godeep.db across a fresh CookieJar reopen.
	jar2, err := cookies.OpenCookieJarStore(context.Background(), st)
	if err != nil {
		t.Fatalf("OpenCookieJarStore: %v", err)
	}
	u, _ := url.Parse(srv.URL + "/dashboard")
	found := false
	for _, c := range jar2.Cookies(u) {
		if c.Name == "user_session" && c.Value == "persisted-gh-token" {
			found = true
		}
	}
	if !found {
		t.Fatalf("persisted user_session cookie not found in godeep.db after reopen: %+v", jar2.Cookies(u))
	}
}
