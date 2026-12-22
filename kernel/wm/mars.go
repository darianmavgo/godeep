package wm

import (
	"image"
	"math"
)

// WallpaperMars is the built-in desktop picture: sunrise on Mars.
// Dust scatters the red light, so the sky is butterscotch and the glow
// around the sun is blue.
const WallpaperMars = "mars-sunrise"

// KnownWallpaper reports whether name is a picture the compositor draws
// itself (the default ocean picture, the isometric gopher, or Mars sunrise).
func KnownWallpaper(name string) bool {
	return isOceanWallpaper(name) || isIsometricWallpaper(name) || name == WallpaperMars
}

// RenderWallpaper paints a built-in picture at w×h. An unknown name, or a
// size smaller than 2×2, returns nil.
func RenderWallpaper(name string, w, h int) *image.NRGBA {
	if name != WallpaperMars || w < 2 || h < 2 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	cx, cy, rad, halo := marsSun(w, h)
	hy := make([]int, w)
	for x := 0; x < w; x++ {
		hy[x] = marsHorizon(x, w, h)
	}
	rad2 := rad * rad
	for y := 0; y < h; y++ {
		row := img.Pix[img.PixOffset(0, y):]
		for x := 0; x < w; x++ {
			var r, g, b uint8
			if y >= hy[x] {
				r, g, b = marsGround(x, y, hy[x], h, cx, halo)
			} else {
				r, g, b = marsSky(y, hy[x])
				r, g, b = marsSunGlow(x, y, cx, cy, rad2, halo, r, g, b)
			}
			row[4*x] = r
			row[4*x+1] = g
			row[4*x+2] = b
			row[4*x+3] = 0xff
		}
	}
	return img
}

// marsHorizon is the dune line at column x, in pixels from the top.
// A broad wave, a crater bowl, and a ridge on the right keep it from
// being a straight cut.
func marsHorizon(x, w, h int) int {
	if w < 2 {
		return h * 64 / 100
	}
	nx := float64(x) / float64(w-1)
	y := 0.64
	y += 0.030 * math.Sin(nx*2*math.Pi)
	y += 0.016 * math.Sin(nx*5*math.Pi+0.8)
	y += 0.008 * math.Sin(nx*13*math.Pi+1.7)
	// Both bumps meet the line with zero slope, so neither leaves a kink.
	if d := nx - 0.52; d > -0.07 && d < 0.07 {
		u := d / 0.07
		y += 0.022 * (1 - u*u) * (1 - u*u)
	}
	if nx > 0.62 {
		t := (nx - 0.62) / 0.38
		s := math.Sin(t * math.Pi) // squared: leaves the line flat
		y -= 0.07 * s * s
	}
	if y < 0.42 {
		y = 0.42
	}
	if y > 0.86 {
		y = 0.86
	}
	return int(y * float64(h))
}

// marsSun is the sun's center, its radius, and the blue halo's horizontal
// reach. The disk sits on the dune line.
func marsSun(w, h int) (cx, cy, rad, halo int) {
	rad = min(w, h) / 22
	if rad < 5 {
		rad = 5
	}
	cx = w * 30 / 100
	cy = marsHorizon(cx, w, h) - rad
	halo = rad * 8
	return cx, cy, rad, halo
}

func marsSky(y, horizon int) (uint8, uint8, uint8) {
	if horizon < 1 {
		horizon = 1
	}
	t := y * 256 / horizon
	if t > 256 {
		t = 256
	}
	// Dark rust overhead, dusty salmon through the middle, pale apricot
	// on the horizon.
	if t < 128 {
		u := t * 2
		return lerp8(62, 186, u), lerp8(24, 92, u), lerp8(18, 58, u)
	}
	u := (t - 128) * 2
	return lerp8(186, 228, u), lerp8(92, 168, u), lerp8(58, 118, u)
}

func marsSunGlow(x, y, cx, cy, rad2, halo int, r, g, b uint8) (uint8, uint8, uint8) {
	dx, dy := x-cx, y-cy
	if dx < -halo || dx > halo || dy < -halo*2 || dy > halo {
		return r, g, b
	}
	d2 := dx*dx + dy*dy
	if d2 <= rad2 {
		return 246, 248, 255
	}
	// The halo is taller above the sun than beside it, which is how the
	// blue column looks in a Martian sunrise.
	ny := float64(dy) / float64(halo*2)
	if dy > 0 {
		ny = float64(dy) / float64(halo*6/10)
	}
	nx := float64(dx) / float64(halo)
	ell := nx*nx + ny*ny
	if ell > 1 {
		return r, g, b
	}
	u := 1 - math.Sqrt(ell)
	u *= u
	// Pale blue, mixed over the butterscotch.
	k := int(u * 256)
	r = lerp8(r, 106, k)
	g = lerp8(g, 168, k)
	b = lerp8(b, 214, k)
	return r, g, b
}

func marsGround(x, y, horizon, h, sunX, halo int) (uint8, uint8, uint8) {
	depth := y - horizon
	span := h - horizon
	if span < 1 {
		span = 1
	}
	t := depth * 256 / span
	if t > 256 {
		t = 256
	}
	r := lerp8(74, 18, t)
	g := lerp8(32, 8, t)
	b := lerp8(20, 6, t)
	// Rim light on the crest that faces the sun: brightest under the sun,
	// fading to nothing at the halo's reach and with depth, so it has no
	// hard ends.
	rim := max(3, h/120)
	if dx := absInt(x - sunX); depth < rim && dx < halo {
		k := 256 - dx*256/halo
		k = k * k / 256 * (256 - depth*256/rim) / 256
		r, g, b = lerp8(r, 196, k), lerp8(g, 98, k), lerp8(b, 58, k)
	}
	return r, g, b
}

func lerp8(a, b uint8, t int) uint8 {
	if t < 0 {
		t = 0
	}
	if t > 256 {
		t = 256
	}
	return uint8((int(a)*(256-t) + int(b)*t) / 256)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// wallpaperPix is the current picture packed as BGRX for the screen size.
// Run's goroutine is the only caller.
func (m *Manager) wallpaperPix() (pix []byte, stride int, ok bool) {
	name := m.th.Wallpaper
	if name == "" || m.size.X < 2 || m.size.Y < 2 {
		return nil, 0, false
	}
	fit := m.th.WallpaperFit
	if m.wallName == name && m.wallFit == fit && m.wallImg == m.th.WallpaperImage && m.wallSize == m.size &&
		m.wallBG1 == m.th.Background && m.wallBG2 == m.th.Background2 && m.wallPix != nil {
		return m.wallPix, m.wallStride, true
	}
	renderFit := func(img image.Image, defFit string) []byte {
		f := fit
		if f == "" {
			f = defFit
		}
		switch f {
		case "contain":
			return ContainZoomBGRX(img, m.size.X, m.size.Y, m.th.Background, m.th.Background2, 1.0)
		case "center":
			return ContainZoomBGRX(img, m.size.X, m.size.Y, m.th.Background, m.th.Background2, isometricZoom)
		default:
			return CompositeBGRX(img, m.size.X, m.size.Y, m.th.Background, m.th.Background2)
		}
	}
	if m.th.WallpaperImage != nil {
		buf := renderFit(m.th.WallpaperImage, "cover")
		if buf == nil {
			m.wallPix = nil
			return nil, 0, false
		}
		m.wallName, m.wallFit, m.wallImg, m.wallSize = name, fit, m.th.WallpaperImage, m.size
		m.wallBG1, m.wallBG2, m.wallPix, m.wallStride = m.th.Background, m.th.Background2, buf, m.size.X*4
		return buf, m.wallStride, true
	}
	if isOceanWallpaper(name) {
		pic := oceanPicture()
		buf := renderFit(pic, "cover")
		if buf == nil {
			m.wallPix = nil
			return nil, 0, false
		}
		m.wallName, m.wallFit, m.wallImg, m.wallSize = name, fit, nil, m.size
		m.wallBG1, m.wallBG2, m.wallPix, m.wallStride = m.th.Background, m.th.Background2, buf, m.size.X*4
		return buf, m.wallStride, true
	}
	if isIsometricWallpaper(name) {
		pic := isometricPicture()
		buf := renderFit(pic, "center")
		if buf == nil {
			m.wallPix = nil
			return nil, 0, false
		}
		m.wallName, m.wallFit, m.wallImg, m.wallSize = name, fit, nil, m.size
		m.wallBG1, m.wallBG2, m.wallPix, m.wallStride = m.th.Background, m.th.Background2, buf, m.size.X*4
		return buf, m.wallStride, true
	}
	img := RenderWallpaper(name, m.size.X, m.size.Y)
	if img == nil {
		m.wallPix = nil
		return nil, 0, false
	}
	if fit == "contain" || fit == "center" {
		buf := renderFit(img, "cover")
		if buf == nil {
			m.wallPix = nil
			return nil, 0, false
		}
		m.wallName, m.wallFit, m.wallImg, m.wallSize = name, fit, nil, m.size
		m.wallBG1, m.wallBG2, m.wallPix, m.wallStride = m.th.Background, m.th.Background2, buf, m.size.X*4
		return buf, m.wallStride, true
	}
	stride = m.size.X * 4
	buf := make([]byte, stride*m.size.Y)
	for y := 0; y < m.size.Y; y++ {
		sp := img.Pix[img.PixOffset(0, y):]
		dp := buf[y*stride:]
		for x := 0; x < m.size.X; x++ {
			dp[4*x] = sp[4*x+2]
			dp[4*x+1] = sp[4*x+1]
			dp[4*x+2] = sp[4*x]
			dp[4*x+3] = 0xff
		}
	}
	m.wallName, m.wallFit, m.wallImg, m.wallSize = name, fit, nil, m.size
	m.wallBG1, m.wallBG2, m.wallPix, m.wallStride = m.th.Background, m.th.Background2, buf, stride
	return buf, stride, true
}

// paintWallpaper copies the cached picture into r. It reports false when
// this theme has no picture, so the caller paints the flat background.
func (m *Manager) paintWallpaper(r image.Rectangle) bool {
	pix, stride, ok := m.wallpaperPix()
	if !ok {
		return false
	}
	r = r.Intersect(m.screen.Bounds())
	if r.Empty() {
		return true
	}
	dst, ds := m.screen.Pix(), m.screen.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(dst[y*ds+4*r.Min.X:y*ds+4*r.Max.X], pix[y*stride+4*r.Min.X:y*stride+4*r.Max.X])
	}
	return true
}
