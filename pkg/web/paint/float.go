package paint

import (
	"image/color"
	"math"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// floated is what a video shows instead of itself while that is in a small
// window of its own (Chromium's PictureInPictureInterstitial). It reports false
// for any other box.
func (p painter) floated(b *layout.Box) bool {
	if b.Node == nil || b.Node.State&dom.Floats == 0 {
		return false
	}
	x, y, w, h := b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0], b.ContentW, b.ContentH
	p.rect(x, y, w, h, p.applyOpacity(color.NRGBA{A: 255}))
	if b.CueFonts == nil {
		return true
	}
	size, line, top, left := 14.0, 20.0, 8.0, 16.0
	switch {
	case w >= 1441:
		size, line, top, left = 40, 47, 64, 96
	case w >= 741:
		size, line, top, left = 24, 28, 32, 64
	}
	face := b.CueFonts.Face("sans-serif", size, 400, false)
	up, down := math.Round(face.Ascent), math.Round(face.Descent)
	if top+line > h {
		return true
	}
	base := math.Round((y + top + (line-up-down)/2 + up + p.offY) * p.s)
	const text, apart = "Playing in picture-in-picture", 0.2
	for i, r := range text {
		at := left + face.Measure(text[:i]) + apart*float64(i)
		if at+face.Measure(string(r)) > w {
			break
		}
		skia.DrawText(p.dst, face.Scaled(p.s), string(r), (x+at)*p.s, base, p.applyOpacity(color.NRGBA{255, 255, 255, 204}))
	}
	return true
}
