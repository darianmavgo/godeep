package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	skia "godeep/pkg/web/raster"
)

// How large a grid is and where its items are. The numbers are Chrome's.
func TestGridTracks(t *testing.T) {
	const head = `<!doctype html><style>body{margin:0;font:16px Arial;width:900px}.g{display:grid;width:600px}.g>*{height:20px}i{display:inline-block;height:10px;font-style:normal}</style>`
	for _, c := range []struct{ html, want string }{
		{`<div class=g style="grid-template-columns:auto auto"><b><i style="width:50px"></i></b><b><i style="width:100px"></i></b></div>`, "600,20: 0,0,275,20 | 275,0,325,20"},
		{`<div class=g style="grid-template-columns:auto 1fr auto;gap:10px"><b><i style="width:50px"></i></b><b></b><b><i style="width:100px"></i></b></div>`, "600,20: 0,0,50,20 | 60,0,430,20 | 500,0,100,20"},
		{`<div class=g style="grid-template-columns:1fr 1fr"><b><i style="width:450px"></i></b><b></b></div>`, "600,20: 0,0,450,20 | 450,0,150,20"},
		{`<div class=g style="grid-template-columns:minmax(0,1fr) 1fr"><b><i style="width:450px"></i></b><b></b></div>`, "600,20: 0,0,300,20 | 300,0,300,20"},
		{`<div class=g style="grid-template-columns:200px;"><b></b><b style="grid-column:2">x</b></div>`, "600,20: 0,0,200,20 | 200,0,400,20"},
		{`<div class=g style="grid-template-columns:repeat(auto-fill,100px);gap:20px;justify-content:center"><b></b><b></b><b></b></div>`, "600,20: 10,0,100,20 | 130,0,100,20 | 250,0,100,20"},
		{`<div class=g style="grid-template-columns:repeat(auto-fit,minmax(100px,1fr));gap:20px"><b></b><b></b><b></b></div>`, "600,20: 0,0,187,20 | 207,0,187,20 | 413,0,187,20"},
		{`<div class=g style="grid-template-columns:repeat(2,50px 1fr) 20%"><b></b><b></b><b></b><b></b><b></b></div>`, "600,20: 0,0,50,20 | 50,0,190,20 | 240,0,50,20 | 290,0,190,20 | 480,0,120,20"},
		{`<div class=g style="grid-template-columns:fit-content(80px) auto"><b><i style="width:50px"></i> <i style="width:50px"></i></b><b></b></div>`, "600,20: 0,0,80,20 | 80,0,520,20"},
		{`<div class=g style="grid-template-columns:auto auto auto"><b style="grid-column:span 2"><i style="width:300px"></i></b><b></b><b></b><b><i style="width:30px"></i></b></div>`, "600,40: 0,0,500,20 | 500,0,100,20 | 0,20,235,20 | 235,20,265,20"},
		{`<div class=g style="justify-content:start;grid-template-columns:auto auto"><b><i style="width:50px"></i></b><b><i style="width:100px"></i></b></div>`, "600,20: 0,0,50,20 | 50,0,100,20"},
		{`<div class=g style="justify-content:space-between;grid-template-columns:auto auto auto"><b><i style="width:50px"></i></b><b><i style="width:100px"></i></b><b><i style="width:100px"></i></b></div>`, "600,20: 0,0,50,20 | 225,0,100,20 | 500,0,100,20"},
		{`<div class=g style="grid-template-columns:150px minmax(0,1fr) min-content;grid-template-areas:'side head aside' 'side body aside'"><b style="grid-area:side;height:400px"></b><b style="grid-area:head"></b><b style="grid-area:body;height:100px"></b><b style="grid-area:aside;width:150px"></b></div>`, "600,400: 0,0,150,400 | 150,0,300,20 | 150,160,300,100 | 450,0,150,20"},
		{`<div class=g style="grid-template-columns:1fr 1fr 1fr"><b style="grid-column:2;grid-row:1"></b><b></b><b></b><b></b><b style="grid-column:1/-1"></b><b></b></div>`, "600,80: 200,0,200,20 | 0,0,200,20 | 400,0,200,20 | 0,20,200,20 | 0,40,600,20 | 0,60,200,20"},
		{`<div class=g style="grid-template-rows:50px auto;grid-template-columns:1fr 1fr"><b></b><b></b><b></b><b style="height:auto"></b></div>`, "600,70: 0,0,300,20 | 300,0,300,20 | 0,50,300,20 | 300,50,300,20"},
		{`<div class=g style="min-height:100px;align-items:center;justify-items:center"><b><i style="width:30px"></i></b></div>`, "600,100: 285,40,30,20"},
		{`<div class=g style="height:100px;grid-template-rows:auto 1fr auto"><b></b><b style="height:auto"></b><b></b></div>`, "600,100: 0,0,600,20 | 0,20,600,60 | 0,80,600,20"},
		{`<div class=g style="width:auto;float:left;grid-template-columns:auto 1fr;gap:8px"><b><i style="width:30px"></i></b><b><i style="width:90px"></i></b></div>`, "128,20: 0,0,30,20 | 38,0,90,20"},
		{`<div class=g style="width:auto;float:left;grid-template-columns:1fr 2fr"><b><i style="width:30px"></i></b><b><i style="width:90px"></i></b></div>`, "135,20: 0,0,45,20 | 45,0,90,20"},
		{`<div class=g style="width:auto;float:left;grid-template-columns:repeat(3,auto)"><b><i style="width:30px"></i></b><b><i style="width:90px"></i></b></div>`, "120,20: 0,0,30,20 | 30,0,90,20"},
		{`<div class=g style="width:100px;grid-template-columns:auto 1fr"><b style="overflow:hidden;height:20px"><i style="width:130px"></i></b><b style="min-width:0"><i style="width:130px"></i></b></div>`, "100,20: 0,0,100,20 | 100,0,0,20"},
		{`<div class=g style="grid-template-columns:auto"><b><i style="width:700px"></i></b></div>`, "600,20: 0,0,700,20"},
		{`<div class=g style="grid-template-columns:minmax(100px,auto) minmax(auto,200px) 2em;font-size:20px"><b></b><b></b><b></b></div>`, "600,20: 0,0,360,20 | 360,0,200,20 | 560,0,40,20"},
		{`<div class=g style="height:120px;grid-template-rows:minmax(0,1fr) minmax(0,2fr)"><b style="height:100%"></b><b style="height:50%"></b></div>`, "600,120: 0,0,600,40 | 0,40,600,40"},
		{`<div class=g style="grid-template-columns:50px 50px"><b style="grid-row:1/3;height:90px"></b><b></b><b></b></div>`, "600,90: 0,0,50,90 | 50,0,50,20 | 50,45,50,20"},
		{`<div class=g style="grid-template-columns:50px 50px"><b style="order:2"></b><b></b><b></b></div>`, "600,40: 0,20,50,20 | 0,0,50,20 | 50,0,50,20"},
		{`<div class=g style="grid-template-areas:'a b'"><b style="grid-area:b"></b><b style="grid-area:a"></b><b></b></div>`, "600,40: 300,0,300,20 | 0,0,300,20 | 0,20,300,20"},
	} {
		doc, styles := styled(t, head+c.html)
		root := Layout(doc, styles, nil, skia.NewFonts(), 900)
		node := doc.First("div")
		idx := NewIndex(root)
		gx, gy, gw, gh, _ := idx.NodeRect(node)
		var items []string
		for _, n := range node.Children {
			x, y, w, h, _ := idx.NodeRect(n)
			items = append(items, fmt.Sprintf("%v,%v,%v,%v", math.Round(x-gx), math.Round(y-gy), math.Round(w), math.Round(h)))
		}
		if got := fmt.Sprintf("%v,%v: %s", math.Round(gw), math.Round(gh), strings.Join(items, " | ")); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.html, got, c.want)
		}
	}
}
