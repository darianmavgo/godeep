package layout

import (
	"math"
	"testing"

	"godeep/pkg/web/dom"
)

// Places of boxes that gapcheck found to differ from Chromium 162, whose answers these are.
func TestBoxPlaces(t *testing.T) {
	const base = `<body style="margin:0;font:16px/20px monospace;width:400px">`
	for _, c := range []struct {
		html, tag  string
		x, y, w, h float64 // -1: any
	}{
		{`<p style="display:table-caption;height:44px">x</p>`, "p", 0, 16, -1, 44},
		{`<select style="min-height:60px"></select>`, "select", 0, 0, 22, 60},
		{`<div><select style="aspect-ratio:3/1"></select></div>`, "select", 0, 0, 22, -1},
		{`<div style="overflow:clip"><p></p></div>`, "div", 0, 16, 400, 0},
		{`<div style="align-content:flex-end"><p>x</p></div>`, "div", 0, 0, 400, 52},
		{`<div style="display:grid"><b style="float:left"></b></div>`, "b", 0, 0, 400, -1},
		{`x<div style="display:table-row-group"></div>`, "div", 0, 20, 0, 0},
		{`<a>x<b style="display:table-cell;width:30px;height:30px"></b></a>`, "b", -1, -1, 30, 30},
	} {
		doc, box := layoutDoc(t, base+c.html, 400)
		var n *dom.Node
		var find func(*dom.Node)
		find = func(at *dom.Node) {
			if at.Tag == c.tag && n == nil {
				n = at
			}
			for _, k := range at.Children {
				find(k)
			}
		}
		find(doc)
		x, y, w, h, ok := NewIndex(box).NodeRect(n)
		for i, v := range [4][2]float64{{x, c.x}, {y, c.y}, {w, c.w}, {h, c.h}} {
			if !ok || v[1] >= 0 && math.Abs(v[0]-v[1]) > 0.1 {
				t.Errorf("%s: %s is at %v %v, %v by %v; number %d should be %v", c.html, c.tag, x, y, w, h, i, v[1])
			}
		}
	}
}
