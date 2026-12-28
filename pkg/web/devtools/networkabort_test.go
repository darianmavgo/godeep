package devtools

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestNetworkAbort: a fetch that is stopped before its page has read the answer is
// canceled for the tools, though all of it is there, and one that nobody reads has ended
// (as in Chromium 162, which DEVTOOLS_CHROMIUM asks instead).
func TestNetworkAbort(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			rw.Header().Set("Content-Type", "text/html")
		}
		if strings.HasPrefix(r.URL.Path, "/kept") {
			rw.Header().Set("Cache-Control", "no-store")
		}
		io.WriteString(rw, `<!doctype html><link rel=icon href="data:,">`)
	}))
	defer s.Close()
	g := &own{t: t, b: newTab(t, s.URL+"/")}
	g.s = NewSession(g.b, func(m []byte) { g.got = append(g.got, string(m)) })
	defer g.s.Close()
	var o asker = g
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		o = newChromium(t, chromium, s.URL+"/")
		time.Sleep(2 * time.Second) // for the page to be there
	}
	o.do("Network.enable", "")
	for _, c := range []struct{ name, script, want string }{
		{"stopped with the head", `{const c=new AbortController;fetch("/a",{signal:c.signal}).then(()=>c.abort())}0`, "Network.loadingFailed"},
		{"stopped with the head, no-store", `{const c=new AbortController;fetch("/kept",{signal:c.signal}).then(()=>c.abort())}0`, "Network.loadingFailed"},
		{"stopped later", `{const c=new AbortController;fetch("/b",{signal:c.signal}).then(()=>setTimeout(()=>c.abort(),500))}0`, "Network.loadingFinished"},
		{"not read", `fetch("/c");0`, "Network.loadingFinished"},
		{"read", `fetch("/kept2").then(r=>r.text());0`, "Network.loadingFinished"},
	} {
		said := strings.Join(o.run(c.script), "\n")
		for end := time.Now().Add(10 * time.Second); !strings.Contains(said, `"Network.loadingF`) && time.Now().Before(end); {
			said += strings.Join(o.run("0"), "\n")
		}
		if !strings.Contains(said, c.want) || strings.Contains(c.want, "Failed") != strings.Contains(said, `"canceled":true`) {
			t.Errorf("%s: no %s in\n%s", c.name, c.want, said)
		}
	}
}
