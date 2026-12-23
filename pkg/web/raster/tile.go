package skia

import "image"

// Tile covers r with copies of tile, one of which has its corner at at.
func Tile(dst *image.NRGBA, r image.Rectangle, tile *image.NRGBA, at image.Point, opacity float64) {
	w, h := tile.Rect.Dx(), tile.Rect.Dy()
	r = r.Intersect(dst.Rect)
	if w <= 0 || h <= 0 || r.Empty() || opacity <= 0 {
		return
	}
	mod := func(a, b int) int { return ((a % b) + b) % b }
	alpha := uint32(min(opacity, 1)*255 + 0.5)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := tile.Pix[mod(y-at.Y, h)*tile.Stride:][:w*4]
		out := dst.Pix[dst.PixOffset(r.Min.X, y):][:r.Dx()*4]
		for i, x := 0, mod(r.Min.X-at.X, w); i < len(out); i += 4 {
			s, d := row[x*4:x*4+4:x*4+4], out[i:i+4:i+4]
			if x++; x == w {
				x = 0
			}
			switch a := uint32(s[3]) * alpha / 255; a {
			case 0:
			case 255:
				copy(d, s)
			default:
				n := 255 - a
				d[0] = uint8((uint32(s[0])*a + uint32(d[0])*n) / 255)
				d[1] = uint8((uint32(s[1])*a + uint32(d[1])*n) / 255)
				d[2] = uint8((uint32(s[2])*a + uint32(d[2])*n) / 255)
				d[3] = uint8(a + uint32(d[3])*n/255)
			}
		}
	}
}
