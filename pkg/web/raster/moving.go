package skia

import (
	"image"

	"godeep/pkg/pic"
)

// Moving is a decoded file whose picture moves. As an image it is the first
// one, which stands still.
type Moving struct {
	image.Image
	Pictures *pic.Moving
	file     []byte
}

// DecodePicture is Decode for a page: the result is a *Moving, an *SVG or a
// *Picture.
func DecodePicture(b []byte) (image.Image, error) {
	if m := pic.DecodeMoving(b); m != nil {
		still := inSRGB(m.Player().Show(0), b)
		return &Moving{Image: still, Pictures: m, file: b}, nil
	}
	img, _, err := Decode(b)
	if err != nil {
		return nil, err
	}
	return NewPicture(img), nil
}

// Opaque reports false: the pictures to come aren't known.
func (m *Moving) Opaque() bool { return false }

// Bytes is about how much memory m takes.
func (m *Moving) Bytes() int64 {
	s := m.Bounds().Size()
	return int64(s.X)*int64(s.Y)*4 + int64(m.Pictures.Bytes())
}

// Frame returns picture i, which p makes, in a picture of its own or in into
// if that is as large.
func (m *Moving) Frame(p *pic.Player, i int, into *image.NRGBA) *image.NRGBA {
	img := inSRGB(p.Show(i), m.file)
	n, ok := img.(*image.NRGBA)
	if !ok {
		return nil
	}
	if into == nil || into.Rect != n.Rect || into.Stride != n.Stride {
		into = image.NewNRGBA(n.Rect)
	}
	copy(into.Pix, n.Pix)
	return into
}

// InSRGB is img in sRGB, if file, which it is from, says that it isn't. other is
// whether it does.
func InSRGB(img image.Image, file []byte) (out image.Image, other bool) {
	if icc := iccOf(file); icc != nil {
		t := parseICC(icc)
		other = t != nil && !t.plain()
	}
	return inSRGB(img, file), other
}
