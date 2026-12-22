package gofargio

import (
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func TestDefaultFetcherBlocksTrackers(t *testing.T) {
	w := New(material.NewTheme(), Options{}, "")
	defer w.Closed()
	f := w.ensureFetcher()
	if !f.BlockTrackers {
		t.Fatal("default GoFar fetcher must have BlockTrackers enabled")
	}
}

func TestTabShowsPreviewBeforeJSFinishes(t *testing.T) {
	releaseJS := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<!doctype html><html><head>
				<title>Fast Preview</title>
				<style>body { margin: 0; background: #000; } #box { width: 80px; height: 80px; background: #ff0000; }</style>
			</head><body><div id="box"></div><script src="/slow.js"></script></body></html>`))
		case "/slow.js":
			select {
			case <-releaseJS:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`document.title = "After JS"; document.getElementById("box").style.backgroundColor = "#00ff00";`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	win := New(material.NewTheme(), Options{}, srv.URL+"/")
	defer win.Closed()
	tab := win.tab()

	// Wait for the styled HTML+CSS preview to arrive while /slow.js is still blocked.
	deadline := time.After(4 * time.Second)
	for tab.web.previewImg == nil {
		select {
		case <-win.Wake():
			tab.receive()
		case <-deadline:
			t.Fatal("preview did not arrive while JS was still running")
		}
	}

	if !tab.loading {
		t.Fatal("tab should still be loading while JS is blocked")
	}
	if tab.title() != "Fast Preview" {
		t.Fatalf("preview tab title = %q, want %q", tab.title(), "Fast Preview")
	}
	if !hasNRGBAColor(tab.web.previewImg, color.NRGBA{0xff, 0, 0, 0xff}) {
		t.Fatal("preview image missing styled red box")
	}
	if prog, ok := tab.loadProgress(time.Now()); !ok || prog < 0.55 {
		t.Fatalf("loadProgress during preview = (%.2f, %v), want (>= 0.55, true)", prog, ok)
	}

	// Render a frame while the preview is active to verify previewView paints cleanly.
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Now:         time.Now(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
	}
	win.Frame(gtx)

	// Unblock JS and verify the preview clears seamlessly once the full Page arrives.
	close(releaseJS)
	deadline = time.After(5 * time.Second)
	for tab.loading {
		select {
		case <-win.Wake():
			tab.receive()
		case <-deadline:
			t.Fatal("full page did not finish after unblocking JS")
		}
	}

	if tab.web.previewImg != nil {
		t.Fatal("previewImg was not cleared after full page arrived")
	}
	if tab.web.page == nil {
		t.Fatal("full web page is nil after load completed")
	}
	if tab.title() != "After JS" {
		t.Fatalf("final tab title = %q, want %q", tab.title(), "After JS")
	}
}
