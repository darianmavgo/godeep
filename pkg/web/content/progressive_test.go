package content

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// All servers here are real HTTP servers on 127.0.0.1:0; nothing is faked.

var magenta = color.NRGBA{R: 0xff, G: 0x00, B: 0xcc, A: 0xff}

func solidPNG(t *testing.T, c color.NRGBA, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func renderPage(p *Page) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, 320, 240))
	p.RenderViewport(dst, 1, nil)
	return dst
}

// signal returns an OnUpdate func and the channel it pokes.
func signal() (func(), chan struct{}) {
	ch := make(chan struct{}, 1)
	return func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}, ch
}

// waitImages waits for OnUpdate until the async stream has finished.
func waitImages(t *testing.T, p *Page, updates chan struct{}) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if _, _, finished := p.AsyncImageProgress(); finished {
			return
		}
		select {
		case <-updates:
		case <-deadline:
			done, total, _ := p.AsyncImageProgress()
			t.Fatalf("async images did not finish: %d/%d", done, total)
		}
	}
}

func TestAsyncImagesFirstPaintThenStream(t *testing.T) {
	pngBytes := solidPNG(t, magenta, 40, 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.png", "/bg.png":
			select {
			case <-time.After(800 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	html := `<!doctype html><html><head><style>
		body { margin: 0; background: #000; color: #fff; }
		img { display: block; width: 40px; height: 40px; }
		#bg { width: 40px; height: 40px; background-image: url(/bg.png); }
	</style></head><body><p>hello text</p><img src="/slow.png"><div id="bg"></div></body></html>`

	onUpdate, updates := signal()
	start := time.Now()
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{
		ViewportWidth: 320, ViewportHeight: 240, NoJS: true,
		AsyncImages: true, OnUpdate: onUpdate,
	})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if took > 300*time.Millisecond {
		t.Fatalf("first paint took %v with an 800ms image; want < 300ms", took)
	}
	if done, total, finished := p.AsyncImageProgress(); total != 2 || done != 0 || finished {
		t.Fatalf("progress after first paint = %d/%d finished=%v, want 0/2 streaming", done, total, finished)
	}
	if hasExact(renderPage(p), magenta) {
		t.Fatal("image painted before it was downloaded")
	}

	waitImages(t, p, updates)
	if done, total, _ := p.AsyncImageProgress(); done != 2 || total != 2 {
		t.Fatalf("progress = %d/%d, want 2/2", done, total)
	}
	if !p.ConsumeDOMChanged() {
		t.Fatal("ConsumeDOMChanged did not report the streamed images")
	}
	img := renderPage(p)
	if !hasExact(img, magenta) {
		t.Fatal("streamed image missing from the rendered viewport")
	}
	// Both the <img> and the background-image are painted: two 40x40 blocks.
	n := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.NRGBAAt(x, y) == magenta {
				n++
			}
		}
	}
	if n < 2*40*40*9/10 {
		t.Fatalf("magenta pixels = %d, want about %d (img + background)", n, 2*40*40)
	}
}

func TestParallelStylesheetsKeepCascadeOrder(t *testing.T) {
	var inflight, maxInflight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inflight.Add(1)
		defer inflight.Add(-1)
		for {
			m := maxInflight.Load()
			if cur <= m || maxInflight.CompareAndSwap(m, cur) {
				break
			}
		}
		w.Header().Set("Content-Type", "text/css")
		switch r.URL.Path {
		case "/a.css": // first in the document, slowest to arrive
			time.Sleep(400 * time.Millisecond)
			w.Write([]byte(`#box { background: #ff0000; }`))
		case "/b.css":
			time.Sleep(150 * time.Millisecond)
			w.Write([]byte(`#box { background: #00ff00; }`))
		case "/c.css":
			time.Sleep(250 * time.Millisecond)
			w.Write([]byte(`#box { border: 0; }`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	html := `<!doctype html><html><head>
		<link rel="stylesheet" href="/a.css">
		<link rel="stylesheet" href="/b.css">
		<link rel="stylesheet" href="/c.css">
		<style>body { margin: 0; background: #000; } #box { width: 60px; height: 60px; }</style>
	</head><body><div id="box"></div></body></html>`
	start := time.Now()
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{ViewportWidth: 320, NoJS: true})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if len(p.Warnings) > 0 {
		t.Fatalf("warnings: %v", p.Warnings)
	}
	if got := maxInflight.Load(); got < 2 {
		t.Fatalf("stylesheets fetched one at a time (max in flight %d)", got)
	}
	if took >= 800*time.Millisecond { // sequential would be 800ms
		t.Fatalf("stylesheets took %v; want parallel (< 800ms)", took)
	}
	img := renderPage(p)
	if !hasExact(img, color.NRGBA{0, 0xff, 0, 0xff}) {
		t.Fatal("b.css should win the cascade over a.css (document order)")
	}
	if hasExact(img, color.NRGBA{0xff, 0, 0, 0xff}) {
		t.Fatal("a.css won the cascade although it comes first")
	}
}

func TestParallelScriptsRunInDocumentOrder(t *testing.T) {
	// a.js is answered only after b.js, so b.js must be asked for while a.js is
	// still being fetched. Fetched one at a time, a.js never gets its answer.
	bSent := make(chan struct{})
	var aGaveUp atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		switch r.URL.Path {
		case "/a.js":
			select {
			case <-bSent:
			case <-r.Context().Done(): // the page's script timeout
				aGaveUp.Store(true)
				return
			}
			w.Write([]byte(`window.order = (window.order || "") + "a";`))
		case "/b.js":
			w.Write([]byte(`window.order = (window.order || "") + "b";`))
			w.(http.Flusher).Flush()
			close(bSent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	html := `<!doctype html><html><body>
		<script src="/a.js"></script>
		<script>window.order = (window.order || "") + "i";</script>
		<script src="/b.js"></script>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{ViewportWidth: 320})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if aGaveUp.Load() {
		t.Fatal("scripts fetched one at a time: b.js was not asked for while a.js was in flight")
	}
	got, err := p.EvalConsole("window.order")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "aib") {
		t.Fatalf("window.order = %s, want aib (document order)", got)
	}
}

func TestCloseCancelsAsyncImages(t *testing.T) {
	cancelled := make(chan struct{}, 4)
	started := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			cancelled <- struct{}{}
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	html := `<!doctype html><html><body><img src="/hang.png" style="width:20px;height:20px"></body></html>`
	var updates atomic.Int32
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{
		ViewportWidth: 320, NoJS: true, AsyncImages: true,
		OnUpdate: func() { updates.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("image request never reached the server")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel the in-flight image request")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, _, finished := p.AsyncImageProgress(); finished {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("async image workers did not stop after Close")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if done, _, _ := p.AsyncImageProgress(); done != 0 {
		t.Fatalf("cancelled image counted as done (%d)", done)
	}
	if p.ApplyAsyncImages() {
		t.Fatal("a cancelled image was attached")
	}
	before := updates.Load()
	time.Sleep(150 * time.Millisecond)
	if updates.Load() != before {
		t.Fatal("OnUpdate kept firing after Close")
	}
}

func TestSkipNonScreenStylesheets(t *testing.T) {
	cases := []struct {
		media string
		skip  bool
	}{
		{"", false},
		{"all", false},
		{"screen", false},
		{"screen, print", false},
		{"not print", false},
		{"(max-width: 768px)", false},
		{"only screen and (color)", false},
		{"print", true},
		{"PRINT", true},
		{"only print", true},
		{"print and (min-width: 6in)", true},
		{"speech", true},
		{"aural", true},
		{"print, speech", true},
		{"print and (color), only aural", true},
	}
	for _, tc := range cases {
		if got := isNonScreenMedia(tc.media); got != tc.skip {
			t.Errorf("isNonScreenMedia(%q) = %v, want %v", tc.media, got, tc.skip)
		}
	}

	var printHits, speechHits, screenHits, mixedHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		switch r.URL.Path {
		case "/print.css":
			printHits.Add(1)
			w.Write([]byte(`#box { background: #ff0000; }`))
		case "/speech.css":
			speechHits.Add(1)
			w.Write([]byte(`#box { background: #ff0000; }`))
		case "/screen.css":
			screenHits.Add(1)
			w.Write([]byte(`#box { width: 50px; height: 50px; background: #00ff00; }`))
		case "/mixed.css":
			mixedHits.Add(1)
			w.Write([]byte(`body { margin: 0; background: #000; }`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	html := `<!doctype html><html><head>
		<link rel="stylesheet" href="/print.css" media="print">
		<link rel="stylesheet" href="/speech.css" media="only speech">
		<link rel="stylesheet" href="/screen.css" media="screen">
		<link rel="stylesheet" href="/mixed.css" media="screen, print">
		<style media="print">#box { background: #ff0000 !important; }</style>
	</head><body><div id="box"></div></body></html>`

	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{ViewportWidth: 320, NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if printHits.Load() != 0 {
		t.Fatalf("print.css was fetched %d times; want 0", printHits.Load())
	}
	if speechHits.Load() != 0 {
		t.Fatalf("speech.css was fetched %d times; want 0", speechHits.Load())
	}
	if screenHits.Load() != 1 || mixedHits.Load() != 1 {
		t.Fatalf("screen=%d mixed=%d hits; want 1 each", screenHits.Load(), mixedHits.Load())
	}
	img := renderPage(p)
	if !hasExact(img, color.NRGBA{0, 0xff, 0, 0xff}) {
		t.Fatal("screen.css style not applied")
	}
}

func TestDecodedImageLRUCacheHitAndEviction(t *testing.T) {
	pngBytes := solidPNG(t, magenta, 32, 32)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/logo.png" {
			hits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	html := `<!doctype html><html><body style="margin:0;background:#000"><img src="/logo.png" style="width:32px;height:32px"></body></html>`
	p1, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/page1", html, Options{ViewportWidth: 320, NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p1.Close()

	p2, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/page2", html, Options{ViewportWidth: 320, NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Close()

	if got := hits.Load(); got != 1 {
		t.Fatalf("/logo.png fetched %d times across two pages; want 1 (decoded image LRU cache hit)", got)
	}
	if !hasExact(renderPage(p2), magenta) {
		t.Fatal("cached image not painted on second page")
	}

	// Verify LRU entry-count and byte-budget eviction directly.
	small := newDecodedImageCache(2, 4*10*10*2) // max 2 entries, max 800 bytes (2x 10x10 NRGBA)
	imgA := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	imgB := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	imgC := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	small.put("http://ex/a.png", imgA)
	small.put("http://ex/b.png", imgB)
	if _, ok := small.get("http://ex/a.png"); !ok { // promote a.png
		t.Fatal("a.png missing before eviction")
	}
	small.put("http://ex/c.png", imgC) // should evict b.png (LRU)
	if _, ok := small.get("http://ex/b.png"); ok {
		t.Fatal("b.png should have been evicted as LRU")
	}
	if _, ok := small.get("http://ex/a.png"); !ok {
		t.Fatal("a.png should remain in cache")
	}
	if _, ok := small.get("http://ex/c.png"); !ok {
		t.Fatal("c.png should be in cache")
	}
}

func TestScriptPrefetchOverlapsStylesheetFetch(t *testing.T) {
	var inflight, maxInflight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inflight.Add(1)
		defer inflight.Add(-1)
		for {
			m := maxInflight.Load()
			if cur <= m || maxInflight.CompareAndSwap(m, cur) {
				break
			}
		}
		switch r.URL.Path {
		case "/slow.css":
			time.Sleep(300 * time.Millisecond)
			w.Header().Set("Content-Type", "text/css")
			w.Write([]byte(`body { margin: 0; background: #000; }`))
		case "/slow.js":
			time.Sleep(300 * time.Millisecond)
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`window.ran = "yes";`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	html := `<!doctype html><html><head>
		<link rel="stylesheet" href="/slow.css">
		<script src="/slow.js"></script>
	</head><body><p>overlap</p></body></html>`

	start := time.Now()
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{
		ViewportWidth: 320,
		Settle:        10 * time.Millisecond,
	})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if got := maxInflight.Load(); got < 2 {
		t.Fatalf("CSS and JS did not overlap (max in flight = %d, want >= 2)", got)
	}
	if took >= 580*time.Millisecond {
		t.Fatalf("overlapped CSS+JS load took %v; want < 580ms (sequential would be >= 600ms)", took)
	}
	got, err := p.EvalConsole("window.ran")
	if err != nil || !strings.Contains(got, "yes") {
		t.Fatalf("window.ran = %q, err=%v; want yes", got, err)
	}
}

func TestOnPreviewFiresBeforeJSCompletes(t *testing.T) {
	releaseJS := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.js" {
			select {
			case <-releaseJS:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`document.title = "After JS"; document.getElementById("box").style.backgroundColor = "#00ff00";`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	html := `<!doctype html><html><head>
		<title>Initial Title</title>
		<style>body { margin: 0; background: #000; } #box { width: 60px; height: 60px; background: #ff0000; }</style>
	</head><body><div id="box"></div><script src="/slow.js"></script></body></html>`

	previewCh := make(chan struct {
		img   *image.NRGBA
		title string
	}, 1)

	doneCh := make(chan *Page, 1)
	errCh := make(chan error, 1)
	go func() {
		p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", html, Options{
			ViewportWidth:  320,
			ViewportHeight: 240,
			Settle:         10 * time.Millisecond,
			OnPreview: func(img *image.NRGBA, title string) {
				previewCh <- struct {
					img   *image.NRGBA
					title string
				}{img: img, title: title}
			},
		})
		if err != nil {
			errCh <- err
			return
		}
		doneCh <- p
	}()

	// Preview MUST arrive while /slow.js is still blocked!
	select {
	case pv := <-previewCh:
		if pv.title != "Initial Title" {
			t.Fatalf("preview title = %q, want %q", pv.title, "Initial Title")
		}
		if pv.img == nil || pv.img.Bounds().Dx() != 320 || pv.img.Bounds().Dy() != 240 {
			t.Fatalf("unexpected preview bounds: %v", pv.img)
		}
		if !hasExact(pv.img, color.NRGBA{0xff, 0, 0, 0xff}) {
			t.Fatal("preview image missing styled red box")
		}
		if hasExact(pv.img, color.NRGBA{0, 0xff, 0, 0xff}) {
			t.Fatal("preview image should not have JS-mutated green box yet")
		}
	case err := <-errCh:
		t.Fatalf("LoadHTMLWithOptions failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("OnPreview did not fire before JS completed")
	}

	// Unblock JS and verify the final page has the JS updates.
	close(releaseJS)
	select {
	case err := <-errCh:
		t.Fatalf("LoadHTMLWithOptions failed: %v", err)
	case p := <-doneCh:
		defer p.Close()
		if p.Title != "After JS" {
			t.Fatalf("final title = %q, want %q", p.Title, "After JS")
		}
		if !hasExact(renderPage(p), color.NRGBA{0, 0xff, 0, 0xff}) {
			t.Fatal("final page missing JS-mutated green box")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LoadHTMLWithOptions did not finish after unblocking JS")
	}
}
