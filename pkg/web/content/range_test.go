package content

import (
	"context"
	"testing"
)

func TestDOMRangeDeleteAndExtractContents(t *testing.T) {
	html := `<!doctype html><html><body>
		<div id="box"><span id="a">A</span><span id="b">B</span><span id="c">C</span><span id="d">D</span></div>
		<script>
			const a = document.getElementById("a");
			const d = document.getElementById("d");
			const r = document.createRange();
			r.setStartAfter(a);
			r.setEndBefore(d);
			r.deleteContents();
		</script>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{ViewportWidth: 400})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("JS errors: %v", p.JSErrors)
	}
	if got := p.Doc.ByID("box").TextContent(); got != "AD" {
		t.Fatalf("expected Range.deleteContents to leave 'AD', got %q", got)
	}
}
