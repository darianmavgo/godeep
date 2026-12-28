package layout

import (
	"testing"

	"godeep/pkg/web/raster"
)

// A line that is too wide for the room beside a float goes below it only if the text of the
// block may wrap (InlineLayoutAlgorithm::Layout, ShouldWrapLine). Heights from Chromium 162.
func TestNoWrapBesideFloat(t *testing.T) {
	const box = `<body style="margin:0"><style>body{font:12px/14px Arial}div{width:45px}i{float:left;width:14px;height:14px;margin-right:2px}</style>`
	for _, c := range []struct {
		name, html string
		h          float64
	}{
		{"nowrap", `<div id=n style="white-space:nowrap"><i></i>Function</div>`, 14},
		{"pre", `<div id=n style="white-space:pre"><i></i>Function</div>`, 14},
		{"no room at all", `<div id=n style="white-space:nowrap"><i style="width:43px"></i>Fun</div>`, 14},
		{"between two", `<div id=n style="white-space:nowrap"><i></i><i style="float:right;width:28px;margin:0"></i>Function</div>`, 14},
		{"text that wraps in it", `<div id=n style="white-space:nowrap"><i></i><span style="white-space:normal">Function</span></div>`, 14},
		{"wraps", `<div id=n><i></i>Function</div>`, 28},
		{"nowrap in text that wraps", `<div id=n><i></i><span style="white-space:nowrap">Function</span></div>`, 28},
	} {
		doc, styles := styled(t, box+c.html)
		n := Layout(doc, styles, nil, skia.NewFonts(), 400).ByID("n")
		if n == nil || n.H != c.h {
			t.Errorf("%s: %+v, want a height of %v", c.name, n, c.h)
		}
	}
}
