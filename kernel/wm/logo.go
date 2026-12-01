package wm

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"sync"

	"golang.org/x/image/draw"
)

// logo.png is godeep's logo for the top bar's menu badge, made by
// tools/mklogo (make logo) from godeep_logo.png.
//
//go:embed logo.png
var logoPNG []byte

var logoSrc = sync.OnceValue(func() *image.NRGBA {
	img, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		return nil
	}
	n := image.NewNRGBA(img.Bounds())
	draw.Draw(n, n.Bounds(), img, img.Bounds().Min, draw.Src)
	return n
})

// barLogo is the logo scaled to px×px, cached for the last size asked for
// (the bar's height only changes with the display's scale).
func (m *Manager) barLogo(px int) *image.NRGBA {
	if m.logo != nil && m.logo.Bounds().Dx() == px {
		return m.logo
	}
	src := logoSrc()
	if src == nil || px <= 0 {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, px, px))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	m.logo = dst
	return dst
}
