package wm

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // a JPEG stays JPEG in godeep.db: lossless WebP would be bigger
	_ "image/png"
	"math"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// maxPicturePixels bounds a picture DecodePicture accepts (8K × 8K): the
// header is checked before the pixels are decoded.
const maxPicturePixels = 8192 * 8192

// DecodePicture decodes a picture kept in godeep.db: WebP (preferred),
// or a PNG or JPEG that converting wouldn't have made smaller
// (pkg/settings Images).
func DecodePicture(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > maxPicturePixels {
		return nil, fmt.Errorf("picture %dx%d: too large", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

// CoverRect is the part of a src-sized picture that covers a w×h screen
// the way a desktop wallpaper does (Hyprland's and CSS's "cover"): scaled
// to fill both directions, the excess cropped evenly from both sides.
func CoverRect(src image.Rectangle, w, h int) image.Rectangle {
	sw, sh := src.Dx(), src.Dy()
	if sw < 1 || sh < 1 || w < 1 || h < 1 {
		return image.Rectangle{}
	}
	// Compare aspect ratios as sw/sh vs w/h without division.
	if sw*h > w*sh { // picture is wider: keep its height, crop the sides
		cw := (w*sh + h/2) / h
		cw = max(1, min(cw, sw))
		x := src.Min.X + (sw-cw)/2
		return image.Rect(x, src.Min.Y, x+cw, src.Max.Y)
	}
	ch := (h*sw + w/2) / w
	ch = max(1, min(ch, sh))
	y := src.Min.Y + (sh-ch)/2
	return image.Rect(src.Min.X, y, src.Max.X, y+ch)
}

// CoverBGRX is img scaled to cover a w×h screen, packed as BGRX rows of
// w*4 bytes. A size smaller than 1×1 or an empty picture returns nil.
func CoverBGRX(img image.Image, w, h int) []byte {
	if img == nil || w < 1 || h < 1 {
		return nil
	}
	sr := CoverRect(img.Bounds(), w, h)
	if sr.Empty() {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, sr, draw.Src, nil)
	return rgbaToBGRX(dst)
}

// CompositeBGRX scales img to cover a w×h screen, alpha-compositing over
// the desktop background (solid bg1, or a vertical gradient from bg1 to bg2)
// so transparent wallpapers show the background cleanly instead of black.
func CompositeBGRX(img image.Image, w, h int, bg1, bg2 color.RGBA) []byte {
	if img == nil || w < 1 || h < 1 {
		return nil
	}
	sr := CoverRect(img.Bounds(), w, h)
	if sr.Empty() {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	fillBackgroundRGBA(dst, bg1, bg2)
	draw.BiLinear.Scale(dst, dst.Bounds(), img, sr, draw.Over, nil)
	return rgbaToBGRX(dst)
}

// ContainZoomBGRX fits img inside a w×h screen without cropping, scaled by
// zoom (e.g. 0.5 for 2x zoomed out), centered, and alpha-composited over
// the desktop background (bg1..bg2), packed as BGRX.
func ContainZoomBGRX(img image.Image, w, h int, bg1, bg2 color.RGBA, zoom float64) []byte {
	if img == nil || w < 1 || h < 1 || zoom <= 0 {
		return nil
	}
	sr := img.Bounds()
	sw, sh := sr.Dx(), sr.Dy()
	if sw < 1 || sh < 1 {
		return nil
	}
	scale := min(float64(w)/float64(sw), float64(h)/float64(sh)) * zoom
	dw := max(1, int(math.Round(float64(sw)*scale)))
	dh := max(1, int(math.Round(float64(sh)*scale)))
	x0 := (w - dw) / 2
	y0 := (h - dh) / 2
	dr := image.Rect(x0, y0, x0+dw, y0+dh)

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	fillBackgroundRGBA(dst, bg1, bg2)
	draw.BiLinear.Scale(dst, dr, img, sr, draw.Over, nil)
	return rgbaToBGRX(dst)
}

func fillBackgroundRGBA(dst *image.RGBA, bg1, bg2 color.RGBA) {
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	if bg1 == bg2 || h <= 1 {
		for i := 0; i+3 < len(dst.Pix); i += 4 {
			dst.Pix[i] = bg1.R
			dst.Pix[i+1] = bg1.G
			dst.Pix[i+2] = bg1.B
			dst.Pix[i+3] = 0xff
		}
		return
	}
	den := h - 1
	lerp := func(a, b uint8, y int) uint8 { return uint8((int(a)*(den-y) + int(b)*y) / den) }
	for y := 0; y < h; y++ {
		r, g, b := lerp(bg1.R, bg2.R, y), lerp(bg1.G, bg2.G, y), lerp(bg1.B, bg2.B, y)
		row := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
		for x := 0; x < w; x++ {
			row[4*x] = r
			row[4*x+1] = g
			row[4*x+2] = b
			row[4*x+3] = 0xff
		}
	}
}

func rgbaToBGRX(dst *image.RGBA) []byte {
	buf := dst.Pix // RGBA, stride w*4: swap R and B in place
	for i := 0; i+3 < len(buf); i += 4 {
		buf[i], buf[i+2], buf[i+3] = buf[i+2], buf[i], 0xff
	}
	return buf
}

// RenditionSize is the screen a wallpaper's stored rendition is made for:
// the MacBook Pro's panel (3456x2234). Smaller screens (Parallels windows)
// scale it down further; a rendition is never cropped, so any shape of
// screen still covers from it.
var RenditionSize = image.Pt(3456, 2234)

// RenditionName is the name a picture's screen-sized copy (always WebP) is
// stored under beside it in godeep.db's images table:
// 0-liftoff.webp → 0-liftoff.screen.webp, city.jpg → city.screen.webp.
func RenditionName(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return name + ".screen.webp"
}

// RenditionBounds is the size a w×h picture scales to so it still covers
// screen in both directions, keeping its shape; ok is false when it is
// already that small or smaller (no rendition needed).
func RenditionBounds(w, h int, screen image.Point) (image.Point, bool) {
	if w < 1 || h < 1 || screen.X < 1 || screen.Y < 1 {
		return image.Point{}, false
	}
	// scale k = max(screen.X/w, screen.Y/h), kept exact in integers.
	var nw, nh int
	if screen.X*h >= screen.Y*w { // width is the binding side
		nw, nh = screen.X, (h*screen.X+w-1)/w
	} else {
		nw, nh = (w*screen.Y+h-1)/h, screen.Y
	}
	if nw >= w || nh >= h {
		return image.Point{}, false
	}
	return image.Pt(nw, nh), true
}

// Rendition is img scaled to RenditionBounds (a bilinear filter, which
// averages when shrinking), or nil when img is small enough already.
func Rendition(img image.Image, screen image.Point) *image.RGBA {
	b := img.Bounds()
	size, ok := RenditionBounds(b.Dx(), b.Dy(), screen)
	if !ok {
		return nil
	}
	dst := image.NewRGBA(image.Rectangle{Max: size})
	draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}
