package layout

import (
	"testing"

	"godeep/pkg/web/raster"
)

// A set height holds whatever is inside, except where there would be no other
// way to reach the content.
func TestSetHeight(t *testing.T) {
	const tall = `<div style="height:200px"></div>`
	for _, c := range []struct {
		name, html string
		want       float64
	}{
		{"visible", `<div id=t style="height:90px">` + tall + `</div>`, 90},
		{"hidden", `<div id=t style="height:90px;overflow:hidden">` + tall + `</div>`, 90},
		{"zero", `<div id=t style="height:0">` + tall + `</div>`, 0},
		{"border-box", `<div id=t style="height:90px;padding:10px;box-sizing:border-box">` + tall + `</div>`, 90},
		{"min-height wins", `<div id=t style="height:90px;min-height:120px;max-height:100px">` + tall + `</div>`, 120},
		{"max-height", `<div id=t style="max-height:100px">` + tall + `</div>`, 100},
		{"flex", `<div id=t style="height:90px;display:flex">` + tall + `</div>`, 90},
		{"scrolls", `<div id=t style="height:90px;overflow-y:auto;overflow-x:hidden">` + tall + `</div>`, 200},
		{"around what scrolls", `<div id=t style="height:90px;overflow:hidden"><div style="height:100%;overflow:auto">` + tall + `</div></div>`, 200},
		{"scrolls sideways", `<div id=t style="height:90px;overflow-x:auto">` + tall + `</div>`, 90},
		{"scrolling turned off", `<style>#t{overflow:auto}</style><div id=t style="height:90px;overflow:hidden">` + tall + `</div>`, 90},
		{"table", `<table id=t style="height:90px;border-spacing:0"><td style="padding:0">` + tall + `</table>`, 200},
		{"aspect ratio", `<div id=t style="width:160px;aspect-ratio:16/9">` + tall + `</div>`, 200},
		{"aspect ratio, hidden", `<div id=t style="width:160px;aspect-ratio:16/9;overflow:hidden">` + tall + `</div>`, 90},
	} {
		doc, styles := styled(t, `<!doctype html><body style="margin:0">`+c.html+`<p id=after style="margin:0">x`)
		root := Layout(doc, styles, nil, skia.NewFonts(), 400)
		b := root.ByID("t")
		if b.H != c.want {
			t.Errorf("%s: %v high, want %v", c.name, b.H, c.want)
		}
		if y := root.ByID("after").Y; y != b.Y+b.H {
			t.Errorf("%s: what follows is at %v, want %v", c.name, y, b.Y+b.H)
		}
	}
}

// What a box hides can't be clicked and doesn't make the page longer.
func TestHiddenContent(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><body style="margin:0"><div style="height:50px;overflow:hidden"><a id=a style="display:block;height:500px">a</a></div><p id=p style="margin:0;height:50px">x`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 400)
	if _, h := root.Extent(); h != 100 {
		t.Errorf("the page is %v high, want 100", h)
	}
	if n := root.HitTest(5, 40, View{}); n == nil || n.Get("id") != "a" {
		t.Errorf("at 40 px: %v, want the link", n)
	}
	if n := root.HitTest(5, 80, View{}); n == nil || n.Get("id") != "p" {
		t.Errorf("at 80 px: %v, want the paragraph", n)
	}
}
