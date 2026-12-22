// Package skia is the software raster path. Chromium's Skia is replaced
// here by the pure-Go image packages GoFar actually registers.
//
// Image codecs are the set blank-imported by
// github.com/darianmavgo/godeep apps/gofar/engine/images.go:
// GIF, JPEG, and PNG from the standard library, plus BMP and WebP from
// golang.org/x/image. Decoding goes through image.Decode, the same call
// GoFar uses. Drawing uses golang.org/x/image/draw, which gofar/render.go
// imports as xdraw.
package skia

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// Decode decodes a GIF, JPEG, PNG, BMP, WebP, or SVG image.
func Decode(b []byte) (image.Image, string, error) {
	if isSVG(b) {
		return DecodeSVG(b)
	}
	return image.Decode(bytes.NewReader(b))
}
