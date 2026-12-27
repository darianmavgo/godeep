package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// Where text stands beside an inline block, by what is in that. The numbers are
// Chromium's: how far its top is below that of the block.
func TestBesideInlineBlock(t *testing.T) {
	for _, c := range []struct {
		name, html string
		want       float64
	}{
		{"flex", `<div style="display:flex"><div>a<br>b</div></div>`, 1},
		{"flex that scrolls", `<div class=m style="display:flex;overflow:auto hidden"><div>a<br>b</div></div>`, 1},
		{"column that scrolls", `<div style="display:flex;flex-direction:column;overflow:auto"><div>a</div><div>b</div></div>`, 1},
		{"grid", `<div style="display:grid"><div>a</div><div>b</div></div>`, 1},
		{"grid that scrolls", `<div style="display:grid;overflow:hidden"><div>a</div><div>b</div></div>`, 1},
		{"table after a line", `<div>a</div><table cellpadding=0 cellspacing=0><tr><td>b</table>`, 1},
		{"table", `<table cellpadding=0 cellspacing=0><tr><td>b</table>`, 6},
		{"block", `<div>a<br>b</div>`, 21},
		{"block that scrolls", `<div class=m style="overflow:hidden">a<br>b</div>`, 31},
		{"flex in a block", `<div><div style="display:flex;overflow:auto"><div>a<br>b</div></div></div>`, 1},
	} {
		doc, styles := styled(t, `<!doctype html><style>body{margin:0;font:16px/20px Arial}.i{display:inline-block}.m{margin-bottom:5px}</style><section><span id=s>x</span><span class=i id=b>`+c.html+`</span></section>`)
		root := Layout(doc, styles, nil, skia.NewFonts(), 800)
		_, s, _, _, ok := NodeRect(root, doc.ByID("s"))
		_, b, _, _, ok2 := NodeRect(root, doc.ByID("b"))
		if got := s - b; !ok || !ok2 || got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
