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
		w.Header().Set("Content-Type", "text/javascript")
		switch r.URL.Path {
		case "/a.js":
			time.Sleep(400 * time.Millisecond)
			w.Write([]byte(`window.order = (window.order || "") + "a";`))
		case "/b.js":
			time.Sleep(100 * time.Millisecond)
			w.Write([]byte(`window.order = (window.order || "") + "b";`))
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
	got, err := p.EvalConsole("window.order")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "aib") {
		t.Fatalf("window.order = %s, want aib (document order)", got)
	}
	if m := maxInflight.Load(); m < 2 {
		t.Fatalf("scripts fetched one at a time (max in flight %d)", m)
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
