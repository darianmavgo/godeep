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
	// golang.org/x/image/testdata (BSD), the WebP package GoFar registers.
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
