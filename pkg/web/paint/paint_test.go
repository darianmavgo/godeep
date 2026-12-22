package paint

import (
	"image"
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

func TestPaintsBackgroundAndText(t *testing.T) {
	doc, err := dom.ParseString(`<body style="margin:0;background:#112233">
		<div id="box" style="width:80px;height:40px;background:#cc3344;color:#ffffff">Hi</div>
	</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.Apply(doc, rules)
	root := layout.Layout(doc, styles, nil, skia.NewFonts(), 120)
	img := Paint(root, 120)
	if img.Bounds().Dx() < 120 || img.Bounds().Dy() < 40 {
		t.Fatalf("bounds %v", img.Bounds())
	}
	if !hasExact(img, color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}) {
		t.Fatal("page background missing")
	}
	if !hasExact(img, color.NRGBA{R: 0xcc, G: 0x33, B: 0x44, A: 255}) {
		t.Fatal("box background missing")
	}
	if !hasDarkText(img) {
		t.Fatal("expected painted glyphs")
	}
}

func hasExact(img *image.NRGBA, c color.NRGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[y*img.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			i := x * 4
			if row[i] == c.R && row[i+1] == c.G && row[i+2] == c.B && row[i+3] == c.A {
				return true
			}
		}
	}
	return false
}

func hasDarkText(img *image.NRGBA) bool {
	// White glyphs on the red box: some pixel is near-white and not the page bg.
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[y*img.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			i := x * 4
			if row[i] > 230 && row[i+1] > 230 && row[i+2] > 230 {
				return true
			}
		}
	}
	return false
}

func TestOverflowHiddenClipsTranslatedChild(t *testing.T) {
	html := `<!doctype html><html><head><style>
		* { box-sizing: border-box; margin: 0; padding: 0; }
		body { background: #ffffff; }
		#clip { margin-left: 100px; width: 100px; height: 100px; overflow: hidden; background: #ffffff; }
		#shifted { width: 100px; height: 100px; background: #ff0000; transform: translateX(-100%); }
	</style></head><body><div id="clip"><div id="shifted"></div></div></body></html>`
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	rules = append(rules, css.Parse(doc.First("style").TextContent(), css.OriginAuthor, &order)...)
	styles := css.Apply(doc, rules)
	root := layout.Layout(doc, styles, nil, skia.NewFonts(), 300)
	img := Paint(root, 300)
	// #shifted moved to x=0..100, which is outside #clip (x=100..200, overflow:hidden).
	// Pixel at (50, 50) must stay white, not red.
	c := img.NRGBAAt(50, 50)
	if c.R != 255 || c.G != 255 || c.B != 255 {
		t.Fatalf("expected clipped child outside overflow:hidden not to paint at (50,50), got %+v", c)
	}
}

func TestPaintBackgroundImage(t *testing.T) {
	doc, err := dom.ParseString(`<body style="margin:0;background:#ffffff">
		<div id="arrow" style="width:16px;height:16px;background:url('tri.svg') no-repeat"></div>
	</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.Apply(doc, rules)
	bg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			bg.SetNRGBA(x, y, color.NRGBA{R: 0x22, G: 0xaa, B: 0x44, A: 0xff})
		}
	}
	replaced := map[*dom.Node]image.Image{doc.ByID("arrow"): bg}
	root := layout.Layout(doc, styles, replaced, skia.NewFonts(), 100)
	img := Paint(root, 100)
	c := img.NRGBAAt(8, 8)
	if c.R != 0x22 || c.G != 0xaa || c.B != 0x44 {
		t.Fatalf("expected background-image green pixel at (8,8), got %+v", c)
	}
}

func TestPaintMaskImage(t *testing.T) {
	doc, err := dom.ParseString(`<body style="margin:0;background:#ffffff">
		<div id="ico" style="width:16px;height:16px;background-color:#202122;-webkit-mask-image:url('icon.svg')"></div>
	</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.Apply(doc, rules)
	node := doc.ByID("ico")
	st := styles[node]
	if st.MaskImage != "icon.svg" {
		t.Fatalf("MaskImage = %q, want icon.svg", st.MaskImage)
	}
	// Create a mask that is opaque only in the center 8x8 square.
	mask := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 4; y < 12; y++ {
		for x := 4; x < 12; x++ {
			mask.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0xff})
		}
	}
	st.MaskImg = mask
	root := layout.Layout(doc, styles, nil, skia.NewFonts(), 100)
	img := Paint(root, 100)
	// Center pixel (8,8) should be tinted with background-color #202122.
	if c := img.NRGBAAt(8, 8); c.R != 0x20 || c.G != 0x21 || c.B != 0x22 {
		t.Fatalf("masked center pixel = %+v, want #202122", c)
	}
	// Corner pixel (1,1) is outside the mask so it must stay page background white (not solid #202122 square).
	if c := img.NRGBAAt(1, 1); c.R != 0xff || c.G != 0xff || c.B != 0xff {
		t.Fatalf("unmasked corner pixel = %+v, want white", c)
	}
}
