package layout

import (
	"testing"

	"godeep/pkg/web/raster"
)

func TestFlexIntrinsicWidthIgnoresChildPercentWidth(t *testing.T) {
	// Regression test for pkg.go.dev / go.dev header nav:
	// flex items (flex: none) containing children with width: 100% must shrink-wrap
	// to their text width instead of expanding to the grandparent's 100% width.
	doc, styles := styled(t, `<body style="margin:0">
		<ul style="display:flex; width:800px; margin:0; padding:0">
			<li id="a" style="display:inline-flex; flex:none"><a style="width:100%">Why Go</a></li>
			<li id="b" style="display:inline-flex; flex:none"><a style="width:100%">Learn</a></li>
			<li id="c" style="display:inline-flex; flex:none"><a style="width:100%">Docs</a></li>
		</ul>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	a := root.ByID("a")
	b := root.ByID("b")
	c := root.ByID("c")
	if a == nil || b == nil || c == nil {
		t.Fatalf("missing nav boxes: a=%v b=%v c=%v", a, b, c)
	}
	if a.W > 200 || b.W > 200 || c.W > 200 {
		t.Fatalf("flex nav items expanded to full parent width: a=%.1f b=%.1f c=%.1f", a.W, b.W, c.W)
	}
	if !(a.X < b.X && b.X < c.X && c.X+c.W < 800) {
		t.Fatalf("expected all 3 nav items side-by-side within 800px: a=%.1f b=%.1f c=%.1f", a.X, b.X, c.X)
	}
}
