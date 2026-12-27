// Package pic decodes pictures for the desktop and the browser alike.
package pic

import (
	"bytes"
	"errors"
	"image"
	"math"

	"github.com/gen2brain/gav1d/avif"
	"golang.org/x/image/webp"

	_ "godeep/pkg/jxl"
)

// Decode is image.Decode with the right colors for WebP, and with pictures the
// way up that their files say (Turned).
func Decode(b []byte) (image.Image, string, error) {
	img, format, err := DecodeStored(b)
	if err != nil {
		return img, format, err
	}
	return Turn(img, Turned(b)), format, nil
}

// DecodeStored is Decode with the picture as the file has it. It names the
// decoder for WebP itself, because others may be registered for it too.
func DecodeStored(b []byte) (image.Image, string, error) {
	if bytes.HasPrefix(b, []byte("BM")) {
		img, err := decodeBMP(b)
		return img, "bmp", err
	}
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		img, format, err := image.Decode(bytes.NewReader(b))
		if err == image.ErrFormat && isAVIF(b) {
			img, err = avif.Decode(bytes.NewReader(b))
			format = "avif"
		}
		if errors.Is(err, avif.ErrUnsupported) {
			if split := decodeSplitAVIF(b); split != nil {
				return split, "avif", nil
			}
		}
		if err != nil && bytes.HasPrefix(b, []byte("\xff\xd8\xff")) { // many lack only their end
			if whole, kind, bad := image.Decode(bytes.NewReader(append(b[:len(b):len(b)], 0xff, 0xd9))); bad == nil {
				return whole, kind, nil
			}
		}
		if bytes.HasPrefix(b, []byte("GIF8")) && (err != nil || !fillsGIF(img, b)) {
			if part := firstOfGIF(b); part != nil {
				return part, "gif", nil
			}
		}
		if format == "png" { // one that moves can have another picture for those that show only one
			if m := DecodeMoving(b); m != nil {
				return m.Player().Show(0), format, nil
			}
		}
		return img, format, err
	}
	if m := DecodeMoving(b); m != nil {
		return m.Player().Show(0), "webp", nil
	}
	img, err := webp.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	widen(img)
	return img, "webp", nil
}

// isAVIF reports whether b says that it can be read as AVIF, whatever it is in
// the first place.
func isAVIF(b []byte) bool {
	kinds := isoBox(b, "ftyp")
	for i := 8; i+4 <= len(kinds); i += 4 {
		if k := string(kinds[i : i+4]); k == "avif" || k == "avis" {
			return true
		}
	}
	return false
}

// fillsGIF reports whether img, which image/gif has decoded, is as large as the
// file says and not only a part of that.
func fillsGIF(img image.Image, b []byte) bool {
	w, h := int(b[6])|int(b[7])<<8, int(b[8])|int(b[9])<<8
	return img.Bounds() == image.Rect(0, 0, w, h)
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

// SizeOfBMP is the size of a BMP file that can be read.
func SizeOfBMP(b []byte) (image.Point, error) {
	f, err := readBMP(b)
	if err != nil {
		return image.Point{}, err
	}
	return image.Pt(f.w, f.h), nil
}
