package paint

import (
	"encoding/binary"
	"image"
	"math"

	"godeep/pkg/web/layout"
)

// turned paints b, which a transform stretches, turns or skews. It is painted
// straight on black and on white, which tells how much of what is behind it
// is seen through each pixel, and these are put in their place.
func (p painter) turned(b *layout.Box) {
	back, ok := b.Turn.Back()
	r := reachIn(b)
	if !ok || r.x0 >= r.x1 || r.y0 >= r.y1 {
		return
	}
	// The part of it that can be seen.
	const out = 2
	x0, y0, x1, y1 := r.x0, r.y0, r.x1, r.y1
	whole := true
	for _, at := range [4][2]float64{{p.minX, p.minY}, {p.maxX, p.minY}, {p.minX, p.maxY}, {p.maxX, p.maxY}} {
		whole = whole && back.Through(at[0]-b.X-b.Turn.OX, at[1]-p.offY-b.Y-b.Turn.OY) > 0.01
	}
	if whole { // or else a corner of the window is beyond the horizon
		x, y, w, h := back.Around(b, p.minX, p.minY-p.offY, p.maxX-p.minX, p.maxY-p.minY)
		x0, y0 = max(r.x0, x-out), max(r.y0, y-out)
		x1, y1 = min(r.x1, x+w+out), min(r.y1, y+h+out)
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	t := b.Turn
	fit := max(math.Hypot(t.A, t.B), math.Hypot(t.C, t.D))
	if t.Leans() { // how large it is where it is nearest
		fit = 0
		for _, at := range [4][2]float64{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}} {
			ax, ay := t.At(b, at[0], at[1])
			bx, by := t.At(b, at[0]+0.5, at[1])
			cx, cy := t.At(b, at[0], at[1]+0.5)
			fit = max(fit, 2*math.Hypot(bx-ax, by-ay), 2*math.Hypot(cx-ax, cy-ay))
		}
	}
	fit = min(4, fit)
	q := p
	q.s *= fit
	if most := 1 << 23; (x1-x0)*(y1-y0)*q.s*q.s > float64(most) {
		q.s = math.Sqrt(float64(most) / ((x1 - x0) * (y1 - y0)))
	}
	area := image.Rect(int(math.Floor(x0*q.s))-1, int(math.Floor((y0+p.offY)*q.s))-1, int(math.Ceil(x1*q.s))+1, int(math.Ceil((y1+p.offY)*q.s))+1)
	q.minX, q.maxX = float64(area.Min.X)/q.s, float64(area.Max.X)/q.s
	q.minY, q.maxY = float64(area.Min.Y)/q.s, float64(area.Max.Y)/q.s
	var on [2]*image.NRGBA
	for i := range on {
		on[i] = image.NewNRGBA(area)
		for j := range on[i].Pix {
			if i == 1 || j&3 == 3 {
				on[i].Pix[j] = 255
			}
		}
		q.dst = on[i]
		q.plain(b)
	}

	// Where it goes.
	x, y, w, h := t.Around(b, x0, y0, x1-x0, y1-y0)
	to := image.Rect(int(math.Floor(x*p.s))-1, int(math.Floor((y+p.offY)*p.s))-1, int(math.Ceil((x+w)*p.s))+1, int(math.Ceil((y+h+p.offY)*p.s))+1).Intersect(p.dst.Rect)
	if to.Empty() {
		return
	}
	// A step of a pixel there is dx, dy here. Several are taken where it shrinks.
	k := q.s / p.s
	ax, ay, bx, by := back.A*k, back.B*k, back.C*k, back.D*k
	ex, ey := back.E*q.s, back.F*q.s
	lx, ly, leans := back.G/p.s, back.H/p.s, t.Leans()
	k = 1 // what a step is through, at the middle
	if leans {
		k = max(0.05, back.Through((float64(to.Min.X+to.Max.X)/2)/p.s-b.X-t.OX, (float64(to.Min.Y+to.Max.Y)/2)/p.s-p.offY-b.Y-t.OY))
	}
	nx := min(16, max(1, int(math.Ceil(math.Hypot(ax, ay)/k-0.01))))
	ny := min(16, max(1, int(math.Ceil(math.Hypot(bx, by)/k-0.01))))
	ox, oy := (b.X+t.OX)*p.s, (b.Y+t.OY+p.offY)*p.s
	hx, hy := (b.X+t.OX)*q.s-0.5, (b.Y+t.OY+p.offY)*q.s-0.5
	black, white := on[0].Pix, on[1].Pix
	stride, wide, tall := on[0].Stride, area.Dx(), area.Dy()
	for py := to.Min.Y; py < to.Max.Y; py++ {
		d := p.dst.PixOffset(to.Min.X, py)
		for px := to.Min.X; px < to.Max.X; px++ {
			var c, through [3]float64
			hit := false
			for j := range ny {
				dy := float64(py) + (float64(j)+0.5)/float64(ny) - oy
				for i := range nx {
					dx := float64(px) + (float64(i)+0.5)/float64(nx) - ox
					sx, sy := ax*dx+bx*dy+ex, ay*dx+by*dy+ey
					if leans {
						k := lx*dx + ly*dy + 1
						if k <= 1e-6 {
							k = 1e-6
						}
						sx, sy = sx/k, sy/k
					}
					sx, sy = min(1e6, max(-1e6, sx+hx-float64(area.Min.X))), min(1e6, max(-1e6, sy+hy-float64(area.Min.Y)))
					fx, fy := math.Floor(sx), math.Floor(sy)
					ix, iy := int(fx), int(fy)
					if ix < 0 || iy < 0 || ix+1 >= wide || iy+1 >= tall {
						for n := range through {
							through[n] += 255
						}
						continue
					}
					at := iy*stride + ix*4
					if seenThrough(black, white, at) && seenThrough(black, white, at+stride) {
						for n := range through {
							through[n] += 255
						}
						continue
					}
					hit = true
					fx, fy = sx-fx, sy-fy
					w00, w10, w01, w11 := (1-fx)*(1-fy), fx*(1-fy), (1-fx)*fy, fx*fy
					for n := range c {
						lo := float64(black[at+n])*w00 + float64(black[at+4+n])*w10 + float64(black[at+stride+n])*w01 + float64(black[at+stride+4+n])*w11
						hi := float64(white[at+n])*w00 + float64(white[at+4+n])*w10 + float64(white[at+stride+n])*w01 + float64(white[at+stride+4+n])*w11
						c[n] += lo
						through[n] += hi - lo
					}
				}
			}
			if hit {
				of := float64(nx * ny)
				for n := range c {
					v := (c[n] + through[n]*float64(p.dst.Pix[d+n])/255) / of
					p.dst.Pix[d+n] = uint8(min(255, max(0, v+0.5)))
				}
			}
			d += 4
		}
	}
}

// seenThrough reports whether nothing was painted on the two pixels at i, of
// the one picture that was black and the other that was white.
func seenThrough(black, white []uint8, i int) bool {
	return binary.LittleEndian.Uint64(black[i:]) == 0xff000000ff000000 && binary.LittleEndian.Uint64(white[i:]) == math.MaxUint64
}
