package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// The places and sizes are Chrome's.
func TestAbsolute(t *testing.T) {
	const kid = `<div style="width:40px;height:20px"></div>`
	for _, c := range []struct {
		html       string
		x, y, w, h float64
	}{
		{`<div id=t class=a style="right:0;bottom:0;margin:8px">` + kid + `</div>`, 152, 72, 40, 20},
		{`<div id=t class=a style="inset:0;margin:auto;width:40px;height:20px"></div>`, 80, 40, 40, 20},
		{`<div id=t class=a style="left:20px;right:0;margin:0 auto;width:40px">` + kid + `</div>`, 90, 0, 40, 20},
		{`<div id=t class=a style="inset:0;margin:10px"></div>`, 10, 10, 180, 80},
		{`<div class=a style="inset:0;display:flex;align-items:center;justify-content:center"><div id=t>` + kid + `</div></div>`, 80, 40, 40, 20},
		{`<div class=a style="inset:0;display:grid;place-items:center"><div id=t>` + kid + `</div></div>`, 80, 40, 40, 20},
		{`<div class=a style="inset:0;display:flex;flex-direction:column;justify-content:flex-end"><div id=t>` + kid + `</div></div>`, 0, 80, 200, 20},
		{`<div id=t class=a style="inset:10px;padding:5px;border:1px solid"></div>`, 10, 10, 180, 80},
		{`<div id=t class=a style="inset:0;max-height:50px"></div>`, 0, 0, 200, 50},
		{`<div id=t class=a style="left:50%;top:50%;transform:translate(-50%,-50%)">` + kid + `</div>`, 80, 40, 40, 20},
		{`<div id=t class=a style="top:0;height:50%;aspect-ratio:2"></div>`, 0, 0, 100, 50},
		// With no offsets it stays where the flow would have put it.
		{`<div style="height:15px"></div><div id=t class=a>` + kid + `</div>`, 0, 15, 40, 20},
		{`<b class=k></b><span id=t class=a><b class=k></b></span>`, 40, 0, 40, 20},
		{`<div style="display:flex;height:60px;align-items:center;justify-content:center"><div id=t class=a>` + kid + `</div></div>`, 80, 20, 40, 20},
		// It takes no room on the line.
		{`<b class=k></b><span class=a style="top:0">out</span><b id=t class=k></b>`, 40, 0, 40, 20},
		// The box it is placed in is above its parent, or is made higher later.
		{`<div style="padding:30px 0 0 30px"><div id=t class=a style="bottom:0;right:0;width:10px;height:5px"></div></div>`, 190, 95, 10, 5},
		{`<div style="display:flex;height:50px"><div style="position:relative;width:60px"><div id=t class=a style="bottom:0;right:0;width:10px;height:5px"></div></div></div>`, 50, 45, 10, 5},
		{`<div style="display:grid;grid-template-columns:1fr 1fr"><div style="height:50px"></div><div style="position:relative"><div id=t class=a style="inset:0"></div></div></div>`, 100, 0, 100, 50},
		{`<b class=k></b><span style="display:inline-block"><b class=k></b><span id=t class=a style="top:0;right:0;width:10px;height:5px"></span></span>`, 190, 0, 10, 5},
		{`<span style="display:inline-block;position:relative;margin-left:30px"><b class=k></b><span id=t class=a style="top:0;right:0;width:10px;height:5px"></span></span>`, 60, 0, 10, 5},
		{`<div style="transform:translateX(5px);height:40px"><div id=t style="position:fixed;inset:0"></div></div>`, 5, 0, 200, 40},
		{`<div style="height:40px"><div id=t style="position:fixed;top:3px;left:4px;width:5px;height:6px"></div></div>`, 4, 3, 5, 6},
	} {
		doc, styles := styled(t, `<!doctype html><style>body{margin:0;font:14px/20px Arial}.p{position:relative;width:200px;height:100px}.a{position:absolute}.k{display:inline-block;width:40px;height:20px}</style><div class=p>`+c.html+`</div>`)
		b := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("t")
		if b == nil {
			t.Errorf("%s: no box", c.html)
		} else if b.X != c.x || b.Y != c.y || b.W != c.w || b.H != c.h {
			t.Errorf("%s: at %v, %v, %v by %v, want %v, %v, %v by %v", c.html, b.X, b.Y, b.W, b.H, c.x, c.y, c.w, c.h)
		}
	}
}

// What is held in a box that is laid out again and again is laid out no more
// often than the box.
func TestAbsoluteInDeepFlex(t *testing.T) {
	html, end := "", ""
	for range 14 {
		html += `<div style="display:flex;position:relative"><div style="flex:1">`
		end += `<div class=a style="position:absolute;bottom:0">x</div></div></div>`
	}
	doc, styles := styled(t, `<!doctype html>`+html+`<i id=t>x</i>`+end)
	if Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("t") == nil {
		t.Error("no box")
	}
}
