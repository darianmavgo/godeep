package gpu

import (
	"context"
	"encoding/binary"
	"image"
)

// Rotate turns d's picture by quarter turns clockwise, for a monitor that
// stands on its side: the result has the turned size, and Present turns
// what changed into d's surface.
func Rotate(d Display, quarters int) Display {
	if quarters = quarters & 3; quarters == 0 {
		return d
	}
	return &rotated{d, quarters}
}

type rotated struct {
	d Display
	q int
}

func (r *rotated) Size() image.Point { return turnSize(r.d.Size(), r.q) }

func (r *rotated) NewSurface(ctx context.Context, w, h int) (Surface, error) {
	in := turnSize(image.Pt(w, h), r.q)
	s, err := r.d.NewSurface(ctx, in.X, in.Y)
	if err != nil {
		return nil, err
	}
	return &rotatedSurface{Surface: s, q: r.q, w: w, h: h, pix: make([]byte, 4*w*h)}, nil
}

func (r *rotated) Show(ctx context.Context, s Surface) error {
	if t, ok := s.(*rotatedSurface); ok {
		return r.d.Show(ctx, t.Surface)
	}
	return r.d.Show(ctx, s)
}

type rotatedSurface struct {
	Surface // the display's
	q, w, h int
	pix     []byte
}

func (s *rotatedSurface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *rotatedSurface) Pix() []byte             { return s.pix }
func (s *rotatedSurface) Stride() int             { return 4 * s.w }

func (s *rotatedSurface) Present(ctx context.Context, r image.Rectangle) error {
	return s.PresentAreas(ctx, []image.Rectangle{r})
}

func (s *rotatedSurface) PresentAreas(ctx context.Context, damage []image.Rectangle) error {
	var out []image.Rectangle
	for _, r := range damage {
		if r = r.Intersect(s.Bounds()); r.Empty() {
			continue
		}
		turn(s.Surface.Pix(), s.Surface.Stride(), s.pix, 4*s.w, r, image.Pt(s.w, s.h), s.q)
		out = append(out, turnRect(r, image.Pt(s.w, s.h), s.q))
	}
	if len(out) == 0 {
		return nil
	}
	return PresentAreas(ctx, s.Surface, out)
}

func turnSize(p image.Point, q int) image.Point {
	if q&1 == 1 {
		return image.Pt(p.Y, p.X)
	}
	return p
}

// turnPoint is where pixel (x, y) of a picture of this size goes.
func turnPoint(x, y int, size image.Point, q int) (int, int) {
	switch q {
	case 1:
		return size.Y - 1 - y, x
	case 2:
		return size.X - 1 - x, size.Y - 1 - y
	case 3:
		return y, size.X - 1 - x
	}
	return x, y
}

func turnRect(r image.Rectangle, size image.Point, q int) image.Rectangle {
	x0, y0 := turnPoint(r.Min.X, r.Min.Y, size, q)
	x1, y1 := turnPoint(r.Max.X-1, r.Max.Y-1, size, q)
	return image.Rect(min(x0, x1), min(y0, y1), max(x0, x1)+1, max(y0, y1)+1)
}

// turn copies r of src, a picture of this size, to its turned place in dst.
// It goes through in blocks, so neither side strides through memory.
func turn(dst []byte, dstride int, src []byte, sstride int, r image.Rectangle, size image.Point, q int) {
	const block = 32
	rows := (r.Dy() + block - 1) / block
	ParallelStrips(rows, func(_, b int) {
		y0 := r.Min.Y + b*block
		y1 := min(y0+block, r.Max.Y)
		for bx := r.Min.X; bx < r.Max.X; bx += block {
			for y := y0; y < y1; y++ {
				for x := bx; x < min(bx+block, r.Max.X); x++ {
					dx, dy := turnPoint(x, y, size, q)
					binary.LittleEndian.PutUint32(dst[dy*dstride+4*dx:], binary.LittleEndian.Uint32(src[y*sstride+4*x:]))
				}
			}
		}
	})
}
