package content

import (
	"context"
	"testing"
)

func TestInlineSVGRasterizationAndCurrentColor(t *testing.T) {
	html := `<!doctype html><html><body style="color: rgb(255, 255, 255); background: #000;">
		<svg id="logo" width="24" height="24" viewBox="0 0 24 24" fill="currentColor">
			<path d="M2 2 H22 V22 H2 Z"></path>
		</svg>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{
		ViewportWidth: 400,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	svg := p.Doc.First("svg")
	if svg == nil {
		t.Fatal("missing <svg> node")
	}
	img := p.Replaced[svg]
	if img == nil {
		t.Fatal("expected inline <svg> to be rasterized into Page.Replaced")
	}
	r, g, b, a := img.At(12, 12).RGBA()
	if r>>8 != 255 || g>>8 != 255 || b>>8 != 255 || a>>8 != 255 {
		t.Fatalf("expected currentColor white pixel at (12,12), got rgba(%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}
}

func TestInlineSVGUseSymbolResolution(t *testing.T) {
	html := `<!doctype html><html><body>
		<svg style="display:none"><symbol id="brand-mark" viewBox="0 0 24 24"><rect x="2" y="2" width="20" height="20" fill="#ff0000"/></symbol></svg>
		<svg id="used" width="24" height="24"><use href="#brand-mark"></use></svg>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{
		ViewportWidth: 400,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	used := p.Doc.ByID("used")
	if used == nil {
		t.Fatal("missing #used svg")
	}
	img := p.Replaced[used]
	if img == nil {
		t.Fatal("expected <svg><use href='#brand-mark'> to be rasterized")
	}
	r, g, b, a := img.At(12, 12).RGBA()
	if r>>8 != 255 || g>>8 != 0 || b>>8 != 0 || a>>8 != 255 {
		t.Fatalf("expected red symbol pixel at (12,12), got rgba(%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}
}
