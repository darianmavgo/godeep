package app

import (
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

// A bitmap for the clipboard has its lowest row first and blue before red.
func TestDIBV5(t *testing.T) {
	img := image.NewNRGBA(image.Rect(5, 5, 7, 7)) // which needn't begin at 0
	img.SetNRGBA(5, 5, color.NRGBA{1, 2, 3, 4})
	img.SetNRGBA(6, 6, color.NRGBA{10, 20, 30, 255})
	b := dibV5(img)
	at := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
	if len(b) != 124+16 || at(0) != 124 || at(4) != 2 || at(8) != 2 || at(20) != 16 {
		t.Fatalf("%d bytes, header %v", len(b), b[:24])
	}
	if got := b[124+4 : 124+12]; string(got) != string([]byte{30, 20, 10, 255, 3, 2, 1, 4}) {
		t.Errorf("pixels %v", got)
	}
}
