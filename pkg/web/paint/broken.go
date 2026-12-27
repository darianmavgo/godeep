package paint

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"sync"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// The icons are Chromium's, for screens of one and of two pixels to a CSS pixel.
var (
	//go:embed broken_image.png
	brokenPNG []byte
	//go:embed broken_image_2x.png
	broken2xPNG []byte

	brokenIcons = sync.OnceValue(func() (icons [2]image.Image) {
		for i, b := range [][]byte{brokenPNG, broken2xPNG} {
			icons[i], _ = png.Decode(bytes.NewReader(b))
		}
		return icons
	})
)

// BrokenIcon is the icon that stands for a picture that failed.
func BrokenIcon() image.Image { return brokenIcons()[0] }

// broken draws the icon that stands for a picture that failed: alone, or in
// the frame that an img of a fixed size has then.
func (p painter) broken(b *layout.Box) {
	x, y := b.X, b.Y
	if b.Node.IsPicture() {
		const inset = 2 // the frame and a pixel inside it
		if b.Node.State&dom.Broken == 0 || b.Image != nil || len(b.Children) > 0 || len(b.Lines) > 0 || b.ContentW < layout.BrokenIcon+inset || b.ContentH < layout.BrokenIcon+inset {
			return
		}
		if b.Node.Tag == "img" && b.Node.HasAttr("alt") && b.Node.Get("alt") == "" {
			return
		}
		x, y = b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0]
		silver := color.NRGBA{192, 192, 192, 255}
		p.rect(x, y, b.ContentW, 1, silver)
		p.rect(x, y+b.ContentH-1, b.ContentW, 1, silver)
		p.rect(x, y+1, 1, b.ContentH-2, silver)
		p.rect(x+b.ContentW-1, y+1, 1, b.ContentH-2, silver)
		x, y = x+inset, y+inset
	}
	icon := brokenIcons()[0]
	if p.s > 1 {
		icon = brokenIcons()[1]
	}
	if icon == nil {
		return
	}
	x0, y0, x1, y1 := p.onPixels(x, y, layout.BrokenIcon, layout.BrokenIcon)
	p.imageStyled(x0, y0, x1, y1, icon, skia.Radii{}, false)
}
