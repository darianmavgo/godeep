package pic

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

// Files that Chromium 162 shows although they end too early.
func TestPartOfGIF(t *testing.T) {
	for file, ok := range map[string]bool{
		"R0lGODlhAQABAAAAACwAAAAAAQABAAA=":                         true,  // no data
		"R0lGODlhAQABAAAAACwAAAAAAQABAAACADs=":                     true,  // empty data
		"R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7": true,  // a whole one
		"R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIB":     true,  // cut in the data
		"R0lGODlhAQABAAAAAA==":                                     false, // no picture
	} {
		b, err := base64.StdEncoding.DecodeString(file)
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := Decode(b)
		if (err == nil) != ok || ok && img.Bounds() != image.Rect(0, 0, 1, 1) {
			t.Errorf("%s: %v %v", file, img, err)
		}
	}

	// One that is cut in the middle has its upper part.
	red := image.NewPaletted(image.Rect(0, 0, 64, 64), color.Palette{color.Black, color.NRGBA{R: 255, A: 255}, color.White, color.NRGBA{B: 255, A: 255}})
	for i := range red.Pix {
		red.Pix[i] = uint8(1 + i*i%3)
	}
	var out bytes.Buffer
	if err := gif.Encode(&out, red, nil); err != nil {
		t.Fatal(err)
	}
	img, _, err := Decode(out.Bytes()[:out.Len()/2])
	if err != nil {
		t.Fatal(err)
	}
	if got, want := color.NRGBAModel.Convert(img.At(5, 3)), color.NRGBAModel.Convert(red.At(5, 3)); got != want {
		t.Errorf("above it is %v, want %v", got, want)
	}
	if _, _, _, a := img.At(60, 63).RGBA(); a != 0 {
		t.Error("the part that is missing isn't clear")
	}
	for n := range out.Len() { // no length makes it panic
		_, _, _ = Decode(out.Bytes()[:n])
	}
}
