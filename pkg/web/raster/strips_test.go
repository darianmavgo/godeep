package skia

import (
	"bytes"
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

// What is drawn on several cores is what is drawn a row at a time.
func TestStrips(t *testing.T) {
	const w, h = 1500, 901
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range src.Pix {
		if src.Pix[i] = uint8(rand.Uint32()); i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	box := image.Rect(3, 5, 3+w, 5+h)
	draw := func(dst *image.NRGBA) {
		Fill(dst, dst.Rect.Inset(1), color.NRGBA{9, 8, 7, 255})
		DrawImage(dst, box, opaque{src})
	}
	all, rows := image.NewNRGBA(image.Rect(0, 0, w+10, h+10)), image.NewNRGBA(image.Rect(0, 0, w+10, h+10))
	draw(all)
	Fill(rows, rows.Rect.Inset(1), color.NRGBA{9, 8, 7, 255})
	for y := range h + 10 { // too little for several cores
		part := rows.SubImage(image.Rect(0, y, w+10, y+1)).(*image.NRGBA)
		DrawImage(part, box, opaque{src})
	}
	if !bytes.Equal(all.Pix, rows.Pix) {
		t.Fatal("another picture")
	}
}

type opaque struct{ *image.NRGBA }

func (o opaque) Opaque() bool                        { return true }
func (o opaque) ForRect(image.Rectangle) image.Image { return o.NRGBA }

func TestScaleInStrips(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 320, 180))
	for i := range src.Pix {
		if src.Pix[i] = uint8(rand.Uint32()); i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	box := image.Rect(-7, 4, 1193, 804)
	all, rows := image.NewNRGBA(image.Rect(0, 0, 1200, 810)), image.NewNRGBA(image.Rect(0, 0, 1200, 810))
	DrawImage(all, box, opaque{src})
	for y := range 810 {
		DrawImage(rows.SubImage(image.Rect(0, y, 1200, y+1)).(*image.NRGBA), box, opaque{src})
	}
	if !bytes.Equal(all.Pix, rows.Pix) {
		t.Fatal("another picture")
	}
}
