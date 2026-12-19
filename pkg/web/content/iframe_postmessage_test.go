package content

import (
	"context"
	"net/http"
	"net/http/httptest"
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
