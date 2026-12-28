package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

func TestESModuleExecution(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dep.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`export let count = 1; export function bump() { count++; }`))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>
<div id="out">before</div>
<script type="module">
import { count, bump } from './dep.js';
bump();
document.getElementById('out').textContent = 'module-ok-' + count;
</script>
</body></html>`))
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{
		ViewportWidth: 800,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	var out *dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if n.Get("id") == "out" {
			out = n
		}
	})
	if out == nil || !strings.Contains(out.TextContent(), "module-ok-2") {
		t.Fatalf("expected out='module-ok-2' (live binding), got %v (warnings=%v)", out, p.Warnings)
	}
}

func TestESModuleMinifiedExport(t *testing.T) {
	html := `<!doctype html><html><body>
<div id="m">0</div>
<script type="module">const a=42;document.getElementById('m').textContent=String(a);export{a as answer};</script>
</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{
		ViewportWidth: 800,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors on minified module: %v", p.JSErrors)
	}
	var out *dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if n.Get("id") == "m" {
			out = n
		}
	})
	if out == nil || out.TextContent() != "42" {
		t.Fatalf("expected m='42', got %v", out)
	}
}

// Every module is asked for once, also in a cycle, and those that one imports
// all at once.
func TestModulesAreDownloadedTogether(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	both := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		counts[r.URL.Path]++
		if counts["/left.js"] > 0 && counts["/right.js"] > 0 {
			once.Do(func() { close(both) })
		}
		mu.Unlock()
		js := map[string]string{
			"/main.js":  `import {l} from "./left.js"; import {r} from "./right.js"; export const m = "m"; out.textContent += l() + r + ";"`,
			"/left.js":  `import {m} from "./main.js"; import {leaf} from "./leaf.js"; export const l = () => "l" + leaf`,
			"/right.js": `import {leaf} from "./leaf.js"; import j from "./data.json" with {type: "json"}; export const r = "r" + leaf + j.x`,
			"/leaf.js":  `export const leaf = "f"`,
			"/bad.js":   `import "./gone.js"; import "./never.js"`,
		}[r.URL.Path]
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><p id=out></p><script type=module src=/main.js></script><script type=module>
await import("./main.js")
await import("./bad.js").catch(e => out.textContent += e.name + ";")
const u = URL.createObjectURL(new Blob(["export default 'blob'"], {type: "text/javascript"}))
const p = import(u)
URL.revokeObjectURL(u)
out.textContent += (await p).default + ";"
</script>`))
		case "/left.js", "/right.js":
			select {
			case <-both:
			case <-time.After(10 * time.Second):
				t.Errorf("%s was asked for alone", r.URL.Path)
			}
			fallthrough
		case "/main.js", "/leaf.js", "/bad.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(js))
		case "/data.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"x": 1}`))
		case "/never.js":
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{ViewportWidth: 800, Settle: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(context.Background(), `out.textContent`)
	if want := "lfrf1;TypeError;blob;"; err != nil || strings.Trim(got, `"`) != want {
		t.Errorf("the page has %s (%v), want %s", got, err, want)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/main.js", "/left.js", "/right.js", "/leaf.js", "/data.json"} {
		if counts[path] != 1 {
			t.Errorf("%s was asked for %d times", path, counts[path])
		}
	}
}
