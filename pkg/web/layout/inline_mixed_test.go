package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// Words and icons with a block beside them keep the spaces between them, and
// an svg that draws nothing keeps its room.
func TestInlinesNextToABlock(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>body{margin:10px;font:16px Arial}svg,b{width:30px;height:20px}b{display:inline-block}</style>
<div id=a>z</div>
<b id=b></b>
<b id=c></b> <svg id=d viewBox="0 0 2 2"></svg>

<div id=e>z</div>
<svg id=f viewBox="0 0 2 2"></svg><svg id=g style="width:auto;height:auto" height=10 viewBox="0 0 4 2"></svg>
<div id=h>z</div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 600)
	idx := NewIndex(root)
	x := func(id string) float64 {
		x, _, _, _, ok := idx.NodeRect(doc.ByID(id))
		if !ok {
			t.Fatalf("%s has no box", id)
		}
		return x
	}
	space := x("c") - x("b") - 30
	if x("b") != 10 || space < 3 || space > 6 {
		t.Errorf("the boxes are at %v and %v", x("b"), x("c"))
	}
	if got := x("d") - x("c") - 30; got != space {
		t.Errorf("%v between the box and the icon, want %v", got, space)
	}
	if x("f") != 10 || x("g") != 40 {
		t.Errorf("the icons are at %v and %v, want 10 and 40", x("f"), x("g"))
	}
	if a, e := root.ByID("a"), root.ByID("e"); e.Y-a.Y-a.H < 20 || e.Y-a.Y-a.H > 28 {
		t.Errorf("the line between the blocks is %v high", e.Y-a.Y-a.H)
	}
}
