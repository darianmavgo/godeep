package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// A part of the height of a flex or grid item that is stretched: the numbers
// are Chrome's.
func TestPercentOfStretched(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>body{margin:0}.r{display:flex;height:60px}</style>
<div class=r><div><div id=a style="height:100%;display:flex;border:1px solid;box-sizing:border-box"><div id=b style="display:flex;align-items:center;flex:1">x</div></div></div></div>
<div class=r><div><div id=c style="height:50%">x</div><div id=d>y</div></div></div>
<div class=r><div><div id=e style="height:100%;padding:3px"></div></div></div>
<div style="display:grid;grid-template-columns:1fr 1fr"><div style="height:70px"></div><div><div id=f style="height:100%">k</div></div></div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 500)
	for id, want := range map[string][2]float64{"a": {0, 60}, "b": {1, 58}, "c": {60, 30}, "e": {120, 66}, "f": {180, 70}} {
		if b := root.ByID(id); b.Y != want[0] || b.H != want[1] {
			t.Errorf("%s at %v, %v high, want %v", id, b.Y, b.H, want)
		}
	}
	if y := root.ByID("d").Y; y != 90 {
		t.Errorf("what is after a part at %v", y)
	}
}

// A link that is a flex or grid item is laid out as a block, so that a part of
// its height is known once it is stretched: the numbers are Chrome's.
func TestPercentOfStretchedLink(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>body{margin:0}.r{display:flex;height:40px}i{display:block;width:20px;height:10px}span{display:flex;align-items:center;height:100%}</style>
<div class=r><a><span id=a><i id=b></i></span></a></div>
<div class=r><a style="padding:4px;border:1px solid"><span id=c><i id=d></i></span></a></div>
<div style="display:grid;height:40px"><a><span id=e><i id=f></i></span></a></div>
<div class=r><a><span id=g style="display:block"><i id=h></i></span></a></div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 500)
	for id, want := range map[string][2]float64{"a": {0, 40}, "b": {15, 10}, "c": {45, 30}, "d": {55, 10}, "e": {80, 40}, "f": {95, 10}, "g": {120, 40}, "h": {120, 10}} {
		if b := root.ByID(id); b.Y != want[0] || b.H != want[1] {
			t.Errorf("%s at %v, %v high, want %v", id, b.Y, b.H, want)
		}
	}
}
