package content_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// Boq/Wiz loaders (accounts.google.com) insert <script src> elements with
// async = false and depend on them running in insertion order, while their
// downloads finish in any order. Here the first script is the slowest.
func TestDynamicAsyncFalseScriptsRunInInsertionOrder(t *testing.T) {
	delays := map[string]time.Duration{
		"/a.js": 400 * time.Millisecond,
		"/b.js": 0,
		"/c.js": 150 * time.Millisecond,
		"/x.js": 300 * time.Millisecond,
		"/y.js": 0,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head></head><body><script>
				window.order = [];
				window.loads = [];
				const add = (src, async) => {
					const s = document.createElement("script");
					s.src = src;
					if (async !== undefined) s.async = async;
					s.onload = () => loads.push("load:" + src);
					s.onerror = () => loads.push("error:" + src);
					document.head.appendChild(s);
				};
				// The in-order list: a, missing (404), b, c.
				add("/a.js", false);
				add("/missing.js", false);
				add("/b.js", false);
				add("/c.js", false);
				// Force-async scripts run as they arrive: y before x.
				add("/x.js");
				add("/y.js");
			</script></body></html>`)
		case "/missing.js":
			http.NotFound(w, r)
		default:
			d, ok := delays[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			select {
			case <-time.After(d):
			case <-r.Context().Done():
				return
			}
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".js")
			w.Header().Set("Content-Type", "text/javascript")
			// Each in-order script needs the one before it, as Boq modules do.
			switch name {
			case "a":
				fmt.Fprint(w, `window.order.push("a"); window.defA = () => "A";`)
			case "b":
				fmt.Fprint(w, `window.order.push("b:" + window.defA()); window.defB = () => "B";`)
			case "c":
				fmt.Fprint(w, `window.order.push("c:" + window.defB());`)
			default:
				fmt.Fprintf(w, `window.order.push(%q);`, name)
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := content.LoadWithOptions(ctx, srv.URL+"/", content.Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	deadline := time.Now().Add(15 * time.Second)
	var order string
	for time.Now().Before(deadline) {
		p.Tick()
		order, _ = p.EvalConsole(`window.order.length + ""`)
		if order == `"5"` {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	order, err = p.EvalConsole(`window.order.join(",")`)
	if err != nil {
		t.Fatal(err)
	}
	order = strings.Trim(order, `"`)
	var inOrder, async []string
	for _, s := range strings.Split(order, ",") {
		switch {
		case s == "x" || s == "y":
			async = append(async, s)
		case s != "":
			inOrder = append(inOrder, s)
		}
	}
	if got := strings.Join(inOrder, ","); got != "a,b:A,c:B" {
		t.Fatalf("in-order scripts ran as %q (all: %q), want a,b:A,c:B", got, order)
	}
	if got := strings.Join(async, ","); got != "y,x" {
		t.Fatalf("force-async scripts ran as %q, want y,x (arrival order)", got)
	}
	loads, _ := p.EvalConsole(`loads.filter((l) => !/[xy]\.js$/.test(l)).join(",")`)
	if want := `"load:/a.js,error:/missing.js,load:/b.js,load:/c.js"`; loads != want {
		t.Fatalf("load/error events = %s, want %s", loads, want)
	}
	for _, c := range p.ConsoleSnapshot() {
		if c.Level == "error" && !strings.Contains(c.Text, "/missing.js") {
			t.Errorf("console error: %s", c.Text)
		}
	}
}
