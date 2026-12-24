package js

import (
	"encoding/base64"
	"image"
	"image/draw"
	"math"

	skia "godeep/pkg/web/raster"
)

// Pictures in a canvas: drawImage, and the bitmaps behind ImageBitmap and
// OffscreenCanvas.
//
//	__canvas2d("draw", id, kind, src, alpha, smooth, dx, dy)
//	__canvas2d("draw", id, kind, src, alpha, smooth, dx, dy, dw, dh)
//	__canvas2d("draw", id, kind, src, alpha, smooth, sx, sy, sw, sh, dx, dy, dw, dh)
//	__canvas2d("grab", kind, src)                → [id, w, h], a new bitmap, or null
//	__canvas2d("decode", b64)                    → [id, w, h] of an image file, or null
//
// kind is "bitmap" (src is a bitmap's id) or "node" (src is an element's).

// maxCanvasTotal caps the pixels of all of a page's bitmaps together: 512 MB.
const maxCanvasTotal = 2 * maxCanvasPixels

// pixels is how many pixels the bitmaps have.
func (h *canvasHost) pixels() int {
	n := 0
	for _, c := range h.m {
		n += c.img.Rect.Dx() * c.img.Rect.Dy()
	}
	return n
}

// fit returns w and h, or 0 and 0 if a bitmap of that size would take the page
// over maxCanvasTotal. Such a canvas has no pixels, as in Chromium.
func (h *canvasHost) fit(w, hh int) (int, int) {
	if w <= 0 || hh <= 0 || w > maxCanvasPixels/hh || h.pixels()+w*hh > maxCanvasTotal {
		return 0, 0
	}
	return w, hh
}

func (h *canvasHost) add(c *canvas2d) int {
	h.next++
	h.m[h.next] = c
	return h.next
}

// source is the picture that kind and id name, its size as scripts see it, and
// whether the page's scripts may read it.
func (h *canvasHost) source(kind string, id int) (img image.Image, size image.Point, readable bool) {
	if kind == "bitmap" {
		if c := h.m[id]; c != nil {
			return c.img, c.img.Rect.Size(), !c.taint
		}
		return nil, image.Point{}, false
	}
	if h.picture == nil {
		return nil, image.Point{}, false
	}
	img, readable = h.picture(id)
	if img == nil {
		return nil, image.Point{}, false
	}
	size = img.Bounds().Size()
	if v, ok := img.(interface{ Frame() image.Image }); ok {
		img = v.Frame() // a video's, which can be smaller than the video
	}
	return img, size, readable
}

// wide is whether the colors of that picture are Display P3.
func (h *canvasHost) wide(kind string, id int) bool {
	return kind == "bitmap" && h.m[id] != nil && h.m[id].wide
}

func (h *canvasHost) grab(img image.Image, size image.Point, readable, wide bool) any {
	w, hh := h.fit(size.X, size.Y)
	if w == 0 {
		return nil
	}
	c := newCanvas2d(w, hh)
	c.taint, c.wide = !readable, wide
	full := [4]float64{0, 0, float64(w), float64(hh)}
	c.drawImage(img, size, full, full, 1, true)
	return []any{h.add(c), w, hh}
}

func (h *canvasHost) decode(b64 string) any {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	img, _, err := skia.Decode(data)
	if err != nil || img == nil {
		return nil
	}
	return h.grab(img, img.Bounds().Size(), true, false)
}

func (h *canvasHost) draw(c *canvas2d, kind string, id int, alpha float64, smooth bool, r []float64) {
	img, size, readable := h.source(kind, id)
	if img == nil || size.X <= 0 || size.Y <= 0 {
		return
	}
	src := [4]float64{0, 0, float64(size.X), float64(size.Y)}
	var dst [4]float64
	switch len(r) {
	case 2:
		dst = [4]float64{r[0], r[1], src[2], src[3]}
	case 4:
		dst = [4]float64(r)
	case 8:
		src, dst = [4]float64(r[:4]), [4]float64(r[4:])
	default:
		return
	}
	c.taint = c.taint || !readable
	if wide := h.wide(kind, id); wide != c.wide {
		img = inSpace(copyRGBA(img, img.Bounds()), wide, c.wide)
	}
	c.drawImage(img, size, src, dst, alpha, smooth)
}

// drawImage draws the rectangle s (x, y, width, height) of img, which counts
// as size pixels big, into the rectangle d under the current transform.
func (c *canvas2d) drawImage(img image.Image, size image.Point, s, d [4]float64, alpha float64, smooth bool) {
	if !finite(s[:]...) || !finite(d[:]...) || c.img.Rect.Empty() {
		return
	}
	for _, r := range []*[4]float64{&s, &d} {
		for i := range 2 {
			if r[i+2] < 0 {
				r[i], r[i+2] = r[i]+r[i+2], -r[i+2]
			}
		}
	}
	// The part of s outside the picture is transparent: leave it out of both.
	for i, n := range [2]float64{float64(size.X), float64(size.Y)} {
		if s[i+2] == 0 || d[i+2] == 0 {
			return
		}
		k := d[i+2] / s[i+2]
		lo, hi := max(s[i], 0), min(s[i]+s[i+2], n)
		if lo >= hi {
			return
		}
		d[i], d[i+2] = d[i]+(lo-s[i])*k, (hi-lo)*k
		s[i], s[i+2] = lo, hi-lo
	}
	m := c.st.m
	det := m[0]*m[3] - m[1]*m[2]
	if !(math.Abs(det) > 1e-12) {
		return
	}
	b := img.Bounds()
	if b.Empty() {
		return
	}
	// From the scripts' pixels to the picture's own.
	px, py := float64(b.Dx())/float64(size.X), float64(b.Dy())/float64(size.Y)
	s = [4]float64{s[0] * px, s[1] * py, s[2] * px, s[3] * py}

	// The pixels of the picture that take part, premultiplied.
	area := image.Rect(int(s[0]), int(s[1]), int(math.Ceil(s[0]+s[2])), int(math.Ceil(s[1]+s[3]))).Add(b.Min).Intersect(b)
	if area.Empty() {
		return
	}
	if op := c.st.comp; m[0] == 1 && m[1] == 0 && m[2] == 0 && m[3] == 1 && s[2] == d[2] && s[3] == d[3] &&
		c.st.clip == nil && alpha == 1 && !c.shadow.shown() && (op == "" || op == "source-over") {
		x, y := d[0]+m[4], d[1]+m[5]
		if whole(x) && whole(y) && whole(s[0]) && whole(s[1]) && whole(s[2]) && whole(s[3]) &&
			math.Abs(x) < 1<<30 && math.Abs(y) < 1<<30 {
			if img == image.Image(c.img) {
				img = copyRGBA(c.img, area)
			}
			at := image.Pt(int(x), int(y))
			draw.Draw(c.img, image.Rectangle{Min: at, Max: at.Add(area.Size())}, img, area.Min, draw.Over)
			return
		}
	}
	// Bitmap pixel (x, y) shows the picture's point (ax*x+bx*y+cx, ay*x+by*y+cy).
	kx, ky := s[2]/d[2], s[3]/d[3]
	ax, bx := m[3]/det*kx, -m[2]/det*kx
	ay, by := -m[1]/det*ky, m[0]/det*ky
	cx := (m[2]*m[5]-m[3]*m[4])/det*kx + s[0] - d[0]*kx - float64(area.Min.X-b.Min.X)
	cy := (m[1]*m[4]-m[0]*m[5])/det*ky + s[1] - d[1]*ky - float64(area.Min.Y-b.Min.Y)

	pic, ok := img.(*image.RGBA)
	if !ok || pic == c.img {
		pic = copyRGBA(img, area)
	} else {
		pic = pic.SubImage(area).(*image.RGBA)
	}
	if smooth {
		// Much smaller than the picture: average blocks of it first.
		fx, fy := max(int(math.Hypot(ax, bx)), 1), max(int(math.Hypot(ay, by)), 1)
		if fx > 1 || fy > 1 {
			fx, fy = min(fx, area.Dx()), min(fy, area.Dy())
			pic = shrink(pic, fx, fy)
			ax, bx, cx = ax/float64(fx), bx/float64(fx), cx/float64(fx)
			ay, by, cy = ay/float64(fy), by/float64(fy), cy/float64(fy)
		}
	}
	w, h := pic.Rect.Dx(), pic.Rect.Dy()
	pixel := func(x, y int) []uint8 {
		o := min(max(y, 0), h-1)*pic.Stride + min(max(x, 0), w-1)*4
		return pic.Pix[o : o+4 : o+4]
	}
	c.draw(c.polyShape([][]pt{c.rectPoly(d[0], d[1], d[2], d[3])}, false), paint{at: func(x, y int) (r, g, b, a float64) {
		fx, fy := float64(x)+0.5, float64(y)+0.5
		u, v := ax*fx+bx*fy+cx, ay*fx+by*fy+cy
		if !smooth {
			p := pixel(int(math.Floor(u)), int(math.Floor(v)))
			r, g, b, a = float64(p[0]), float64(p[1]), float64(p[2]), float64(p[3])
		} else {
			u, v = u-0.5, v-0.5
			x0, y0 := math.Floor(u), math.Floor(v)
			u, v = u-x0, v-y0
			for i, k := range [4]float64{(1 - u) * (1 - v), u * (1 - v), (1 - u) * v, u * v} {
				if k == 0 {
					continue
				}
				p := pixel(int(x0)+i&1, int(y0)+i>>1)
				r, g, b, a = r+k*float64(p[0]), g+k*float64(p[1]), b+k*float64(p[2]), a+k*float64(p[3])
			}
		}
		if a <= 0 {
			return 0, 0, 0, 0
		}
		return r * 255 / a, g * 255 / a, b * 255 / a, a / 255
	}}, alpha)
}

func whole(v float64) bool { return v == math.Trunc(v) }

// copyRGBA is a copy of a part of img, with its corner at 0, 0.
func copyRGBA(img image.Image, area image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: area.Size()})
	draw.Draw(out, out.Rect, img, area.Min, draw.Src)
	return out
}

// shrink averages blocks of fx by fy pixels, from up to 4 by 4 points of each.
func shrink(img *image.RGBA, fx, fy int) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	out := image.NewRGBA(image.Rect(0, 0, (w+fx-1)/fx, (h+fy-1)/fy))
	stepX, stepY := (fx+3)/4, (fy+3)/4
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			var sum [4]int
			n := 0
			for j := y*fy + stepY/2; j < min((y+1)*fy, h); j += stepY {
				for i := x*fx + stepX/2; i < min((x+1)*fx, w); i += stepX {
					p := img.Pix[j*img.Stride+i*4:]
					for k := range sum {
						sum[k] += int(p[k])
					}
					n++
				}
			}
			if n == 0 { // a sliver at the edge
				copy(out.Pix[y*out.Stride+x*4:][:4], img.Pix[min(y*fy, h-1)*img.Stride+min(x*fx, w-1)*4:])
				continue
			}
			for k, v := range sum {
				out.Pix[y*out.Stride+x*4+k] = uint8((v + n/2) / n)
			}
		}
	}
	return out
}
