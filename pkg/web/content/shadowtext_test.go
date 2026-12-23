package content

import (
	"context"
	"testing"
)

// Text with no element around it in a shadow tree looks like the host, and a
// link around the host is a link there too.
func TestShadowText(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.org/", `<!doctype html><body style="margin:0;font:700 40px Arial"><a href="/to"><x-a id=a></x-a></a>
		<script>a.attachShadow({ mode: "open" }).innerHTML = "wide words"</script>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if w, err := p.EvalV8(context.Background(), `String(a.getBoundingClientRect().width > 150)`); err != nil || w != "true" {
		t.Errorf("wide: %s %v", w, err)
	}
	if href, cursor := p.HoverInfo(60, 25); href != "https://example.org/to" || cursor != "pointer" {
		t.Errorf("hover: %q %q", href, cursor)
	}
}
