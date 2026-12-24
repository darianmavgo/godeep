package js

import (
	"image"
	"math"
)

// Pictures that Go code outside this package gives to scripts, and takes.

// AddPicture makes a bitmap of img, which is kept, not copied. It returns the
// bitmap's id for __canvas2d, 0 if the page has too many pixels.
func (r *Runtime) AddPicture(img *image.RGBA) int {
	h := r.canvases
	h.mu.Lock()
	defer h.mu.Unlock()
	size := img.Rect.Size()
	if w, _ := h.fit(size.X, size.Y); w == 0 {
		return 0
	}
	c := newCanvas2d(0, 0)
	c.img = img
	return h.add(c)
}

// Pixels are those of the source that kind and id name (see __canvas2d "draw"),
// 4 bytes each: blue, green, red and alpha, which the colours aren't multiplied
// with. solid is whether the source can't have alpha. pix is nil without a
// picture, or if scripts may not read it.
func (r *Runtime) Pixels(kind string, id int) (pix []byte, size image.Point, solid, readable bool) {
	h := r.canvases
	h.mu.Lock()
	defer h.mu.Unlock()
	img, size, readable := h.source(kind, id)
	if img == nil {
		return nil, image.Point{}, false, true
	}
	if !readable {
		return nil, size, false, false
	}
	if w, _ := h.fit(size.X, size.Y); w == 0 {
		return nil, image.Point{}, false, true
	}
	if kind == "bitmap" {
		solid = h.m[id].opaque
	} else if o, ok := img.(interface{ Opaque() bool }); ok {
		solid = o.Opaque()
	}
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba.Rect.Min != (image.Point{}) || rgba.Rect.Size() != size {
		c := newCanvas2d(size.X, size.Y)
		full := [4]float64{0, 0, float64(size.X), float64(size.Y)}
		c.drawImage(img, size, full, full, 1, true)
		rgba = c.img
	}
	if kind == "bitmap" {
		rgba = inSpace(rgba, h.m[id].wide, false)
	}
	pix = make([]byte, 0, 4*size.X*size.Y)
	for y := range size.Y {
		row := rgba.Pix[y*rgba.Stride:][:4*size.X]
		for ; len(row) >= 4; row = row[4:] {
			r, g, b, a := uint32(row[0]), uint32(row[1]), uint32(row[2]), uint32(row[3])
			if a != 0 && a != 255 {
				r, g, b = min(255, (r*255+a/2)/a), min(255, (g*255+a/2)/a), min(255, (b*255+a/2)/a)
			}
			pix = append(pix, byte(b), byte(g), byte(r), byte(a))
		}
	}
	return pix, size, solid, true
}

// The colors of a canvas are sRGB, or Display P3 if the page asks for that.

var linearLight = func() (t [256]float64) {
	for i := range t {
		if v := float64(i) / 255; v <= 0.04045 {
			t[i] = v / 12.92
		} else {
			t[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return t
}()

// codedLight is the inverse of linearLight, for 0 to 1 in steps so small that
// the darkest colors stay apart.
var codedLight = func() (t [1<<14 + 1]byte) {
	for i := range t {
		v := float64(i) / (1 << 14)
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		t[i] = byte(v*255 + 0.5)
	}
	return t
}()

type colorChange [3][3]float64

var (
	toP3   = colorChange{{0.8224621, 0.1775380, 0}, {0.0331941, 0.9668058, 0}, {0.0170827, 0.0723974, 0.9105199}}
	fromP3 = colorChange{{1.2249401, -0.2249404, 0}, {-0.0420569, 1.0420571, 0}, {-0.0196376, -0.0786361, 1.0982735}}
)

// change changes the colors of pix, 4 bytes a pixel: red, green, blue and one
// that stays.
func (m *colorChange) change(pix []byte) {
	var last, is [3]byte
	for i := 0; i+3 < len(pix); i += 4 {
		p := pix[i:][:3]
		if now := [3]byte(p); now != last {
			r, g, b := linearLight[p[0]], linearLight[p[1]], linearLight[p[2]]
			last = now
			for k, by := range m {
				is[k] = codedLight[int(min(max(by[0]*r+by[1]*g+by[2]*b, 0), 1)*(1<<14)+0.5)]
			}
		}
		copy(p, is[:])
	}
}

// ToP3 changes pix, whose colors are not multiplied by alpha, from sRGB to
// Display P3: red, green, blue and alpha.
func ToP3(pix []byte) { toP3.change(pix) }

// changeSpace changes pix from Display P3, if from, else sRGB, to what to says.
func changeSpace(pix []byte, from, to bool) {
	switch {
	case to && !from:
		toP3.change(pix)
	case from && !to:
		fromP3.change(pix)
	}
}

// inSpace is img, or a copy with the colors changed as in changeSpace.
func inSpace(img *image.RGBA, from, to bool) *image.RGBA {
	if from == to {
		return img
	}
	img = copyRGBA(img, img.Rect)
	for i := 0; i+3 < len(img.Pix); i += 4 {
		p := img.Pix[i:][:4]
		if a := p[3]; a != 0 && a != 255 {
			p[0], p[1], p[2] = unpremul(p[0], a), unpremul(p[1], a), unpremul(p[2], a)
		}
	}
	changeSpace(img.Pix, from, to)
	for i := 0; i+3 < len(img.Pix); i += 4 {
		p := img.Pix[i:][:4]
		if a := uint32(p[3]); a != 255 {
			for k := range 3 {
				p[k] = byte((uint32(p[k])*a + 127) / 255)
			}
		}
	}
	return img
}
