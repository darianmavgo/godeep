package paint

import (
	"image"
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

func painted(t *testing.T, html string) *image.NRGBA {
	t.Helper()
	doc, err := dom.ParseString(`<!doctype html><style>body{margin:0} div{width:40px;height:40px;position:absolute;left:20px;top:20px;box-sizing:border-box} i{display:block;width:20px;height:40px;background:#00f}</style>` + html)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := append(css.Parse(css.UserAgent, css.OriginUA, &order), css.Parse(doc.First("style").TextContent(), css.OriginAuthor, &order)...)
	root := layout.Layout(doc, css.Apply(doc, rules), nil, skia.NewFonts(), 100)
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	PaintInto(img, root)
	return img
}

// Colors at points, as Chrome shows them.
func TestEffects(t *testing.T) {
	type at struct {
		x, y int
		c    color.NRGBA
	}
	white, red, blue := color.NRGBA{255, 255, 255, 255}, color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	for _, c := range []struct {
		name, html string
		want       []at
	}{
		{"invert", `<div style="background:#f00;filter:invert(1)"></div>`, []at{{40, 40, color.NRGBA{0, 255, 255, 255}}, {10, 10, white}}},
		{"filter over all in it", `<div style="background:#f00;filter:brightness(0)"><i></i></div>`, []at{{30, 40, color.NRGBA{0, 0, 0, 255}}, {50, 40, color.NRGBA{0, 0, 0, 255}}}},
		{"opacity of a group", `<div style="background:#f00;opacity:.5"><i></i></div>`, []at{{30, 40, color.NRGBA{128, 128, 255, 255}}, {50, 40, color.NRGBA{255, 128, 128, 255}}}},
		{"drop shadow", `<div style="background:#f00;filter:drop-shadow(30px 0 0 #00f)"></div>`, []at{{40, 40, red}, {80, 40, blue}, {95, 40, white}}},
		{"unknown filter", `<div style="background:#f00;filter:what(1)"></div>`, []at{{40, 40, red}}},
		{"outline", `<div style="background:#f00;outline:4px solid #00f;outline-offset:2px"></div>`, []at{{40, 40, red}, {40, 19, white}, {40, 16, blue}, {40, 12, white}}},
		{"turned", `<div style="background:linear-gradient(#f00 50%,#00f 50%);transform:rotate(90deg)"></div>`, []at{{50, 40, red}, {30, 40, blue}}},
		{"mirrored", `<div style="background:#f00;transform:scaleX(-1)"><i></i></div>`, []at{{30, 40, red}, {50, 40, blue}}},
		{"backdrop", `<div style="background:#f00"></div><div style="backdrop-filter:invert(1);height:20px"></div>`, []at{{40, 30, color.NRGBA{0, 255, 255, 255}}, {40, 50, red}}},
		{"one round corner", `<div style="background:#f00;border-bottom-left-radius:40px"></div>`, []at{{21, 21, red}, {58, 58, red}, {29, 50, white}}},
	} {
		img := painted(t, c.html)
		for _, w := range c.want {
			got := img.NRGBAAt(w.x, w.y)
			for _, d := range [3]int{int(got.R) - int(w.c.R), int(got.G) - int(w.c.G), int(got.B) - int(w.c.B)} {
				if d < -2 || d > 2 {
					t.Errorf("%s: %v at %d,%d, want %v", c.name, got, w.x, w.y, w.c)
					break
				}
			}
		}
	}
	// Blurred, an edge fades over about three times its deviation to each side.
	img := painted(t, `<div style="background:#000;filter:blur(4px)"></div>`)
	if a, b, far := img.NRGBAAt(20, 40).R, img.NRGBAAt(26, 40).R, img.NRGBAAt(4, 40).R; a < 110 || a > 145 || b >= a || far != 255 {
		t.Errorf("blur: %d at the edge, %d inside, %d far away", a, b, far)
	}
}

// How dark a black box is behind each mask, as in Chrome.
func TestMasks(t *testing.T) {
	icon := image.NewNRGBA(image.Rect(0, 0, 10, 10)) // its left half lets through
	for y := range 10 {
		for x := range 5 {
			icon.SetNRGBA(x, y, color.NRGBA{A: 255})
		}
	}
	for _, c := range []struct {
		css  string
		want [4]uint8 // at 2, 7, 12 and 37 along the middle
	}{
		{`mask:url(i)`, [4]uint8{0, 255, 0, 255}},
		{`mask:url(i) no-repeat`, [4]uint8{0, 255, 255, 255}},
		{`-webkit-mask-image:url(i);mask-size:40px 40px`, [4]uint8{0, 0, 0, 255}},
		{`mask:url(i) no-repeat right`, [4]uint8{255, 255, 255, 255}},
		{`mask-image:linear-gradient(to right,#000 25%,transparent 25%)`, [4]uint8{0, 0, 255, 255}},
		{`mask:none`, [4]uint8{0, 0, 0, 0}},
	} {
		doc, err := dom.ParseString(`<body style="margin:0"><div id=m style="width:40px;height:40px;background:#000;` + c.css + `"></div>`)
		if err != nil {
			t.Fatal(err)
		}
		order := 0
		styles := css.Apply(doc, css.Parse(css.UserAgent, css.OriginUA, &order))
		for i := range styles[doc.ByID("m")].Masks {
			styles[doc.ByID("m")].Masks[i].Img = icon
		}
		img := Paint(layout.Layout(doc, styles, nil, skia.NewFonts(), 100), 100)
		for i, x := range [4]int{2, 7, 12, 37} {
			if got := img.NRGBAAt(x, 5).R; got != c.want[i] {
				t.Errorf("%s: at %d %d, want %d", c.css, x, got, c.want[i])
			}
		}
	}
}
