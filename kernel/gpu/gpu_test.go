package gpu

import (
	"context"
	"image"
	"image/color"
	"testing"
)

type memSurface struct {
	b   image.Rectangle
	pix []byte
}

func newMem(w, h int) *memSurface {
	return &memSurface{b: image.Rect(0, 0, w, h), pix: make([]byte, 4*w*h)}
}
func (m *memSurface) Bounds() image.Rectangle                        { return m.b }
func (m *memSurface) Pix() []byte                                    { return m.pix }
func (m *memSurface) Stride() int                                    { return 4 * m.b.Dx() }
func (m *memSurface) Present(context.Context, image.Rectangle) error { return nil }

func TestDrawImageBlendsAndClips(t *testing.T) {
	s := newMem(8, 8)
	Fill(s, s.Bounds(), color.RGBA{0, 0, 200, 0xff}) // blue background
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			src.SetNRGBA(x, y, color.NRGBA{255, 0, 0, uint8(x * 85)}) // red, alpha 0..255
		}
	}
	DrawImage(s, image.Pt(2, 2), src, image.Rect(0, 0, 5, 8)) // clip cuts column x=5 (src x=3)
	if c := At(s, 2, 2); c != (color.RGBA{0, 0, 200, 0xff}) {
		t.Errorf("alpha 0: %v, want background", c)
	}
	if c := At(s, 4, 3); c.R < 160 || c.R > 175 || c.B < 60 || c.B > 72 { // alpha 170
		t.Errorf("alpha 170: %v", c)
	}
	if c := At(s, 5, 2); c != (color.RGBA{0, 0, 200, 0xff}) {
		t.Errorf("clipped pixel changed: %v", c)
	}
	if c := At(s, 1, 1); c != (color.RGBA{0, 0, 200, 0xff}) {
		t.Errorf("outside the image changed: %v", c)
	}
	// Off-surface placement must not panic.
	DrawImage(s, image.Pt(-3, 6), src, s.Bounds())
	DrawImage(s, image.Pt(20, 20), src, s.Bounds())
}

func TestDrawImageOpaque(t *testing.T) {
	s := newMem(4, 4)
	src := image.NewNRGBA(image.Rect(10, 10, 12, 12)) // non-zero origin
	for i := range src.Pix {
		src.Pix[i] = 0xff
	}
	src.SetNRGBA(10, 10, color.NRGBA{1, 2, 3, 255})
	DrawImage(s, image.Pt(1, 1), src, s.Bounds())
	if c := At(s, 1, 1); c != (color.RGBA{1, 2, 3, 0xff}) {
		t.Errorf("opaque copy: %v", c)
	}
	if c := At(s, 2, 2); c != (color.RGBA{255, 255, 255, 0xff}) {
		t.Errorf("opaque white: %v", c)
	}
}
