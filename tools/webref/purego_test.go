package webref

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCapturePureGoAndDiffSelf(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen 127.0.0.1:0: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html>
<html>
<head><style>
  body { margin: 0; background: #10141c; color: #e2e8f0; font-size: 16px; }
  .card { width: 320px; padding: 16px; background: #1e293b; }
</style></head>
<body>
  <div id="app"><div class="card"><h1>Hello WebRef</h1></div></div>
</body>
</html>`))
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pure, err := CapturePureGo(ctx, srv.URL, 640, 360, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("CapturePureGo: %v", err)
	}
	if pure.Boxes == nil {
		t.Fatal("CapturePureGo returned nil DOMBox tree")
	}
	if pure.Image == nil || pure.Image.Bounds().Dx() != 640 || pure.Image.Bounds().Dy() != 360 {
		t.Fatalf("unexpected image bounds: %v", pure.Image.Bounds())
	}
	if deltas := DiffBoxes(pure.Boxes, pure.Boxes, 2.0); len(deltas) != 0 {
		t.Fatalf("self DiffBoxes had %d deltas: %+v", len(deltas), deltas)
	}
	rep, _, err := DiffImages(pure.Image, pure.Image, FlattenDOMBoxes(pure.Boxes))
	if err != nil {
		t.Fatalf("self DiffImages: %v", err)
	}
	if rep.ChangedPixels != 0 {
		t.Fatalf("self DiffImages changed %d pixels", rep.ChangedPixels)
	}

	// If real local Chrome is installed, exercise live CDP capture + diff too.
	chromePath, err := FindChrome()
	if err != nil {
		t.Skipf("Chrome not installed (%v); skipping live CDP check", err)
	}
	chrome, err := CaptureChrome(ctx, chromePath, srv.URL, 640, 360, 300*time.Millisecond)
	if err != nil {
		t.Fatalf("CaptureChrome: %v", err)
	}
	if chrome.Boxes == nil || chrome.Image == nil {
		t.Fatalf("CaptureChrome missing boxes or image")
	}
	if len(chrome.Net.Hops) == 0 {
		t.Fatalf("CaptureChrome recorded 0 network hops")
	}
	if _, _, err := DiffImages(chrome.Image, pure.Image, FlattenDOMBoxes(chrome.Boxes)); err != nil {
		t.Fatalf("DiffImages(chrome, pure): %v", err)
	}
}
