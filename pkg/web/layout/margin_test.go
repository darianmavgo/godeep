package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// Margins that touch become one, also those of a box and of what is first and
// last in it. The numbers are Chrome's: the top and the height of each box.
func TestMarginsCollapse(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>body{margin:8px;font:14px/20px Arial}div,p,h2{margin:0}</style>
<div id=a><h2 id=b style="margin:20px 0;font-size:20px;line-height:24px">H</h2><p id=c style="margin:14px 0">p</p></div>
<div id=d style="margin:10px 0"><div id=e style="margin:30px 0"><p id=f style="margin:5px 0">x</p></div></div>
<div id=g style="padding-top:1px"><p id=h style="margin:12px 0">x</p></div>
<div id=j style="overflow:hidden"><p id=k style="margin:12px 0">x</p></div>
<div id=l style="border-bottom:1px solid"><p id=m style="margin:12px 0">x</p></div>
<div id=n style="margin:15px 0"></div><div id=o style="margin:25px 0;"></div><p id=q style="margin:7px 0">after empties</p>
<div id=r style="margin-top:-10px"><p id=s style="margin-top:20px">neg</p></div>
<div id=t style="display:flex"><p id=u style="margin:12px 0">flex</p></div>
<div id=v style="display:flow-root"><p id=w style="margin:12px 0">root</p></div>
<div id=x style="height:50px"><p id=y style="margin:12px 0">tall</p></div><p id=z>next</p>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 1280)
	for id, want := range map[string][2]float64{
		"a": {20, 64}, "b": {20, 24}, "c": {64, 20}, "d": {114, 20}, "e": {114, 20}, "f": {114, 20},
		"g": {164, 33}, "h": {177, 20}, "j": {209, 44}, "k": {221, 20}, "l": {265, 33}, "m": {265, 20},
		"n": {313, 0}, "o": {323, 0}, "q": {323, 20}, "r": {353, 20}, "s": {353, 20}, "t": {373, 44}, "u": {385, 20},
		"v": {417, 44}, "w": {429, 20}, "x": {473, 50}, "y": {473, 20}, "z": {523, 20},
	} {
		if b := root.ByID(id); b == nil || b.Y != want[0] || b.H != want[1] {
			t.Errorf("%s: %+v, want %v", id, b, want)
		}
	}
}

// What is bigger than the flex box it is centered in sticks out on both sides.
func TestFlexOverflowCentered(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>body{margin:0}.w{display:flex;width:24px;height:24px;margin:20px 40px;align-items:center}.b{width:40px;height:40px;flex:none}</style>
<div class=w style="justify-content:center"><div class=b id=a></div></div>
<div class=w style="align-items:flex-end;justify-content:flex-end"><div class=b id=b></div></div>
<div class=w style="justify-content:space-between"><div class=b id=c></div></div>
<div class=w style="flex-direction:column;justify-content:center"><div class=b id=d></div></div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 500)
	for id, want := range map[string][2]float64{"a": {32, 12}, "b": {24, 48}, "c": {40, 100}, "d": {32, 144}} {
		if b := root.ByID(id); b.X != want[0] || b.Y != want[1] {
			t.Errorf("%s at %v,%v, want %v", id, b.X, b.Y, want)
		}
	}
}
