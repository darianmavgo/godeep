package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A frame without an origin or an address of its own still comes from where the
// page that made it did, and may load from there.
func TestFrameWithoutOriginIsLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte("parent.postMessage('ran in ' + location.protocol, '*')"))
	}))
	defer srv.Close()
	inner := `<script src="` + srv.URL + `/s.js" onerror="parent.postMessage('refused', '*')"></script>`
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/", `<!doctype html><body><script>const L = []; onmessage = (e) => L.push(e.data);
const f = document.createElement("iframe"); f.src = "data:text/html," + encodeURIComponent(`+"`"+strings.ReplaceAll(inner, "</script>", `<\/script>`)+"`"+`); document.body.append(f);</script>`, Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(5 * time.Second); got == "" && time.Now().Before(end); {
		_ = p.Runtime.Settle(context.Background(), 100*time.Millisecond, time.Second)
		got, _ = p.EvalConsole(`L.join()`)
		got = strings.Trim(got, `"`)
	}
	if got != "ran in data:" {
		t.Errorf("the script: %q; console: %v; %v", got, said(p), p.Warnings)
	}
}

func said(p *Page) (l []string) {
	for _, c := range p.ConsoleSnapshot() {
		if c.Level != "eval" && c.Level != "result" {
			l = append(l, c.Text)
		}
	}
	return l
}
