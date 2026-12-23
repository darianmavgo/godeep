package gofargio

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/webrtc"
)

func openWithOptions(t *testing.T, opt Options, target string) (*Window, *Tab) {
	t.Helper()
	if opt.Go == nil {
		opt.Go = func(_ string, fn func()) { go fn() }
	}
	win := New(theme(), opt, target)
	tab := win.tabs[win.cur]
	t.Cleanup(tab.close)
	settle(t, win)
	return win, tab
}

func TestClickVideoAndYouTubeCardInvokesOnVideo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="margin:0">
			<video id="v1" src="/clips/intro.mp4" style="display:block;width:240px;height:120px"></video>
			<video id="v2" style="display:block;width:240px;height:120px">
				<source src="/clips/alt.mp4" type="video/mp4">
			</video>
			<a id="yt1" href="https://www.youtube.com/watch?v=dQw4w9WgXcQ" style="display:block;width:240px;height:40px">Watch Video</a>
			<a id="yt2" href="https://youtu.be/jNQXAC9IVRw" style="display:block;width:240px;height:40px">Short Link</a>
			<a id="yt3" href="/watch?v=446E-r0rXHI" style="display:block;width:240px;height:40px"><span>Canceled by the page</span></a>
			<script>document.getElementById("yt3").onclick = function(e) { e.preventDefault(); history.pushState({}, "", "/watch?v=446E-r0rXHI") }</script>
		</body></html>`))
	}))
	defer srv.Close()

	var got []string
	_, tab := openWithOptions(t, Options{
		OnVideo: func(u string) {
			got = append(got, u)
		},
	}, srv.URL+"/")

	if tab.web.page == nil {
		t.Fatalf("expected loaded content.Page, err=%v", tab.err)
	}
	box := tab.EnsureWebLayout(800, 600)
	if box == nil {
		t.Fatal("expected layout box")
	}

	clickID := func(id string) {
		t.Helper()
		n := tab.web.page.Doc.ByID(id)
		if n == nil {
			t.Fatalf("missing #%s", id)
		}
		b := findBoxForNode(box, n)
		if b == nil {
			t.Fatalf("missing layout box for #%s", id)
		}
		cx, cy := boxCenter(b)
		tab.ClickWeb(cx, cy, 0)
	}

	clickID("v1")
	clickID("v2")
	clickID("yt1")
	clickID("yt2")
	clickID("yt3")

	want := []string{
		srv.URL + "/clips/intro.mp4",
		srv.URL + "/clips/alt.mp4",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/jNQXAC9IVRw",
		srv.URL + "/watch?v=446E-r0rXHI",
	}
	if len(got) != len(want) {
		t.Fatalf("OnVideo calls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("OnVideo[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBindWebRTCWiredThroughOptions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
			<script>
				const pc = new RTCPeerConnection({});
				globalThis.__pcCreated = !!pc;
			</script>
		</body></html>`))
	}))
	defer srv.Close()

	var mu sync.Mutex
	var boundMgr *webrtc.Manager
	var boundID string

	_, tab := openWithOptions(t, Options{
		BindWebRTC: func(ctx context.Context, mgr *webrtc.Manager, pcID string) error {
			mu.Lock()
			boundMgr = mgr
			boundID = pcID
			mu.Unlock()
			return nil
		},
	}, srv.URL+"/")

	if tab.web.page == nil {
		t.Fatalf("expected loaded content.Page, err=%v", tab.err)
	}
	mu.Lock()
	mgr, id := boundMgr, boundID
	mu.Unlock()
	if mgr == nil {
		t.Fatal("expected BindWebRTC to receive non-nil *webrtc.Manager")
	}
	if n, err := strconv.Atoi(id); err != nil || n <= 0 {
		t.Fatalf("expected positive numeric pcID, got %q (err=%v)", id, err)
	}

	// Also verify direct content.Options.BindWebRTC wiring.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var directID string
	p, err := content.LoadHTMLWithOptions(ctx, srv.URL+"/", `<!doctype html><html><body><script>new RTCPeerConnection({});</script></body></html>`, content.Options{
		Fetcher:   fetch.New(),
		WallClock: true,
		BindWebRTC: func(ctx context.Context, mgr *webrtc.Manager, pcID string) error {
			if mgr != nil {
				directID = pcID
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer p.Close()
	if directID != "1" {
		t.Fatalf("direct content.Options BindWebRTC pcID = %q, want \"1\"", directID)
	}
}
