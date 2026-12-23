package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// What floats in an item of a flex box or a grid makes that item taller, and
// moves nothing in the next one. The numbers are Chrome's.
func TestItemsHoldTheirFloats(t *testing.T) {
	for how, y := range map[string]float64{"display:grid;row-gap:12px": 44, "display:flex;flex-direction:column": 32} {
		doc, styles := styled(t, `<!doctype html><style>body,p{margin:0;font:16px/20px Arial}s{float:left;width:50px;height:32px}</style>
<div style="width:300px;`+how+`"><div id=a><s></s><p>aaa</p></div><p><i id=b>bbb</i></p></div>`)
		root := Layout(doc, styles, nil, skia.NewFonts(), 600)
		if a := root.ByID("a"); a.H != 32 {
			t.Errorf("%s: the first item is %v high, want 32", how, a.H)
		}
		if x, by, _, _, _ := NewIndex(root).NodeRect(doc.ByID("b")); x != 0 || by < y || by > y+4 {
			t.Errorf("%s: the second item is at %v,%v, want 0,%v", how, x, by, y)
		}
	}
}
