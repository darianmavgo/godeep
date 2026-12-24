// Package pic decodes pictures for the desktop and the browser alike.
package pic

import (
	"bytes"
	"image"
	"math"

	"golang.org/x/image/webp"
)

// Decode is image.Decode with the right colors for WebP. It names the decoder
// for those files itself, because others may be registered for them too.
func Decode(b []byte) (image.Image, string, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		img, format, err := image.Decode(bytes.NewReader(b))
		if err != nil && bytes.HasPrefix(b, []byte("GIF8")) {
			if part := partOfGIF(b); part != nil {
				return part, "gif", nil
			}
		}
		return img, format, err
	}
	img, err := webp.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	widen(img)
	return img, "webp", nil
}

// fullLuma and fullChroma take the colors of video, which end at 16 and 235 or
// 240, to those of JPEG, which use all values.
var fullLuma, fullChroma = func() (y, c [256]uint8) {
	for i := range y {
		y[i] = uint8(min(255, max(0, math.Round(float64(i-16)*255/219))))
		c[i] = uint8(min(255, max(0, math.Round(128+float64(i-128)*255/224))))
	}
	return y, c
}()

// widen corrects a picture that x/image/webp has just decoded. Lossy WebP
// files hold colors as video does, but the decoder gives them out as if they
// were those of a JPEG, which makes white gray and black pale.
func widen(img image.Image) {
	var p *image.YCbCr
	switch img := img.(type) {
	case *image.YCbCr:
		p = img
	case *image.NYCbCrA:
		p = &img.YCbCr
	default: // lossless ones are RGB
		return
	}
	for i, v := range p.Y {
		p.Y[i] = fullLuma[v]
	}
	for i, v := range p.Cb {
		p.Cb[i] = fullChroma[v]
	}
	for i, v := range p.Cr {
		p.Cr[i] = fullChroma[v]
	}
}
