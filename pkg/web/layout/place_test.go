package layout

import (
	"fmt"
	"math"
	"testing"

	skia "godeep/pkg/web/raster"
)

// Chrome places the same pages like this, but for the width and height of a character
// ("Go Mono" at 10px: 6.0009765625 by 11 px).
func TestPlaces(t *testing.T) {
	const ch = 6.0009765625
	for _, c := range []struct {
		name, html string
		want       map[string][4]float64
	}{
		{"content widths", `<div id=a style="width:fit-content">ab cd</div><div id=b style="width:max-content;padding:3px">ab cd</div><div id=c style="width:min-content">ab cde</div>`,
			map[string][4]float64{"a": {0, 0, 5 * ch, 20}, "b": {0, 20, 5*ch + 6, 26}, "c": {0, 46, 3 * ch, 40}}},
		{"an svg with only a viewBox takes the room there is", `<div style="width:40px"><svg id=a viewBox="0 0 20 10" style="display:block"></svg></div>`,
			map[string][4]float64{"a": {0, 0, 40, 20}}},
		{"nowrap spaces at the end", `<div style="display:flex"><span id=a style="white-space:nowrap"> <a style="display:inline-block"> ab </a> </span></div>`,
			map[string][4]float64{"a": {0, 0, 2 * ch, 20}}},
		{"a baseline", `<div id=f style="display:flex;align-items:baseline"><b id=a style="line-height:30px">x</b><b id=b>y</b><b id=c style="height:9px;width:5px"></b></div>`,
			map[string][4]float64{"a": {0, 0, ch, 30}, "b": {ch, 5, ch, 20}, "c": {2 * ch, 9, 5, 9}}},
		{"a grid item with a height in percent", `<div style="display:grid;grid-template-columns:50px 50px"><a id=a style="height:100%">x</a><a id=b style="height:60px"></a></div>`,
			map[string][4]float64{"a": {0, 0, 50, 60}}},
		{"a block in an inline element", `<span id=a>x<i id=b><div style="width:20px;height:10px"></div></i></span>`,
			map[string][4]float64{"b": {0, 20, 100, 10}}},
		{"letter-spacing", `<span id=a style="letter-spacing:2px">abc</span>`,
			map[string][4]float64{"a": {0, 4, 3*ch + 6, 11}}},
		{"scale", `<div id=a style="width:80px;height:10px;transform:scaleX(.5);transform-origin:0 0"><i id=b style="display:block;width:50%;height:4px"></i></div>`,
			map[string][4]float64{"a": {0, 0, 40, 10}, "b": {0, 0, 20, 4}}},
		{"rotate", `<div id=a style="width:80px;height:10px;transform:rotate(90deg)"></div>`,
			map[string][4]float64{"a": {35, -35, 10, 80}}},
		{"translate and scale", `<div id=a style="width:50px;height:10px;transform:translateX(20px) scale(2)"></div>`,
			map[string][4]float64{"a": {-5, -5, 100, 20}}},
		{"a turned picture", `<svg id=a width=40 height=10 style="display:block;rotate:90deg"></svg>`,
			map[string][4]float64{"a": {15, -15, 10, 40}}},
		{"padding from a variable", `<div style="--p:3px 5px"><div id=a style="padding:var(--p)">x</div></div>`,
			map[string][4]float64{"a": {0, 0, 100, 26}}},
	} {
		doc, styles := styled(t, `<!doctype html><body style="margin:0;width:100px;font:10px/20px Go Mono">`+c.html)
		ix := NewIndex(Layout(doc, styles, nil, skia.NewFonts(), 100))
		for id, want := range c.want {
			n := doc.ByID(id)
			x, y, w, h, _ := ix.NodeRect(n)
			x, y, w, h = ix.Turned(n, x, y, w, h)
			got := [4]float64{x, y, w, h}
			for i := range got {
				if math.Abs(got[i]-want[i]) > 0.05 {
					t.Errorf("%s: %s is at %s, want %s", c.name, id, fmt.Sprintf("%.2f", got), fmt.Sprintf("%.2f", want))
					break
				}
			}
		}
	}
}

// An inline element has a rectangle on each line, and those with nothing in
// them don't count for the one around it.
func TestPieces(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><body style="margin:0;width:100px;font:10px/20px Go Mono;white-space:pre-wrap"><b id=a>abc</b><b id=b>

de</b><b id=c>0123456789 0123456789</b>`)
	ix := NewIndex(Layout(doc, styles, nil, skia.NewFonts(), 100))
	if n := len(ix.Pieces(doc.ByID("c"))); n != 2 {
		t.Errorf("%d pieces, want 2", n)
	}
	if x, y, w, h, _ := ix.NodeRect(doc.ByID("b")); x != 0 || y != 44 || w < 12 || w > 12.1 || h != 11 {
		t.Errorf("b is at %v %v, %vx%v", x, y, w, h)
	}
}

// What is under a point is found through a transform.
func TestHitTurned(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><body style="margin:0"><div id=a style="width:80px;height:10px;transform:rotate(90deg);margin:50px 0"></div>`)
	b := Layout(doc, styles, nil, skia.NewFonts(), 100)
	for _, c := range []struct {
		x, y float64
		want bool
	}{{40, 20, true}, {40, 90, true}, {10, 55, false}} {
		n := b.HitTest(c.x, c.y, View{H: 200})
		if got := n != nil && n.Get("id") == "a"; got != c.want {
			t.Errorf("at %v,%v: %v", c.x, c.y, got)
		}
	}
}
