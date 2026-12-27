package pic

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"

	"github.com/gen2brain/gav1d/avif"
)

// decodeSplitAVIF decodes an AVIF picture whose transparency is itself stored as a
// colored picture, which older encoders wrote and gav1d refuses. The two are
// decoded one after the other: a gray one is as opaque as it is light. It gives nil
// if b isn't one.
func decodeSplitAVIF(b []byte) image.Image {
	b = bytes.Clone(b)
	meta := isoBox(b, "meta")
	if len(meta) < 4 {
		return nil
	}
	main, refs := isoBox(meta[4:], "pitm"), isoBox(meta[4:], "iref")
	if len(main) < 6 || main[0] != 0 || len(refs) < 4 || refs[0] != 0 {
		return nil
	}
	aux := isoBox(refs[4:], "auxl") // from an item, how many, to which
	if len(aux) != 6 || binary.BigEndian.Uint16(aux[2:]) != 1 || !bytes.Equal(aux[4:6], main[4:6]) {
		return nil
	}
	alpha := bytes.Clone(aux[:2])
	aux[4], aux[5] = 0xff, 0xff // no longer the main picture's
	img, err := avif.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	copy(main[4:6], alpha)
	mask, err := avif.Decode(bytes.NewReader(b))
	if err != nil || mask.Bounds() != img.Bounds() {
		return nil
	}
	r := img.Bounds()
	out := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			c.A = color.GrayModel.Convert(mask.At(x, y)).(color.Gray).Y
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}
