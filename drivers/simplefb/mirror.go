package simplefb

import (
	"bytes"
	"context"
	"errors"
	"image"
	"time"

	"godeep/kernel/gpu"
)

// Mirroring: on Parallels the virtio-gpu takes the screen from the
// firmware framebuffer the console draws into, so with nothing else on the
// GPU (the desktop quit) the screen would keep its last frame. Mirror puts
// the console on another display instead: scaled up by a whole factor,
// centered, as that display's background (gpu.Backgrounder), so it shows
// whenever no program's surface does.

// mirrorEvery is how often Mirror looks for changed rows.
const mirrorEvery = 33 * time.Millisecond

// Mirror shows the console on d until ctx ends or d fails.
func (c *Console) Mirror(ctx context.Context, d gpu.Display) error {
	bgr, ok := d.(gpu.Backgrounder)
	if !ok {
		return errors.New("fbcon: display has no background")
	}
	// Draw into RAM (the shadow): the firmware framebuffer is no longer
	// on screen, and reading device memory 30 times a second is slow.
	c.suspendRedrawn()
	defer c.Resume()
	var resized <-chan image.Point
	if r, ok := d.(gpu.Resizer); ok {
		resized = r.Watch(ctx)
	}
	for {
		sctx, cancel := context.WithCancel(ctx)
		err := c.mirrorAt(sctx, d, bgr, d.Size(), resized)
		cancel()
		if !errors.Is(err, errResized) {
			return err
		}
	}
}

var errResized = errors.New("resized")

// suspendRedrawn suspends the console and draws its text into the shadow.
func (c *Console) suspendRedrawn() {
	c.Suspend()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blind = false
	c.ptrShown, c.under = false, nil // those pixels were the screen's
	c.curShown = false
	c.paintChrome()
	c.redraw()
	c.showCursor()
	c.showPointer()
}

// mirrorAt mirrors onto one surface of size sz until the display resizes.
func (c *Console) mirrorAt(ctx context.Context, d gpu.Display, bgr gpu.Backgrounder, sz image.Point, resized <-chan image.Point) error {
	s, err := d.NewSurface(ctx, sz.X, sz.Y)
	if err != nil {
		return err
	}
	m := &mirror{c: c, dst: s.Pix(), stride: s.Stride(), size: sz}
	m.paint(true)
	if err := bgr.ShowBackground(ctx, s); err != nil {
		return err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = bgr.ShowBackground(cctx, nil)
	}()
	tk := time.NewTicker(mirrorEvery)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p := <-resized:
			if p != sz {
				return errResized
			}
		case <-tk.C:
			if r := m.paint(false); !r.Empty() {
				if err := s.Present(ctx, r); err != nil {
					return err
				}
			}
		}
	}
}

// mirror copies the console's pixels, scaled, into a surface (BGRX).
type mirror struct {
	c      *Console
	dst    []byte
	stride int
	size   image.Point
	last   []byte // the console's pixels as last copied
	k      int    // scale
	off    image.Point
	w, h   int // console size
}

// paint copies the console rows that changed since the last call (all of
// them, with full) and returns the surface rectangle it touched.
func (m *mirror) paint(full bool) image.Rectangle {
	c := m.c
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.fb // the console's own drawing, also while suspended
	if full || f.Width != m.w || f.Height != m.h {
		m.w, m.h = f.Width, f.Height
		m.k = max(1, min(m.size.X/m.w, m.size.Y/m.h))
		m.off = image.Pt(max(0, (m.size.X-m.w*m.k)/2), max(0, (m.size.Y-m.h*m.k)/2))
		m.last = make([]byte, f.Stride*f.Height)
		clear(m.dst) // black margins
		full = true
	}
	rowBytes := f.Width * f.bpp()
	var dirty image.Rectangle
	for y := 0; y < m.h; y++ {
		src := f.Pix[y*f.Stride : y*f.Stride+rowBytes]
		prev := m.last[y*f.Stride : y*f.Stride+rowBytes]
		if !full && bytes.Equal(src, prev) {
			continue
		}
		copy(prev, src)
		m.row(f, y)
		dirty = dirty.Union(image.Rect(m.off.X, m.off.Y+y*m.k, m.off.X+m.w*m.k, m.off.Y+(y+1)*m.k))
	}
	if full {
		return image.Rectangle{Max: m.size}
	}
	return dirty.Intersect(image.Rectangle{Max: m.size})
}

// row scales console row y into its m.k surface rows.
func (m *mirror) row(f *Framebuffer, y int) {
	y0 := m.off.Y + y*m.k
	if y0 >= m.size.Y {
		return
	}
	first := m.dst[y0*m.stride:]
	for x := 0; x < m.w; x++ {
		dx := m.off.X + x*m.k
		if dx+m.k > m.size.X {
			break
		}
		var px [4]byte
		if f.Format == X8R8G8B8 {
			copy(px[:], f.Pix[y*f.Stride+4*x:])
		} else {
			c := f.rgbaAt(x, y)
			px = [4]byte{c.B, c.G, c.R, 0xff}
		}
		for i := 0; i < m.k; i++ {
			copy(first[4*(dx+i):], px[:])
		}
	}
	line := first[4*m.off.X : 4*(m.off.X+m.w*m.k)]
	for i := 1; i < m.k && y0+i < m.size.Y; i++ {
		copy(m.dst[(y0+i)*m.stride+4*m.off.X:], line)
	}
}
