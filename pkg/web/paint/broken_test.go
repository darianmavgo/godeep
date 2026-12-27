package paint

import (
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

func TestBrokenImgEmptyAltDrawsNothing(t *testing.T) {
	silver := color.NRGBA{192, 192, 192, 255}
	bg := color.NRGBA{0x11, 0x22, 0x33, 255}

	render := func(html string) (hasSilver bool, hasNonBg bool) {
		doc, err := dom.ParseString(html)
		if err != nil {
			t.Fatal(err)
		}
		doc.Walk(func(n *dom.Node) {
			if n.Tag == "img" {
				n.State |= dom.Broken
			}
		})
		order := 0
		rules := css.Parse(css.UserAgent, css.OriginUA, &order)
		styles := css.Apply(doc, rules)
		root := layout.Layout(doc, styles, nil, skia.NewFonts(), 120)
		out := Paint(root, 120)
		b := out.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := out.Pix[y*out.Stride:]
			for x := b.Min.X; x < b.Max.X; x++ {
				i := x * 4
				c := color.NRGBA{row[i], row[i+1], row[i+2], row[i+3]}
				if c == silver {
					hasSilver = true
				}
				if c != bg {
					hasNonBg = true
				}
			}
		}
		return hasSilver, hasNonBg
	}

	// YouTube-style placeholder: <img alt="" width="48" height="48"> must not
	// paint a broken-image icon or silver frame when marked Broken.
	if hasSilver, hasNonBg := render(`<body style="margin:0;background:#112233"><img alt="" width="48" height="48"></body>`); hasSilver || hasNonBg {
		t.Fatalf("empty alt broken img painted pixels (silver=%v, nonBg=%v); want none", hasSilver, hasNonBg)
	}

	// Without alt attribute, a fixed-size broken img still draws its silver frame & icon.
	if hasSilver, _ := render(`<body style="margin:0;background:#112233"><img width="48" height="48"></body>`); !hasSilver {
		t.Fatal("broken img without alt attribute did not draw its silver frame")
	}
}
