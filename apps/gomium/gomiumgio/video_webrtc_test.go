package gomiumgio

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/webrtc"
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

// A link to a video, and its address, lead to the site's own page, where the
// site's player plays it. The page sees the click first.
func TestVideoLinkOpensItsPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><title>`+r.URL.RequestURI()+`</title><body style="margin:0">
			<a id=plain href="/watch?v=dQw4w9WgXcQ" style="display:block;width:240px;height:40px">Watch</a>
			<a id=own href="/watch?v=446E-r0rXHI" style="display:block;width:240px;height:40px"><span>The page's own way</span></a>
			<script>document.getElementById("own").onclick = (e) => { e.preventDefault(); history.pushState({}, "", "/watch?v=446E-r0rXHI"); document.title = "in place" }</script>`)
	}))
	defer srv.Close()
	for _, c := range []struct{ click, open, title string }{
		{"plain", "", "/watch?v=dQw4w9WgXcQ"},
		{"own", "", "in place"},
		{"", "/watch?v=abcdefghijk", "/watch?v=abcdefghijk"},
	} {
		win, tab := openWithOptions(t, Options{MediaLog: func(string) {}}, srv.URL+"/")
		if tab.web.page == nil {
			t.Fatal(tab.err)
		}
		if c.click != "" {
			box := tab.EnsureWebLayout(800, 600)
			x, y := boxCenter(findBoxForNode(box, tab.web.page.Doc.ByID(c.click)))
			tab.ClickWeb(x, y, 0)
		} else {
			tab.navigate(srv.URL+c.open, true)
		}
		settle(t, win)
		if got, _ := tab.web.page.Doc.Title(); got != c.title {
			t.Errorf("%+v: the page is %q", c, got)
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
