package paint

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

// A viewport painted on its own must equal the same rectangle cut from the
// whole page, including an image that is only partly visible.
func TestViewportMatchesFullPage(t *testing.T) {
	doc, err := dom.ParseString(`<body style="margin:0;background:#fff">
		<div style="height:30px;background:#336699;border:3px solid #000">top</div>
		<img id="i" style="width:64px;height:64px">
		<p>some text that wraps across the viewport edge</p>
		<div style="height:200px;background:#993366">bottom</div>
	</body>`)
	if err != nil {
		t.Fatal(err)
	}
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = byte(i * 7)
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x * 30), uint8(y * 30), 128, 255})
		}
	}
	order := 0
	styles := css.Apply(doc, css.Parse(css.UserAgent, css.OriginUA, &order))
	root := layout.Layout(doc, styles, map[*dom.Node]image.Image{doc.ByID("i"): src}, skia.NewFonts(), 160)
	full := Paint(root, 160)

	for _, top := range []int{0, 17, 50, 61, 90} {
		view := image.NewNRGBA(image.Rect(0, top, 160, top+40))
		PaintInto(view, root)
		want := full.SubImage(view.Rect).(*image.NRGBA)
		for y := view.Rect.Min.Y; y < view.Rect.Max.Y && y < full.Rect.Max.Y; y++ {
			got := view.Pix[view.PixOffset(0, y):view.PixOffset(160, y)]
			exp := want.Pix[want.PixOffset(0, y):want.PixOffset(160, y)]
			if !bytes.Equal(got, exp) {
				t.Fatalf("viewport at %d differs from the full page on row %d", top, y)
			}
		}
	}
}
