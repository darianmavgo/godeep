package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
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
