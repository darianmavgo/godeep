package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestCrossOriginIframeIsolatedRealmAndPostMessage(t *testing.T) {
	childSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><script>
			window.parent.postMessage({ ok: true, from: location.origin }, "*");
		</script></body></html>`))
	}))
	defer childSrv.Close()

	parentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
			<div id="res">waiting</div>
			<script>
				window.addEventListener("message", (ev) => {
					document.getElementById("res").textContent = ev.origin + "|" + (ev.data && ev.data.ok);
				});
				const f = document.createElement("iframe");
				f.src = "` + childSrv.URL + `/check";
				document.body.appendChild(f);
			</script>
		</body></html>`))
	}))
	defer parentSrv.Close()

	p, err := LoadWithOptions(context.Background(), parentSrv.URL+"/", Options{
		ViewportWidth: 800,
		Fetcher:       fetch.New(),
		Settle:        300 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.Runtime.Tick(false)
		if got := p.Doc.ByID("res").TextContent(); got != "waiting" {
			want := childSrv.URL + "|true"
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for cross-origin iframe postMessage; got %q", p.Doc.ByID("res").TextContent())
}

func TestIframeNavigationHeadersStaticAndReferrerPolicy(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/_/bscframe":
			_, _ = w.Write([]byte(`<!doctype html><html><body><script>
				sessionStorage.setItem("bsc", "ready");
				window.parent.postMessage("bsc-ok", "*");
			</script></body></html>`))
		case "/static-frame":
			_, _ = w.Write([]byte(`<!doctype html><html><body><script>
				window.parent.postMessage("static-ok", "*");
			</script></body></html>`))
		case "/v3/signin/identifier":
			_, _ = w.Write([]byte(`<!doctype html><html><head>
				<meta name="referrer" content="origin">
			</head><body>
				<div id="msgs"></div>
				<iframe src="/static-frame"></iframe>
				<script>
					const got = [];
					window.addEventListener("message", (ev) => {
						got.push(ev.data);
						document.getElementById("msgs").textContent = got.sort().join(",");
					});
					const f = document.createElement("iframe");
					f.src = "/_/bscframe";
					document.body.appendChild(f);
				</script>
			</body></html>`))
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/v3/signin/identifier?dsh=secret&continue=x", Options{
		ViewportWidth: 800,
		Fetcher:       fetch.New(),
		Settle:        300 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.Runtime.Tick(false)
		if p.Doc.ByID("msgs").TextContent() == "bsc-ok,static-ok" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := p.Doc.ByID("msgs").TextContent(); got != "bsc-ok,static-ok" {
		t.Fatalf("iframe messages = %q, want %q", got, "bsc-ok,static-ok")
	}
	if got := p.SessionStorageSnapshot()["bsc"]; got != "ready" {
		t.Errorf("same-origin iframe sessionStorage[bsc] = %q, want ready", got)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/_/bscframe", "/static-frame"} {
		h := seen[path]
		if h == nil {
			t.Fatalf("missing request for %s", path)
		}
		if h.Get("Sec-Fetch-Dest") != "iframe" || h.Get("Sec-Fetch-Mode") != "navigate" ||
			h.Get("Sec-Fetch-Site") != "same-origin" || h.Get("Upgrade-Insecure-Requests") != "1" ||
			h.Get("Accept") != fetch.ChromeNavAccept {
			t.Errorf("%s headers = %v", path, h)
		}
		if got, want := h.Get("Referer"), srv.URL+"/"; got != want {
			t.Errorf("%s Referer = %q, want %q (meta referrer=origin)", path, got, want)
		}
	}
}

func TestSubresourceSecFetchAndCORSHeaders(t *testing.T) {
	var mu sync.Mutex
	var scriptHdr http.Header
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		scriptHdr = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write([]byte(`window.cdnLoaded = true;`))
	}))
	defer cdn.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
			<meta name="referrer" content="origin">
			<script crossorigin="anonymous" src="` + cdn.URL + `/app.js"></script>
		</head><body></body></html>`))
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/signin?secret=1", Options{
		ViewportWidth: 800,
		Fetcher:       fetch.New(),
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	mu.Lock()
	defer mu.Unlock()
	if scriptHdr == nil {
		t.Fatal("cdn script not fetched")
	}
	if scriptHdr.Get("Sec-Fetch-Dest") != "script" || scriptHdr.Get("Sec-Fetch-Mode") != "cors" ||
		scriptHdr.Get("Sec-Fetch-Site") != "same-site" || scriptHdr.Get("Origin") != srv.URL ||
		scriptHdr.Get("Referer") != srv.URL+"/" || scriptHdr.Get("Accept") != "*/*" {
		t.Errorf("cdn script headers = %v", scriptHdr)
	}
}
