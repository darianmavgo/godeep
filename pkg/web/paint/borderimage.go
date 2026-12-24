package paint

import (
	"image"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// borderImage paints the border of b with the parts of a picture.
func (p painter) borderImage(b *layout.Box, f *css.BorderImage) {
	font := b.Style.FontSize
	times := func(l css.Length, one, of float64) float64 {
		if l.Unit == css.UnitNumber {
			return l.Value * one
		}
		v, _ := css.Resolve(l, font, of)
		return max(0, v)
	}
	var out [4]float64
	for i, l := range f.Outset {
		out[i] = times(l, b.BorderW[i], 0)
	}
	x0, y0 := math.Round((b.X-out[3])*p.s), math.Round((b.Y+p.offY-out[0])*p.s)
	x1, y1 := math.Round((b.X+b.W+out[1])*p.s), math.Round((b.Y+p.offY+b.H+out[2])*p.s)
	area := image.Rect(int(x0), int(y0), int(x1), int(y1))
	if area.Empty() || !area.Overlaps(p.dst.Rect) {
		return
	}

	l := &f.Of[0]
	var img interface {
		image.Image
		SubImage(r image.Rectangle) image.Image
	}
	dot := 1.0 // how many pixels of img a number of the slices stands for
	if l.Grad != nil {
		img, dot = p.lifted(area, func(q painter) { q.gradient(q.dst, l.Grad, b.Style, area, 1) }).Picture(), p.s
	} else if sub, ok := l.Img.(interface {
		image.Image
		SubImage(r image.Rectangle) image.Image
	}); ok {
		img = sub
	} else {
		r := image.Rectangle{Max: l.Img.Bounds().Size()}
		img = p.lifted(r, func(q painter) { skia.DrawImageStyled(q.dst, r, l.Img, skia.Radii{}, false) }).Picture()
	}
	from := img.Bounds()
	if from.Empty() {
		return
	}
	sizes := [4]float64{float64(from.Dy()), float64(from.Dx()), float64(from.Dy()), float64(from.Dx())}
	var cut, wide [4]float64
	for i, s := range f.Slice {
		cut[i] = min(times(s, dot, sizes[i]), sizes[i])
		if s.Unit == css.UnitPercent {
			cut[i] = s.Value / 100 * sizes[i]
		}
		cut[i] = math.Round(min(cut[i], sizes[i]))
		room := float64(area.Dy())
		if i%2 == 1 {
			room = float64(area.Dx())
		}
		switch w := f.Width[i]; w.Unit {
		case css.UnitAuto:
			wide[i] = cut[i] / dot * p.s
		case css.UnitPercent:
			wide[i] = w.Value / 100 * room
		default:
			wide[i] = times(w, b.BorderW[i], 0) * p.s
		}
	}
	fit := min(1, float64(area.Dx())/max(1, wide[1]+wide[3]), float64(area.Dy())/max(1, wide[0]+wide[2]))
	for i := range wide {
		wide[i] = math.Round(wide[i] * fit)
	}

	// The lines that cut the picture and the border into three columns and rows.
	sx := [4]int{from.Min.X, from.Min.X + int(cut[3]), from.Max.X - int(cut[1]), from.Max.X}
	sy := [4]int{from.Min.Y, from.Min.Y + int(cut[0]), from.Max.Y - int(cut[2]), from.Max.Y}
	dx := [4]int{area.Min.X, area.Min.X + int(wide[3]), area.Max.X - int(wide[1]), area.Max.X}
	dy := [4]int{area.Min.Y, area.Min.Y + int(wide[0]), area.Max.Y - int(wide[2]), area.Max.Y}
	for row := range 3 {
		for col := range 3 {
			if row == 1 && col == 1 && !f.Fill {
				continue
			}
			src := image.Rect(0, 0, 0, 0)
			if sx[col] < sx[col+1] && sy[row] < sy[row+1] {
				src = image.Rect(sx[col], sy[row], sx[col+1], sy[row+1])
			}
			to := image.Rectangle{Min: image.Pt(dx[col], dy[row]), Max: image.Pt(dx[col+1], dy[row+1])}
			clip := to.Intersect(p.dst.Rect)
			if src.Empty() || to.Empty() || clip.Empty() {
				continue
			}
			// How large a piece is before it is repeated.
			w, h := float64(to.Dx()), float64(to.Dy())
			across, down := "stretch", "stretch"
			kx, ky := 1.0, 1.0
			if col == 1 {
				across = f.Repeat[0]
				if side := 2 * (row / 2); row != 1 && cut[side] > 0 {
					kx = wide[side] / cut[side]
				}
			}
			if row == 1 {
				down = f.Repeat[1]
				if side := 3 - 2*(col/2); col != 1 && cut[side] > 0 {
					ky = wide[side] / cut[side]
				}
			}
			xs, tw := pieces(float64(src.Dx())*kx, w, across)
			ys, th := pieces(float64(src.Dy())*ky, h, down)
			part, dst := img.SubImage(src), p.dst.SubImage(clip).(*image.NRGBA)
			for _, y := range ys {
				for _, x := range xs {
					r := snapped(float64(to.Min.X)+x, float64(to.Min.Y)+y, float64(to.Min.X)+x+tw, float64(to.Min.Y)+y+th)
					if r.Overlaps(clip) {
						skia.DrawImageStyled(dst, r, part, skia.Radii{}, false)
					}
				}
			}
		}
	}
}

// pieces are where pieces of a side start, and how long they are then.
func pieces(long, room float64, how string) (at []float64, size float64) {
	if how == "stretch" || long <= 0 || room/long > 10000 {
		return []float64{0}, room
	}
	first, step := 0.0, long
	switch how {
	case "round":
		long = room / max(1, math.Round(room/long))
		step = long
	case "space":
		n := math.Floor(room / long)
		if n == 0 {
			return nil, long
		}
		gap := (room - n*long) / (n + 1)
		first, step = gap, long+gap
		for i := range int(n) {
			at = append(at, first+float64(i)*step)
		}
		return at, long
	default: // one is in the middle
		first = math.Mod((room-long)/2, long)
		if first > 0 {
			first -= long
		}
	}
	for x := first; x < room-0.01; x += step {
		at = append(at, x)
	}
	return at, long
}
