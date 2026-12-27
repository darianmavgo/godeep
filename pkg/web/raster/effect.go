package skia

import (
	"image"
	"image/color"
	"math"
)

// Sheet is a picture that is seen through in places. Its colors are already
// multiplied by how solid they are.
type Sheet struct {
	Rect image.Rectangle
	Pix  []uint8 // red, green, blue and alpha of each pixel
}

func newSheet(r image.Rectangle) *Sheet { return &Sheet{r, make([]uint8, 4*r.Dx()*r.Dy())} }

// Lift makes a Sheet of what was painted once on black and once on white,
// both opaque: the difference tells how solid it is.
func Lift(black, white *image.NRGBA) *Sheet {
	s := &Sheet{black.Rect, black.Pix}
	w, h := black.Rect.Dx(), black.Rect.Dy()
	rowBytes := 4 * w
	inStrips(0, h, rowBytes, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := y * rowBytes
			sp := s.Pix[off : off+rowBytes]
			wp := white.Pix[off : off+rowBytes]
			for i := 0; i+3 < len(sp); i += 4 {
				through := (int(wp[i]) - int(sp[i]) + int(wp[i+1]) - int(sp[i+1]) + int(wp[i+2]) - int(sp[i+2]) + 1) / 3
				a := uint8(255 - min(255, max(0, through)))
				sp[i+3] = a
				for k := range 3 {
					sp[i+k] = min(sp[i+k], a)
				}
			}
		}
	})
	return s
}

// Mask leaves of s what m, which is as big, lets through.
func (s *Sheet) Mask(m *image.NRGBA) {
	for i := 0; i+3 < len(s.Pix); i += 4 {
		if a := uint32(m.Pix[i+3]); a != 255 {
			for k := range 4 {
				s.Pix[i+k] = uint8((uint32(s.Pix[i+k])*a + 127) / 255)
			}
		}
	}
}

// Copy takes what is in r out of an opaque picture.
func Copy(src *image.NRGBA, r image.Rectangle) *Sheet {
	r = r.Intersect(src.Rect)
	s := newSheet(r)
	rowBytes := 4 * r.Dx()
	inStrips(r.Min.Y, r.Max.Y, rowBytes, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			copy(s.Pix[rowBytes*(y-r.Min.Y):rowBytes*(y-r.Min.Y+1)], src.Pix[src.PixOffset(r.Min.X, y):])
		}
	})
	return s
}

// Draw puts s on dst, which is opaque, as solid as opacity says. The sheet's
// pixels are zoom pixels of dst wide and high.
func (s *Sheet) Draw(dst *image.NRGBA, zoom, opacity float64) {
	if zoom != 1 {
		r := image.Rect(int(math.Floor(float64(s.Rect.Min.X)*zoom)), int(math.Floor(float64(s.Rect.Min.Y)*zoom)),
			int(math.Ceil(float64(s.Rect.Max.X)*zoom)), int(math.Ceil(float64(s.Rect.Max.Y)*zoom))).Intersect(dst.Rect)
		if r.Empty() {
			return
		}
		s = s.enlarge(r, zoom, zoom, 0, 0, false)
	}
	r := s.Rect.Intersect(dst.Rect)
	if r.Empty() || opacity <= 0 {
		return
	}
	o := uint32(math.Round(min(opacity, 1) * 255))
	rowBytes := 4 * r.Dx()
	inStrips(r.Min.Y, r.Max.Y, rowBytes, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			from := s.Pix[4*((y-s.Rect.Min.Y)*s.Rect.Dx()+r.Min.X-s.Rect.Min.X):][:rowBytes]
			to := dst.Pix[dst.PixOffset(r.Min.X, y):][:rowBytes]
			for i := 0; i < len(from); i += 4 {
				a := uint32(from[i+3])
				if a == 0 {
					continue
				}
				if a == 255 && o == 255 {
					to[i], to[i+1], to[i+2] = from[i], from[i+1], from[i+2]
					continue
				}
				rest := 255*255 - a*o
				for k := range 3 {
					to[i+k] = uint8(min(255, (uint32(from[i+k])*o*255+uint32(to[i+k])*rest+255*255/2)/(255*255)))
				}
			}
		}
	})
}

// Recolor puts each color through m: three rows of what red, green and blue
// give, and what is added to it.
func (s *Sheet) Recolor(m [12]float64) {
	for i := 0; i+3 < len(s.Pix); i += 4 {
		a := float64(s.Pix[i+3])
		if a == 0 {
			continue
		}
		r, g, b := float64(s.Pix[i]), float64(s.Pix[i+1]), float64(s.Pix[i+2])
		for k := range 3 {
			s.Pix[i+k] = uint8(min(a, max(0, m[4*k]*r+m[4*k+1]*g+m[4*k+2]*b+m[4*k+3]*a)) + 0.5)
		}
	}
}

// Fade makes s less solid.
func (s *Sheet) Fade(by float64) {
	for i, v := range s.Pix {
		s.Pix[i] = uint8(float64(v)*by + 0.5)
	}
}

// Shadow puts under s its shape in one color, moved and blurred.
func (s *Sheet) Shadow(dx, dy int, sigma float64, c color.NRGBA) {
	w, h := s.Rect.Dx(), s.Rect.Dy()
	under := newSheet(s.Rect)
	for y := max(0, dy); y < min(h, h+dy); y++ {
		for x := max(0, dx); x < min(w, w+dx); x++ {
			a := int(s.Pix[4*((y-dy)*w+x-dx)+3]) * int(c.A) / 255
			if a == 0 {
				continue
			}
			to := under.Pix[4*(y*w+x):][:4]
			to[0], to[1], to[2], to[3] = uint8(int(c.R)*a/255), uint8(int(c.G)*a/255), uint8(int(c.B)*a/255), uint8(a)
		}
	}
	under.Blur(sigma, false)
	for i := 0; i+3 < len(s.Pix); i += 4 {
		rest := 255 - int(s.Pix[i+3])
		for k := range 4 {
			s.Pix[i+k] += uint8(int(under.Pix[i+k]) * rest / 255)
		}
	}
}

// Blur blurs s with a deviation of sigma pixels. Around it nothing is seen
// through, or what is at its edge goes on.
func (s *Sheet) Blur(sigma float64, edge bool) {
	w, h := s.Rect.Dx(), s.Rect.Dy()
	if sigma < 0.1 || w == 0 || h == 0 {
		return
	}
	// A wide blur looks the same when it is made of a smaller picture.
	if k := int(sigma / 3); k > 1 {
		small := s.reduce(k, edge)
		small.Blur(sigma/float64(k), edge)
		s.Pix = small.enlarge(s.Rect, float64(k), float64(k), s.Rect.Min.X, s.Rect.Min.Y, edge).Pix
		return
	}
	s.blurLines(sigma, false, edge)
	s.blurLines(sigma, true, edge)
}

// blurLines blurs the rows of s, or its columns.
func (s *Sheet) blurLines(sigma float64, down, edge bool) {
	w, h := s.Rect.Dx(), s.Rect.Dy()
	if sigma < 0.1 || w == 0 || h == 0 {
		return
	}
	var kernel []uint32
	n := int(math.Ceil(3 * sigma))
	sum := 0.0
	for i := -n; i <= n; i++ {
		sum += math.Exp(-float64(i*i) / (2 * sigma * sigma))
	}
	total := uint32(0)
	for i := -n; i <= n; i++ {
		v := uint32(math.Round(65536 * math.Exp(-float64(i*i)/(2*sigma*sigma)) / sum))
		kernel, total = append(kernel, v), total+v
	}
	kernel[n] += 65536 - total
	along := func(line []uint8, at, step, count int) {
		clear(line)
		for i := range count {
			copy(line[4*(n+i):4*(n+i)+4], s.Pix[at+i*step:])
		}
		if edge {
			for i := range n {
				copy(line[4*i:4*i+4], s.Pix[at:])
				copy(line[4*(n+count+i):4*(n+count+i)+4], s.Pix[at+(count-1)*step:])
			}
		}
		for i := range count {
			var r, g, b, a uint32
			from := line[4*i:][:4*len(kernel)]
			for j, k := range kernel {
				p := from[4*j : 4*j+4 : 4*j+4]
				r, g, b, a = r+k*uint32(p[0]), g+k*uint32(p[1]), b+k*uint32(p[2]), a+k*uint32(p[3])
			}
			to := s.Pix[at+i*step:][:4]
			to[0], to[1], to[2], to[3] = uint8((r+32768)>>16), uint8((g+32768)>>16), uint8((b+32768)>>16), uint8((a+32768)>>16)
		}
	}
	if !down {
		inStrips(0, h, 4*w, func(y0, y1 int) {
			line := make([]uint8, 4*(w+2*n))
			for y := y0; y < y1; y++ {
				along(line, 4*y*w, 4, w)
			}
		})
		return
	}
	inStrips(0, w, 4*h, func(x0, x1 int) {
		line := make([]uint8, 4*(h+2*n))
		for x := x0; x < x1; x++ {
			along(line, 4*x, 4*w, h)
		}
	})
}

// reduce makes one pixel of each k by k of them, at 0, 0. Those past the end
// count as empty, or are left out.
func (s *Sheet) reduce(k int, edge bool) *Sheet {
	w, h := s.Rect.Dx(), s.Rect.Dy()
	out := newSheet(image.Rect(0, 0, (w+k-1)/k, (h+k-1)/k))
	outW := out.Rect.Dx()
	inStrips(0, out.Rect.Dy(), 4*w*k, func(y0, y1 int) {
		sums := make([]uint32, 4*outW)
		for y := y0; y < y1; y++ {
			clear(sums)
			sy1 := min(h, (y+1)*k)
			for sy := y * k; sy < sy1; sy++ {
				row := s.Pix[4*sy*w:][:4*w]
				for x := range w {
					to := sums[4*(x/k):][:4]
					p := row[4*x : 4*x+4 : 4*x+4]
					to[0], to[1], to[2], to[3] = to[0]+uint32(p[0]), to[1]+uint32(p[1]), to[2]+uint32(p[2]), to[3]+uint32(p[3])
				}
			}
			for x := range outW {
				n := uint32(k * k)
				if edge {
					n = uint32((min(w, (x+1)*k) - x*k) * (sy1 - y*k))
				}
				for c := range 4 {
					out.Pix[4*(y*outW+x)+c] = uint8((sums[4*x+c] + n/2) / n)
				}
			}
		}
	})
	return out
}

// enlarge is the part r of s made zx, zy times as large and moved by dx, dy.
func (s *Sheet) enlarge(r image.Rectangle, zx, zy float64, dx, dy int, edge bool) *Sheet {
	out := newSheet(r)
	w, h := s.Rect.Dx(), s.Rect.Dy()
	type mix struct {
		at, next int // the pixels, or -1
		part     uint32
	}
	plan := func(from, count, off, first, n int, z float64) []mix {
		ms := make([]mix, count)
		for i := range ms {
			v := (float64(from+i-off)+0.5)/z - 0.5 - float64(first)
			f := math.Floor(v)
			m := mix{int(f), int(f) + 1, uint32((v - f) * 256)}
			if edge {
				m.at, m.next = min(n-1, max(0, m.at)), min(n-1, max(0, m.next))
			}
			if m.at < 0 || m.at >= n {
				m.at = -1
			}
			if m.next < 0 || m.next >= n {
				m.next = -1
			}
			ms[i] = m
		}
		return ms
	}
	cols := plan(r.Min.X, r.Dx(), dx, s.Rect.Min.X, w, zx)
	rows := plan(r.Min.Y, r.Dy(), dy, s.Rect.Min.Y, h, zy)
	// Rows of s that are already as wide as r.
	wide := func(y int, to []uint32) {
		clear(to)
		if y < 0 {
			return
		}
		row := s.Pix[4*y*w:][:4*w]
		for i, m := range cols {
			t := to[4*i : 4*i+4 : 4*i+4]
			if m.at >= 0 {
				p := row[4*m.at:][:4]
				for c := range 4 {
					t[c] = uint32(p[c]) * (256 - m.part)
				}
			}
			if m.next >= 0 {
				p := row[4*m.next:][:4]
				for c := range 4 {
					t[c] += uint32(p[c]) * m.part
				}
			}
		}
	}
	rw := r.Dx()
	inStrips(0, r.Dy(), 4*rw, func(y0, y1 int) {
		a, b := make([]uint32, 4*rw), make([]uint32, 4*rw)
		ya, yb := -2, -2
		for i := y0; i < y1; i++ {
			m := rows[i]
			if m.at != ya {
				if m.at == yb {
					a, b, ya, yb = b, a, yb, -2
				} else {
					wide(m.at, a)
					ya = m.at
				}
			}
			if m.next != yb {
				wide(m.next, b)
				yb = m.next
			}
			to := out.Pix[4*i*rw:][:4*rw]
			for j := range to {
				to[j] = uint8((a[j]*(256-m.part) + b[j]*m.part + 32768) >> 16)
			}
		}
	})
	return out
}

// DrawTextShadow draws the shadow of a text: its shape, blurred.
func DrawTextShadow(dst *image.NRGBA, face *Face, s string, x, baseline, sigma float64, col color.NRGBA) {
	if sigma < 0.1 {
		DrawText(dst, face, s, x, baseline, col)
		return
	}
	if face == nil || face.Face == nil || s == "" || col.A == 0 {
		return
	}
	m := face.Face.Metrics()
	out := int(math.Ceil(3*sigma)) + 2
	r := image.Rect(int(x)-out, int(baseline)-m.Ascent.Ceil()-out, int(math.Ceil(x+face.Measure(s)))+out, int(baseline)+m.Descent.Ceil()+out)
	near := dst.Rect.Inset(-out)
	if r = r.Intersect(near); r.Empty() || !r.Overlaps(dst.Rect) {
		return
	}
	shape := image.NewNRGBA(r)
	for i := 3; i < len(shape.Pix); i += 4 {
		shape.Pix[i] = 255
	}
	DrawText(shape, face, s, x, baseline, color.NRGBA{255, 255, 255, 255})
	sheet := &Sheet{r, shape.Pix}
	for i := 0; i < len(sheet.Pix); i += 4 {
		a := int(sheet.Pix[i]) * int(col.A) / 255
		sheet.Pix[i], sheet.Pix[i+1], sheet.Pix[i+2], sheet.Pix[i+3] = uint8(int(col.R)*a/255), uint8(int(col.G)*a/255), uint8(int(col.B)*a/255), uint8(a)
	}
	sheet.Blur(sigma, false)
	sheet.Draw(dst, 1, 1)
}

// Picture is s as a picture, whose colors are as if they covered all.
func (s *Sheet) Picture() *image.NRGBA {
	out := image.NewNRGBA(s.Rect)
	for i := 0; i+3 < len(s.Pix) && i+3 < len(out.Pix); i += 4 {
		a := int(s.Pix[i+3])
		if a == 0 {
			continue
		}
		for k := range 3 {
			out.Pix[i+k] = uint8(min(255, (int(s.Pix[i+k])*255+a/2)/a))
		}
		out.Pix[i+3] = uint8(a)
	}
	return out
}
