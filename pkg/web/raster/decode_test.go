package skia

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"testing"

	"github.com/gen2brain/gav1d/avif"
	"golang.org/x/image/bmp"
)

func TestDecodeFormats(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})

	cases := []struct {
		name string
		enc  func() ([]byte, error)
	}{
		{"png", func() ([]byte, error) {
			var b bytes.Buffer
			err := png.Encode(&b, src)
			return b.Bytes(), err
		}},
		{"jpeg", func() ([]byte, error) {
			var b bytes.Buffer
			err := jpeg.Encode(&b, src, nil)
			return b.Bytes(), err
		}},
		{"gif", func() ([]byte, error) {
			var b bytes.Buffer
			err := gif.Encode(&b, src, nil)
			return b.Bytes(), err
		}},
		{"bmp", func() ([]byte, error) {
			var b bytes.Buffer
			err := bmp.Encode(&b, src)
			return b.Bytes(), err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := tc.enc()
			if err != nil {
				t.Fatal(err)
			}
			img, format, err := Decode(b)
			if err != nil {
				t.Fatal(err)
			}
			if format != tc.name {
				t.Fatalf("format %s", format)
			}
			if img.Bounds().Empty() {
				t.Fatal("empty")
			}
		})
	}

	// testdata/gopher.webp is gopher-doc.1bpp.lossless.webp from
	// golang.org/x/image/testdata (BSD), the WebP package Gomium registers.
	webp, err := os.ReadFile("testdata/gopher.webp")
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := Decode(webp)
	if err != nil {
		t.Fatal(err)
	}
	if format != "webp" || img.Bounds().Empty() {
		t.Fatalf("webp format=%s bounds=%v", format, img.Bounds())
	}
}

// YouTube sends its thumbnails as AVIF whatever the Accept header says.
func TestDecodeAVIF(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for i := range src.Pix {
		src.Pix[i] = 255
		if i%4 == 0 {
			src.Pix[i] = 200
		} else if i%4 != 3 {
			src.Pix[i] = 40
		}
	}
	var b bytes.Buffer
	if err := avif.Encode(&b, src, avif.EncodeOptions{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	img, format, err := Decode(b.Bytes())
	if err != nil || format != "avif" || img.Bounds() != src.Bounds() {
		t.Fatalf("got %v %q %v", img, format, err)
	}
	if r, g, _, _ := img.At(30, 20).RGBA(); r>>8 < 190 || g>>8 > 50 {
		t.Errorf("color %v", img.At(30, 20))
	}
	if _, _, err := Decode(b.Bytes()[:b.Len()/2]); err == nil {
		t.Error("half a file decoded")
	}
}
