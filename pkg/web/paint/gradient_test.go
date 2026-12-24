package paint

import (
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// The colors of backgrounds of 100 by 60 where the picture is flat, as Chrome
// has them.
func TestBackgroundLayers(t *testing.T) {
	const red, blue, white, green = "ff0000", "0000ff", "ffffff", "00aa00"
	for _, c := range []struct {
		css  string
		at   [3][2]int
		want [3]string
	}{
		{"background:linear-gradient(red 20px,blue 20px)", [3][2]int{{50, 10}, {50, 30}, {50, 55}}, [3]string{red, blue, blue}},
		{"background:linear-gradient(90deg,red 0 25%,blue 0 50%,#0a0 0)", [3][2]int{{10, 30}, {40, 30}, {80, 30}}, [3]string{red, blue, green}},
		{"background:repeating-linear-gradient(90deg,red 0 10px,blue 10px 20px)", [3][2]int{{5, 5}, {15, 5}, {85, 5}}, [3]string{red, blue, red}},
		{"background:radial-gradient(circle 10px at 20px 20px,red 99%,blue 0)", [3][2]int{{20, 20}, {28, 20}, {33, 20}}, [3]string{red, red, blue}},
		{"background:radial-gradient(closest-side,red 90%,transparent 0)", [3][2]int{{8, 30}, {2, 30}, {50, 2}}, [3]string{red, white, white}},
		{"background:conic-gradient(red 25%,blue 0 50%,#0a0 0)", [3][2]int{{75, 10}, {75, 50}, {25, 30}}, [3]string{red, blue, green}},
		{"background:conic-gradient(from 90deg at 0 0,red 45deg,blue 0)", [3][2]int{{50, 10}, {10, 50}, {90, 55}}, [3]string{red, blue, red}},
		{"background:repeating-conic-gradient(red 0 25%,blue 0 50%) 0 0/20px 20px", [3][2]int{{15, 5}, {5, 5}, {95, 45}}, [3]string{red, blue, red}},
		{"background-image:linear-gradient(red 2px,transparent 2px),linear-gradient(90deg,blue 2px,transparent 2px);background-size:20px 20px", [3][2]int{{50, 21}, {61, 30}, {50, 30}}, [3]string{red, blue, white}},
		{"background:linear-gradient(red,red) 0 0/50px 10px no-repeat,linear-gradient(blue,blue) 100% 100%/50px 10px no-repeat,#0a0", [3][2]int{{10, 5}, {90, 55}, {90, 5}}, [3]string{red, blue, green}},
		{"box-sizing:border-box;border:10px solid transparent;background:linear-gradient(red,red) padding-box,linear-gradient(blue,blue) border-box", [3][2]int{{50, 30}, {5, 30}, {50, 55}}, [3]string{red, blue, blue}},
		{"box-sizing:border-box;padding:10px;background:#0a0;background-clip:content-box", [3][2]int{{50, 30}, {5, 30}, {50, 55}}, [3]string{green, white, white}},
		{"color:red;background:linear-gradient(currentcolor,currentcolor)", [3][2]int{{50, 30}, {5, 30}, {50, 55}}, [3]string{red, red, red}},
		{"background:linear-gradient(red,blue) text", [3][2]int{{50, 30}, {5, 30}, {50, 55}}, [3]string{white, white, white}},
		{"background:linear-gradient(red,nonsense)", [3][2]int{{50, 30}, {5, 30}, {50, 55}}, [3]string{white, white, white}},
	} {
		doc, err := dom.ParseString(`<!DOCTYPE html><body style="margin:0"><div style="width:100px;height:60px;` + c.css + `"></div>`)
		if err != nil {
			t.Fatal(err)
		}
		order := 0
		styles := css.Apply(doc, css.Parse(css.UserAgent, css.OriginUA, &order))
		img := Paint(layout.Layout(doc, styles, nil, skia.NewFonts(), 100), 100)
		for i, at := range c.at {
			p := img.NRGBAAt(at[0], at[1])
			const hex = "0123456789abcdef"
			got := ""
			for _, v := range []uint8{p.R, p.G, p.B} {
				got += string(hex[v>>4]) + string(hex[v&15])
			}
			if got != c.want[i] {
				t.Errorf("%s: at %v %s, want %s", c.css, at, got, c.want[i])
			}
		}
	}
}

// Text that shows the background has its colors and no box behind it.
func TestBackgroundInText(t *testing.T) {
	doc, err := dom.ParseString(`<!DOCTYPE html><body style="margin:0"><div style="width:200px;font:bold 50px Arial;background:linear-gradient(red,red) text;-webkit-text-fill-color:transparent">HHHH</div>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	styles := css.Apply(doc, css.Parse(css.UserAgent, css.OriginUA, &order))
	img := Paint(layout.Layout(doc, styles, nil, skia.NewFonts(), 200), 200)
	reds, whites := 0, 0
	for i := 0; i+3 < len(img.Pix); i += 4 {
		switch [3]uint8(img.Pix[i : i+3]) {
		case [3]uint8{255, 0, 0}:
			reds++
		case [3]uint8{255, 255, 255}:
			whites++
		}
	}
	if reds < 500 || whites < 2*reds {
		t.Errorf("%d red and %d white pixels", reds, whites)
	}
}
