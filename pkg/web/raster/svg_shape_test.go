package skia

import (
	"image"
	"image/color"
	"testing"
)

// In a box of another shape, an svg is placed as its preserveAspectRatio says.
func TestSVGInABoxOfAnotherShape(t *testing.T) {
	for _, c := range []struct {
		par                string
		box, want          image.Point
		x0, y0, wide, high int
	}{
		{"", image.Pt(12, 24), image.Pt(12, 24), 0, 6, 12, 12},
		{"xMinYMin meet", image.Pt(48, 24), image.Pt(48, 24), 0, 0, 24, 24},
		{"xMaxYMid", image.Pt(48, 24), image.Pt(48, 24), 24, 0, 24, 24},
		{"none", image.Pt(48, 24), image.Pt(48, 24), 0, 0, 48, 24},
		{"xMidYMid slice", image.Pt(48, 24), image.Pt(48, 24), 0, 0, 48, 24},
	} {
		s, err := NewSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" preserveAspectRatio="`+c.par+`"><circle cx="12" cy="12" r="12"/></svg>`), color.NRGBA{A: 255}, 24, 24)
		if err != nil {
			t.Fatal(err)
		}
		img := s.at(c.box)
		if img.Bounds().Size() != c.want {
			t.Errorf("%q: drawn at %v, want %v", c.par, img.Bounds().Size(), c.want)
			continue
		}
		var got image.Rectangle
		for y := range c.want.Y {
			for x := range c.want.X {
				if _, _, _, a := img.At(x, y).RGBA(); a > 0x4000 {
					got = got.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if want := image.Rect(c.x0, c.y0, c.x0+c.wide, c.y0+c.high); got != want {
			t.Errorf("%q: the circle covers %v, want %v", c.par, got, want)
		}
	}
}

// A picture without a viewBox is scaled as a whole when it is an image.
func TestSVGImageWithoutViewBox(t *testing.T) {
	img, _, err := Decode([]byte(`<svg width="200" height="100" xmlns="http://www.w3.org/2000/svg"><rect x="100" width="100" height="100" fill="#f00"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	half := img.(*SVG).Unboxed(image.Pt(100, 50), 1)
	if s, ok := half.(*SVG); ok {
		half = s.at(image.Pt(100, 50))
	}
	if got := half.Bounds().Size(); got != image.Pt(100, 50) {
		t.Fatalf("it is %v", got)
	}
	_, _, _, left := half.At(25, 25).RGBA()
	_, _, _, right := half.At(75, 25).RGBA()
	if left != 0 || right != 0xffff {
		t.Errorf("left %x, right %x", left, right)
	}
}

// A picture that says its size and has no viewBox is stretched, whatever it says
// about its shape. One with a viewBox keeps it.
func TestSVGPictureStretched(t *testing.T) {
	for _, c := range []struct {
		attrs string
		top   uint8
	}{
		{``, 255}, {`preserveAspectRatio="xMidYMid meet"`, 255}, {`viewBox="0 0 40 20"`, 0}, {`viewBox="0 0 40 20" preserveAspectRatio="none"`, 255},
	} {
		img, _, err := Decode([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" ` + c.attrs + `><rect width="40" height="20" fill="red"/></svg>`))
		if err != nil {
			t.Fatal(err)
		}
		s, ok := img.(*SVG)
		if !ok {
			t.Fatalf("%T", img)
		}
		if got := color.NRGBAModel.Convert(s.at(image.Pt(160, 100)).At(80, 3)).(color.NRGBA).A; got != c.top {
			t.Errorf("%s: %d at the top, want %d", c.attrs, got, c.top)
		}
	}
}

// A mask or a clip path counts from what uses it, not from the groups it is in, and what
// cuts those groups does not cut it.
func TestCutsInMovedGroups(t *testing.T) {
	for _, how := range []string{"mask", "clipPath"} {
		use := map[string]string{"mask": "mask", "clipPath": "clip-path"}[how]
		img, _, err := DecodeSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40"><defs><rect id="r" width="10" height="10"/></defs>
<g transform="translate(20 20)"><` + how + ` id="a" fill="#fff"><use href="#r"/></` + how + `><g ` + use + `="url(#a)"><rect width="20" height="20" fill="#00f"/>
<g transform="translate(5 0)"><` + how + ` id="b" fill="#fff"><use href="#r"/></` + how + `><g ` + use + `="url(#b)"><rect x="-5" width="20" height="20" fill="#f00"/></g></g></g></g></svg>`))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			x, y    int
			r, b, a uint32
		}{{22, 25, 0, 0xffff, 0xffff}, {27, 25, 0xffff, 0, 0xffff}, {32, 25, 0, 0, 0}, {27, 32, 0, 0, 0}} {
			if r, _, b, a := img.At(c.x, c.y).RGBA(); r != c.r || b != c.b || a != c.a {
				t.Errorf("%s: %d,%d is %x %x %x", how, c.x, c.y, r, b, a)
			}
		}
	}
}
