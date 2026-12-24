// Package skia is the software raster path. Chromium's Skia is replaced
// here by the pure-Go image packages Gomium actually registers.
//
// Image codecs are the set blank-imported by
// github.com/darianmavgo/godeep apps/gomium/engine/images.go:
// GIF, JPEG, and PNG from the standard library, plus BMP and WebP from
// golang.org/x/image, and AVIF from github.com/gen2brain/gav1d (YouTube sends
// AVIF thumbnails whatever the Accept header says). Decoding goes through image.Decode, the same call
// Gomium uses. Drawing uses golang.org/x/image/draw, which gomium/render.go
// imports as xdraw.
package skia

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "github.com/gen2brain/gav1d/avif"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// Decode decodes a GIF, JPEG, PNG, BMP, WebP, AVIF, ICO, or SVG image. A file that
// makes a decoder panic is an error like any other bad file.
func Decode(b []byte) (img image.Image, format string, err error) {
	defer func() {
		if r := recover(); r != nil {
			img, err = nil, fmt.Errorf("image: decoder failed: %v", r)
		}
	}()
	if isSVG(b) {
		s, err := NewSVG(b, color.NRGBA{A: 255}, 0, 0)
		if err != nil {
			return nil, "", err
		}
		return s, "svg", nil
	}
	if isICO(b) {
		if img, err = decodeICO(b); err != nil {
			return nil, "", err
		}
		return img, "ico", nil
	}
	if img, format, err = image.Decode(bytes.NewReader(b)); err != nil {
		return img, format, err
	}
	if format == "webp" {
		widenWebP(img)
	}
	return inSRGB(img, b), format, nil
}
