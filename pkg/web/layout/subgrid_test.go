package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// The boxes are where Chromium has them.
func TestSubgrid(t *testing.T) {
	const head = `<!doctype html><style>body{margin:0;font:16px Arial;width:900px}.g{display:grid;gap:10px;width:600px}.s{display:grid}i{display:block}</style>`
	for _, c := range []struct{ html, want string }{
		// The columns are as wide as the widest in any of the rows, with the insets at the ends.
		{`<div class=g style="grid-template-columns:auto 1fr auto"><div class=s style="grid-column:1/-1;grid-template-columns:subgrid"><b><i style="width:50px;height:20px"></i></b><b></b><b><i style="width:80px"></i></b></div><div class=s style="grid-column:1/-1;grid-template-columns:subgrid;padding:5px;border:2px solid"><b><i style="width:70px;height:20px"></i></b><b></b><b></b></div></div>`,
			"0,0,77,20 | 87,0,423,20 | 520,0,80,20 | 7,37,70,20 | 87,37,423,20 | 520,37,73,20"},
		// Cards whose rows line up.
		{`<div class=g style="grid-template-columns:1fr 1fr"><div class=s style="grid-row:span 2;grid-template-rows:subgrid"><b style="height:40px"></b><b style="height:10px"></b></div><div class=s style="grid-row:span 2;grid-template-rows:subgrid;padding:8px"><b style="height:20px"></b><b style="height:50px"></b></div></div>`,
			"0,0,295,40 | 0,50,295,10 | 313,8,279,20 | 313,50,279,50"},
		// Names of the grid, and of the subgrid.
		{`<div class=g style="grid-template-columns:[full-start] 50px [main-start] 1fr [main-end] 50px [full-end]"><div class=s style="grid-column:full;grid-template-columns:subgrid"><b style="grid-column:main;height:9px"></b></div><div class=s style="grid-column:2/-1;grid-template-columns:subgrid [a] [b]"><b style="grid-column:b;height:9px"></b></div></div>`,
			"60,0,480,9 | 550,19,50,9"},
		// Without a grid around it, it is none.
		{`<div class=s style="width:600px;grid-template-columns:subgrid"><b style="height:9px"></b><b style="height:9px"></b></div>`, "0,0,600,9 | 0,9,600,9"},
	} {
		doc, styles := styled(t, head+c.html)
		idx := NewIndex(Layout(doc, styles, nil, skia.NewFonts(), 900))
		var got []string
		var walk func(*dom.Node)
		walk = func(n *dom.Node) {
			if n.Tag == "b" {
				x, y, w, h, _ := idx.NodeRect(n)
				got = append(got, fmt.Sprintf("%.0f,%.0f,%.0f,%.0f", math.Round(x), math.Round(y), w, h))
			}
			for _, k := range n.Children {
				walk(k)
			}
		}
		walk(doc)
		if s := strings.Join(got, " | "); s != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.html, s, c.want)
		}
	}
}

func TestEmptyCells(t *testing.T) {
	const page = `<!doctype html><style>table{empty-cells:hide}</style><table><tr><td>a<td id=1><td id=2> <td id=3><span></span><td id=4>&nbsp;<td id=5 style="empty-cells:show"></table><table style="border-collapse:collapse"><tr><td id=6></table>`
	doc, styles := styled(t, page)
	root := Layout(doc, styles, nil, skia.NewFonts(), 900)
	for id, want := range map[string]bool{"1": true, "2": true, "3": false, "4": false, "5": false, "6": false} {
		if b := root.ByID(id); b == nil || b.Bare != want {
			t.Errorf("cell %s: %v, want hidden %v", id, b, want)
		}
	}
}
