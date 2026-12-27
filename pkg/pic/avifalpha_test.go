package pic

import (
	"image/color"
	"os"
	"testing"
)

// The file is of Chromium's developer tools: four icons, each on nothing.
func TestAVIFAlphaStoredWithColors(t *testing.T) {
	b, err := os.ReadFile("testdata/alpha420.avif")
	if err != nil {
		t.Fatal(err)
	}
	img, kind, err := Decode(b)
	if err != nil || kind != "avif" || img.Bounds().Dx() != 208 || img.Bounds().Dy() != 52 {
		t.Fatal(img, kind, err)
	}
	clear, solid := 0, 0
	for y := range 52 {
		for x := range 208 {
			switch color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA).A {
			case 0:
				clear++
			case 255:
				solid++
			}
		}
	}
	if clear < 5000 || solid < 1500 {
		t.Errorf("%d clear and %d solid pixels", clear, solid)
	}
}

func FuzzSplitAVIF(f *testing.F) {
	b, err := os.ReadFile("testdata/alpha420.avif")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b[:0x1c9])
	f.Fuzz(func(t *testing.T, b []byte) { decodeSplitAVIF(b) })
}
