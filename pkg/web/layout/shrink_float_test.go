package layout

import (
	"testing"

	"godeep/pkg/web/raster"
)

// A box as wide as its content is wide enough for its floats side by side.
func TestShrinkToFitFloats(t *testing.T) {
	const box = `<body style="margin:0"><style>i{display:block;float:left;width:50px;height:10px}</style><div id="n" style="float:left">`
	for _, c := range []struct {
		name, html string
		page, w, h float64
	}{
		{"side by side", `<i></i><i></i><i style="float:right"></i></div>`, 400, 150, 10},
		{"margins", `<i style="margin:0 5px"></i><i></i></div>`, 400, 110, 10},
		{"clear", `<i></i><i></i><i style="clear:both"></i></div>`, 400, 100, 20},
		{"a block below", `<i></i><p style="margin:0;clear:both;width:70px;height:5px"></p></div>`, 400, 70, 15},
		{"no room", `<i></i><i></i><i></i></div>`, 120, 120, 20},
	} {
		doc, styles := styled(t, box+c.html)
		n := Layout(doc, styles, nil, skia.NewFonts(), c.page).ByID("n")
		if n == nil || n.W != c.w || n.H != c.h {
			t.Errorf("%s: %+v, want %v by %v", c.name, n, c.w, c.h)
		}
	}
}
