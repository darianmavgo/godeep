package content

import (
	"context"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

func TestShadowDOMLayoutAndSlotProjection(t *testing.T) {
	html := `<!doctype html><html><body>
		<my-card id="host"><span slot="title">Projected Title</span><p>Light Body</p></my-card>
		<script>
			const host = document.getElementById('host');
			const sr = host.attachShadow({ mode: 'open' });
			sr.innerHTML = '<style>h2 { font-size: 24px; }</style><h2><slot name="title"></slot></h2><div><slot></slot></div>';
		</script>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{
		ViewportWidth: 800,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	root := layout.Layout(p.Doc, p.Styles, p.Replaced, nil, 800)
	var texts []string
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		if b == nil {
			return
		}
		for _, ln := range b.Lines {
			for _, r := range ln.Runs {
				if s := strings.TrimSpace(r.Text); s != "" {
					texts = append(texts, s)
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	joined := strings.Join(texts, " ")
	if !strings.Contains(joined, "Projected") || !strings.Contains(joined, "Light") {
		t.Fatalf("expected Shadow DOM + projected slot text in layout, got %q", joined)
	}
}
