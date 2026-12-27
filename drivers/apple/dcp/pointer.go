package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/dma"
	"godeep/kernel/gpu"
)

// The hardware pointer: surface 1 of a swap, blended over surface 0 by the
// display pipe, so moving it draws and copies nothing.
//
// The firmware crashes on a blended surface under 32x32 pixels or partly off
// the screen (Asahi's plane.c). So the surface is always pointerSide square
// and wholly on the screen, and near an edge the image is drawn shifted
// inside it.

const (
	pointerSide   = 64 // also the largest image gpu.Cursor allows
	pointerStride = 4 * pointerSide
	// pointerDelay lets the frame a pointer move belongs to take the move
	// along: a swap of its own would cost that frame a refresh.
	pointerDelay = 2 * time.Millisecond
)

// pointer is one display pipe's pointer. Its owner serialises the calls.
type pointer struct {
	img  *image.NRGBA // nil: hidden
	hot  image.Point
	at   image.Point // the hot spot on the screen
	gen  int         // counts images
	bufs [2]*dma.Buffer
	cur  int // the buffer last handed to a swap
	// What each buffer holds.
	drawn [2]struct {
		gen int
		off image.Point
	}
}

func (p *pointer) set(img *image.NRGBA, hot, at image.Point) {
	p.img, p.hot, p.at = img, hot, at
	p.gen++
}

func (p *pointer) alloc(a *dma.Allocator) error {
	if p.bufs[0] != nil {
		return nil
	}
	var bufs [2]*dma.Buffer
	for i := range bufs {
		b, err := a.Alloc(pointerStride*pointerSide, dart.PageSize)
		if err != nil {
			if i == 1 {
				bufs[0].Free()
			}
			return fmt.Errorf("dcp: pointer buffer: %w", err)
		}
		bufs[i] = b
	}
	p.bufs = bufs
	return nil
}

// place is where the pointer's surface goes on a screen of this size, and
// where the image's corner is inside it.
func (p *pointer) place(screen image.Point) (dst image.Rectangle, off image.Point) {
	want := p.at.Sub(p.hot)
	org := image.Pt(
		min(max(want.X, 0), screen.X-pointerSide),
		min(max(want.Y, 0), screen.Y-pointerSide))
	return image.Rectangle{Min: org, Max: org.Add(image.Pt(pointerSide, pointerSide))}, want.Sub(org)
}

// surface is the pointer for the next swap; nil: hidden. No earlier swap may
// still be on its way: then only the buffer of the last one is in use.
func (p *pointer) surface(screen image.Point) *iomfb.Surface {
	if p.img == nil || p.bufs[0] == nil || screen.X < pointerSide || screen.Y < pointerSide {
		return nil
	}
	dst, off := p.place(screen)
	if d := p.drawn[p.cur]; d.gen != p.gen || d.off != off {
		p.cur = 1 - p.cur
		if d := p.drawn[p.cur]; d.gen != p.gen || d.off != off {
			copy(p.bufs[p.cur].Bytes, pointerPixels(p.img, off))
			p.drawn[p.cur].gen, p.drawn[p.cur].off = p.gen, off
		}
	}
	return &iomfb.Surface{
		ID: 2, IOVA: p.bufs[p.cur].Bus, Format: iomfb.FormatBGRA,
		Width: pointerSide, Height: pointerSide, Stride: pointerStride,
		Src: image.Rect(0, 0, pointerSide, pointerSide), Dst: dst,
	}
}

// pointerPixels is the surface's content: img with its corner at off, as
// premultiplied B, G, R, A.
func pointerPixels(img *image.NRGBA, off image.Point) []byte {
	out := make([]byte, pointerStride*pointerSide)
	b := img.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			q := image.Pt(x, y).Add(off)
			if !q.In(image.Rect(0, 0, pointerSide, pointerSide)) {
				continue
			}
			c := img.NRGBAAt(b.Min.X+x, b.Min.Y+y)
			a := uint32(c.A)
			o := out[q.Y*pointerStride+4*q.X:]
			o[0] = byte((uint32(c.B)*a + 127) / 255)
			o[1] = byte((uint32(c.G)*a + 127) / 255)
			o[2] = byte((uint32(c.R)*a + 127) / 255)
			o[3] = c.A
		}
	}
	return out
}

// shrink is img at w/of of its size (each pixel the nearest one), for a
// monitor that shows the panel's picture smaller.
func shrink(img *image.NRGBA, w, of int) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, max(1, b.Dx()*w/of), max(1, b.Dy()*w/of)))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			out.SetNRGBA(x, y, img.NRGBAAt(b.Min.X+min(x*of/w, b.Dx()-1), b.Min.Y+min(y*of/w, b.Dy()-1)))
		}
	}
	return out
}

// SetCursor implements gpu.Cursor.
func (s *screen) SetCursor(ctx context.Context, img *image.NRGBA, hot, at image.Point) error {
	if img != nil {
		if b := img.Bounds(); b.Dx() > pointerSide || b.Dy() > pointerSide {
			return fmt.Errorf("dcp: pointer %v is over %dx%d", b.Size(), pointerSide, pointerSide)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ptrErr != nil {
		return s.ptrErr
	}
	if err := s.ptr.alloc(s.x.alloc); err != nil {
		return err
	}
	s.ptr.set(img, hot, at)
	s.ptrMoved()
	return nil
}

// MoveCursor implements gpu.Cursor: the next frame takes the pointer along,
// or a swap of its own if none comes. An error: the firmware refused the
// pointer, and it has to be drawn.
func (s *screen) MoveCursor(ctx context.Context, p image.Point) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ptrErr != nil {
		return s.ptrErr
	}
	if s.ptr.at != p {
		s.ptr.at = p
		s.ptrMoved()
	}
	return nil
}

// ptrMoved has runPointer show the pointer's new state. Called with s.mu
// held.
func (s *screen) ptrMoved() {
	s.ptrDirty = true
	select {
	case s.ptrWake <- struct{}{}:
	default:
	}
}

// runPointer swaps pointer moves in that no frame took along.
func (s *screen) runPointer(ctx context.Context) {
	for {
		select {
		case <-s.ptrWake:
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(pointerDelay):
		case <-ctx.Done():
			return
		}
		if err := s.swapPointer(ctx); err != nil && ctx.Err() == nil {
			s.x.event("pointer: %v", err)
		}
	}
}

func (s *screen) swapPointer(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.x.poweredOff.Load() || !s.ptrDirty || s.front < 0 && !s.pending.active {
		return nil // panel off, taken along, or the console is on screen
	}
	if err := s.finishPendingLocked(ctx); err != nil {
		return err
	}
	if s.front < 0 {
		return nil
	}
	if err := s.submit(ctx, s.front, s.frontW, s.frontH, s.frontStride, gpu.Areas{}); err != nil {
		return err
	}
	s.ptrSwaps++
	s.changed()
	return nil
}

var (
	_ gpu.Cursor = (*screen)(nil)

	errPointer = errors.New("dcp: the firmware refused the pointer's surface")
)
