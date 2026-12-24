package wm

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	webpenc "github.com/deepteams/webp"
)

func TestCoverRect(t *testing.T) {
	for _, c := range []struct {
		src  image.Rectangle
		w, h int
		want image.Rectangle
	}{
		{image.Rect(0, 0, 3840, 2160), 1920, 1080, image.Rect(0, 0, 3840, 2160)},   // same shape
		{image.Rect(0, 0, 3840, 2160), 1000, 1000, image.Rect(840, 0, 3000, 2160)}, // square screen: crop the sides
		{image.Rect(0, 0, 1000, 1000), 2000, 1000, image.Rect(0, 250, 1000, 750)},  // wide screen: crop top and bottom
		{image.Rect(10, 20, 110, 220), 100, 100, image.Rect(10, 70, 110, 170)},     // offset bounds
		{image.Rect(0, 0, 1, 1), 3456, 2234, image.Rect(0, 0, 1, 1)},
		{image.Rect(0, 0, 0, 5), 10, 10, image.Rectangle{}},
		{image.Rect(0, 0, 5, 5), 0, 10, image.Rectangle{}},
	} {
		if got := CoverRect(c.src, c.w, c.h); got != c.want {
			t.Errorf("CoverRect(%v, %d, %d) = %v, want %v", c.src, c.w, c.h, got, c.want)
		}
	}
}

func TestCoverBGRX(t *testing.T) {
	// Left half red, right half blue: on a screen as wide as it is, the
	// left column is red and the right one blue, packed B, G, R, X.
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			c := color.NRGBA{0xff, 0, 0, 0xff}
			if x >= 20 {
				c = color.NRGBA{0, 0, 0xff, 0xff}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	buf := CoverBGRX(src, 8, 4)
	if len(buf) != 8*4*4 {
		t.Fatalf("len %d", len(buf))
	}
	px := func(x, y int) []byte { return buf[y*32+x*4 : y*32+x*4+4] }
	if p := px(0, 2); !bytes.Equal(p, []byte{0, 0, 0xff, 0xff}) {
		t.Errorf("left %v, want red as BGRX", p)
	}
	if p := px(7, 2); !bytes.Equal(p, []byte{0xff, 0, 0, 0xff}) {
		t.Errorf("right %v, want blue as BGRX", p)
	}
	if CoverBGRX(nil, 8, 4) != nil || CoverBGRX(src, 0, 4) != nil {
		t.Error("nil picture or empty screen gave pixels")
	}
}

func TestCompositeAndContainZoomTransparency(t *testing.T) {
	// Left half transparent, right half opaque green.
	src := image.NewNRGBA(image.Rect(0, 0, 20, 10))
	for y := 0; y < 10; y++ {
		for x := 10; x < 20; x++ {
			src.SetNRGBA(x, y, color.NRGBA{0x00, 0xff, 0x00, 0xff})
		}
	}
	bg := color.RGBA{0x2b, 0x2d, 0x31, 0xff}
	wantBG := []byte{bg.B, bg.G, bg.R, 0xff}
	wantGreen := []byte{0x00, 0xff, 0x00, 0xff}

	buf := CompositeBGRX(src, 20, 10, bg, bg)
	px := func(b []byte, w, x, y int) []byte { return b[y*w*4+x*4 : y*w*4+x*4+4] }
	if got := px(buf, 20, 2, 5); !bytes.Equal(got, wantBG) {
		t.Errorf("transparent side = %v, want bg %v", got, wantBG)
	}
	if got := px(buf, 20, 17, 5); !bytes.Equal(got, wantGreen) {
		t.Errorf("opaque side = %v, want green %v", got, wantGreen)
	}

	// Zoom 0.5 on 40x20: scaled image occupies x=[10..30), y=[5..15),
	// with right half of that (x=[20..30)) opaque green and margins pure bg.
	zbuf := ContainZoomBGRX(src, 40, 20, bg, bg, 0.5)
	if got := px(zbuf, 40, 2, 2); !bytes.Equal(got, wantBG) {
		t.Errorf("zoom margin = %v, want bg %v", got, wantBG)
	}
	if got := px(zbuf, 40, 13, 10); !bytes.Equal(got, wantBG) {
		t.Errorf("zoom transparent half = %v, want bg %v", got, wantBG)
	}
	if got := px(zbuf, 40, 26, 10); !bytes.Equal(got, wantGreen) {
		t.Errorf("zoom opaque half = %v, want green %v", got, wantGreen)
	}
}

func TestDecodePicture(t *testing.T) {
	var b bytes.Buffer
	if err := webpenc.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 3, 2)), &webpenc.EncoderOptions{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	img, err := DecodePicture(b.Bytes())
	if err != nil || img.Bounds().Dx() != 3 || img.Bounds().Dy() != 2 {
		t.Fatalf("decode: %v %v", img, err)
	}
	if _, err := DecodePicture([]byte("not a picture")); err == nil {
		t.Fatal("garbage decoded")
	}
	b.Reset()
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	if img, err := DecodePicture(b.Bytes()); err != nil || img.Bounds().Dx() != 3 {
		t.Fatalf("PNG: %v %v", img, err)
	}
}

func TestRenditionBounds(t *testing.T) {
	scr := image.Pt(3456, 2234)
	for _, c := range []struct {
		w, h int
		want image.Point
		ok   bool
	}{
		{8192, 4608, image.Pt(3972, 2234), true}, // wider than the screen: height binds
		{6336, 2688, image.Pt(5266, 2234), true},
		{4000, 4000, image.Pt(3456, 3456), true}, // square: width binds
		{3840, 2160, image.Point{}, false},       // can't shrink: 2160 < 2234
		{2560, 1440, image.Point{}, false},
		{0, 10, image.Point{}, false},
	} {
		got, ok := RenditionBounds(c.w, c.h, scr)
		if got != c.want || ok != c.ok {
			t.Errorf("RenditionBounds(%d, %d) = %v %v, want %v %v", c.w, c.h, got, ok, c.want, c.ok)
		}
		if ok && (got.X < scr.X || got.Y < scr.Y) {
			t.Errorf("%v doesn't cover %v", got, scr)
		}
	}
	for in, want := range map[string]string{"0-liftoff.webp": "0-liftoff.screen.webp", "6-oma-cityscape.jpg": "6-oma-cityscape.screen.webp", "noext": "noext.screen.webp"} {
		if got := RenditionName(in); got != want {
			t.Errorf("RenditionName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRendition(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 80, 40))
	for i := range src.Pix {
		src.Pix[i] = 0xff
	}
	r := Rendition(src, image.Pt(20, 10))
	if r == nil || r.Bounds() != image.Rect(0, 0, 20, 10) {
		t.Fatalf("rendition %v", r)
	}
	if r.Pix[0] != 0xff || r.Pix[len(r.Pix)-1] != 0xff {
		t.Error("white picture didn't stay white")
	}
	if Rendition(src, image.Pt(100, 100)) != nil {
		t.Error("rendition of a picture smaller than the screen")
	}
}

// A lossy WebP wallpaper has its full colors: white is white, not gray.
func TestDecodePictureLossyWebPColors(t *testing.T) {
	want := []color.RGBA{{255, 255, 255, 255}, {0, 0, 0, 255}, {255, 153, 24, 255}}
	src := image.NewRGBA(image.Rect(0, 0, 48, 16))
	for i, c := range want {
		draw.Draw(src, image.Rect(16*i, 0, 16*i+16, 16), image.NewUniform(c), image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	if err := webpenc.Encode(&b, src, &webpenc.EncoderOptions{Quality: 90, Method: 4}); err != nil {
		t.Fatal(err)
	}
	img, err := DecodePicture(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range want {
		got := color.RGBAModel.Convert(img.At(16*i+8, 8)).(color.RGBA)
		for _, d := range [3]int{int(got.R) - int(w.R), int(got.G) - int(w.G), int(got.B) - int(w.B)} {
			if d < -3 || d > 3 {
				t.Errorf("color %d is %v, want %v", i, got, w)
				break
			}
		}
	}
}
