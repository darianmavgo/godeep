package content_test

import (
	"image"
	"image/color"
	"testing"

	"godeep/pkg/web/content"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// TestAnonymousBoxPaintsNoBox: the text beside a block is in an anonymous
// box, which must not paint its parent's translucent background, shadow or
// opacity a second time.
func TestAnonymousBoxPaintsNoBox(t *testing.T) {
	p, err := content.LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;background:#fff}
		#a{width:200px;background:rgba(0,0,0,0.5);opacity:0.5;box-shadow:0 0 0 4px #000}
		#b{height:20px}</style><div id="a">text<div id="b"></div></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	p.RenderViewport(img, 1, nil)
	text, below := img.NRGBAAt(190, 6), img.NRGBAAt(190, 30)
	if text != below || text == (color.NRGBA{255, 255, 255, 255}) {
		t.Errorf("behind the text %v, below it %v", text, below)
	}
}

func TestSVGEdgesAndDensity(t *testing.T) {
	s, err := skia.NewSVG([]byte(`<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="8"/></svg>`), color.NRGBA{A: 255}, 20, 20)
	if err != nil {
		t.Fatal(err)
	}
	partly := func(img *image.NRGBA) (n int) {
		for i := 3; i < len(img.Pix); i += 4 {
			if a := img.Pix[i]; a > 0 && a < 255 && (a != 127) {
				n++
			}
		}
		return n
	}
	if n := partly(s.NRGBA); n < 20 {
		t.Errorf("a circle has %d partly covered pixels", n)
	}
	// Drawn at twice the size it is drawn anew, not stretched.
	big := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	skia.DrawImage(big, big.Bounds(), s)
	fresh, err := skia.NewSVG([]byte(`<svg viewBox="0 0 20 20"><circle cx="10" cy="10" r="8"/></svg>`), color.NRGBA{A: 255}, 40, 40)
	if err != nil {
		t.Fatal(err)
	}
	diff := 0
	for i := range big.Pix {
		if d := int(big.Pix[i]) - int(fresh.Pix[i]); (d > 2 || d < -2) && i%4 == 3 {
			diff++
		}
	}
	if diff > 0 {
		t.Errorf("%d pixels differ from the same svg drawn at 40 px", diff)
	}
}

// TestTextInFlexBoxIsNotCutToItsLine: the anonymous item around the text of a
// flex box that hides what overflows doesn't hide anything itself, so letters
// may be taller than their line, up to the edge of the flex box.
func TestTextInFlexBoxIsNotCutToItsLine(t *testing.T) {
	low := func(overflow string) (n int) {
		p, err := content.LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;background:#fff}
			a{display:flex;overflow:`+overflow+`;padding:20px;font:30px/10px Go Mono}</style><a>ggg</a>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 200, 60))
		p.RenderViewport(img, 1, nil)
		for y := 31; y < 50; y++ {
			for x := range 200 {
				if img.NRGBAAt(x, y).R < 128 {
					n++
				}
			}
		}
		return n
	}
	if hidden, visible := low("hidden"), low("visible"); visible == 0 || hidden != visible {
		t.Errorf("%d dark pixels below the line with overflow:hidden, %d with visible", hidden, visible)
	}
}
