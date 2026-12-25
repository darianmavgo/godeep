package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// How high Chromium 162 makes these.
func TestRoomOnLines(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>div{width:400px;font:16px/20px monospace}</style>
		<div id=ends><a style="margin:5px"><br></a></div>
		<div id=around><span style="line-height:32px"><i style="display:inline-block;height:5px"></i></span></div>
		<div id=group><span style="display:table-row-group;height:24px"></span></div>
		<div><img id=shape style="height:44px;aspect-ratio:2/1"></div>
		<div><p id=caption style="display:table-caption"></p></div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	for id, want := range map[string]float64{"ends": 20, "around": 32, "group": 24} {
		if b := root.ByID(id); b == nil || b.H != want {
			t.Errorf("%s is %+v, not %v high", id, b, want)
		}
	}
	if b := root.ByID("caption"); b == nil || b.W != 0 {
		t.Errorf("a caption without a table is %+v", b)
	}
}
