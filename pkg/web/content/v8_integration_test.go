package content

import (
	"context"
	"strings"
	"testing"
)

func TestPageV8DevToolsAndScriptMirroring(t *testing.T) {
	html := `<!doctype html><html><body>
		<script>
			function fibSum(n) {
				let s = 0;
				let i = 0;
				while (i < n) {
					s = s + i;
					i = i + 1;
				}
				return s;
			}
		</script>
		<p>Hello Gomium</p>
	</body></html>`

	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/v8", html, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer p.Close()

	// Page script's fibSum was automatically mirrored into the page's 4-tier V8 Isolate.
	out, err := p.EvalConsole(":v8 fibSum(10)")
	if err != nil {
		t.Fatalf("EvalConsole :v8 fibSum(10): %v", err)
	}
	if out != "45" {
		t.Fatalf(":v8 fibSum(10) = %q, want \"45\"", out)
	}

	// Warm up through Ignition -> Sparkplug -> Maglev -> Turboshaft via :v8.
	out, err = p.EvalConsole(`:v8 (function(){ let r = 0; for (let k = 0; k < 150; k++) { r = fibSum(10); } return r; })()`)
	if err != nil {
		t.Fatalf("EvalConsole warmup: %v", err)
	}
	if out != "45" {
		t.Fatalf("warmup = %q, want \"45\"", out)
	}

	stats, err := p.EvalConsole(":v8stats")
	if err != nil {
		t.Fatalf("EvalConsole :v8stats: %v", err)
	}
	if !strings.Contains(stats, "fibSum: tier=Turboshaft") {
		t.Fatalf("expected fibSum in Turboshaft, got:\n%s", stats)
	}
}
