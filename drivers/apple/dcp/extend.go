package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/gpu"
)

// The HDMI port as a display of its own: the desktop extended onto the
// monitor. A program draws on the extension's surface; Present only copies
// the damage and wakes watch, so whoever draws (the desktop, for both
// screens) never waits for the monitor. watch brings the back one of the
// port's two buffers up to date and swaps it in.

// extension is the port's gpu.Display for one mode. It stays the same while
// the monitor takes its link down and up again with the same size.
type extension struct {
	size image.Point
	wake chan struct{}

	mu    sync.Mutex
	pix   []byte             // what the monitor should show, 4*size.X bytes a row
	stale [2]image.Rectangle // per buffer of the port: what it lacks
	shown *extSurface

	// refresh's, under the port's busy:
	on     bool // the last swap was the extension's
	back   int  // the buffer to draw in next
	frames int
}

func newExtension(size image.Point) *extension {
	e := &extension{size: size, wake: make(chan struct{}, 1), pix: make([]byte, 4*size.X*size.Y)}
	e.damage(image.Rectangle{Max: size})
	return e
}

func (e *extension) Size() image.Point { return e.size }

// damage marks r to be sent. Called with e.mu held (or before e is shared).
func (e *extension) damage(r image.Rectangle) {
	for i := range e.stale {
		e.stale[i] = e.stale[i].Union(r)
	}
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *extension) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	if w < 1 || h < 1 || w > 16384 || h > 16384 {
		return nil, errors.New("hdmi: bad surface size")
	}
	s := &extSurface{e: e, w: w, h: h, pix: make([]byte, 4*w*h)}
	context.AfterFunc(ctx, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.shown == s {
			e.show(nil)
		}
	})
	return s, nil
}

func (e *extension) Show(_ context.Context, g gpu.Surface) error {
	s, ok := g.(*extSurface)
	if g != nil && (!ok || s.e != e) {
		return errors.New("hdmi: not this display's surface")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.show(s)
	return nil
}

// show puts s on the monitor; nil is black. Called with e.mu held.
func (e *extension) show(s *extSurface) {
	e.shown = s
	clear(e.pix)
	if s != nil {
		e.copy(s, s.Bounds())
	}
	e.damage(image.Rectangle{Max: e.size})
}

// copy takes r of s over. Called with e.mu held.
func (e *extension) copy(s *extSurface, r image.Rectangle) {
	if r = r.Intersect(image.Rectangle{Max: e.size}); !r.Empty() {
		gpu.CopyRows(e.pix[4*(r.Min.Y*e.size.X+r.Min.X):], 4*e.size.X, s.pix[4*(r.Min.Y*s.w+r.Min.X):], 4*s.w, 4*r.Dx(), r.Dy())
	}
}

// take brings buffer i, with rows of stride bytes, up to date and says
// whether it lacked anything.
func (e *extension) take(i int, buf []byte, stride int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.stale[i]
	e.stale[i] = image.Rectangle{}
	if r.Empty() {
		return false
	}
	gpu.CopyRows(buf[r.Min.Y*stride+4*r.Min.X:], stride, e.pix[4*(r.Min.Y*e.size.X+r.Min.X):], 4*e.size.X, 4*r.Dx(), r.Dy())
	return true
}

// lost says the port's buffers no longer hold the extension's picture.
func (e *extension) lost() {
	e.mu.Lock()
	e.damage(image.Rectangle{Max: e.size})
	e.mu.Unlock()
	e.on = false
}

type extSurface struct {
	e    *extension
	w, h int
	pix  []byte
}

func (s *extSurface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *extSurface) Pix() []byte             { return s.pix }
func (s *extSurface) Stride() int             { return 4 * s.w }

func (s *extSurface) Present(_ context.Context, r image.Rectangle) error {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	if r = r.Intersect(s.Bounds()).Intersect(image.Rectangle{Max: s.e.size}); s.e.shown != s || r.Empty() {
		return nil
	}
	s.e.copy(s, r)
	s.e.damage(r)
	return nil
}

// Monitor is the monitor as a display of its own; nil while none works.
// Another value means another monitor or mode. It shows its surface only
// after Extend(true).
func (h *HDMI) Monitor() gpu.Display {
	up := h.up()
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.plugged || h.err != nil {
		h.ext = nil
		return nil
	}
	if size := image.Pt(h.mode.Width, h.mode.Height); up && (h.ext == nil || h.ext.size != size) {
		h.ext = newExtension(size)
	}
	if h.ext == nil {
		return nil
	}
	return h.ext
}

// Extend makes the monitor show its own surface (Monitor) instead of the
// built-in panel's picture.
func (h *HDMI) Extend(on bool) {
	h.mu.Lock()
	h.extended = on
	h.mu.Unlock()
	select {
	case h.turn <- struct{}{}:
	default:
	}
}

// Showing says what the monitor shows now: "extended" (its own surface),
// "mirrored" (the built-in panel's picture) or "" (nothing yet). It can
// differ from Extend's wish while a mode changes or the desktop isn't up.
func (h *HDMI) Showing() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.plugged || h.err != nil {
		return ""
	}
	return h.showing
}

// extending is the extension the monitor should show in mode m; nil: it
// mirrors.
func (h *HDMI) extending(m iomfb.Mode) *extension {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.extended || h.ext == nil || h.ext.size != image.Pt(m.Width, m.Height) {
		return nil
	}
	return h.ext
}

// show brings the monitor up to date: with its own surface, or with the
// built-in panel. Under busy.
func (h *HDMI) show(ctx context.Context, m iomfb.Mode) error {
	if e := h.extending(m); e != nil {
		return h.extend(ctx, m, e)
	}
	if err := h.mirror(ctx, m); err != nil {
		return err
	}
	h.mu.Lock()
	if h.ext != nil {
		h.ext.on = false
	}
	h.mu.Unlock()
	return nil
}

// extend puts what the extension lacks on the monitor. Swap returns once
// the frame is on it, so the other buffer is then free to draw in.
func (h *HDMI) extend(ctx context.Context, m iomfb.Mode, e *extension) error {
	if fresh, err := h.buffers(m); err != nil {
		return err
	} else if fresh {
		e.lost()
	}
	i := e.back
	b, s := h.bufs[i], stride(m)
	if !e.take(i, b.Bytes, s) && e.on {
		return nil
	}
	r := image.Rectangle{Max: e.size}
	sw := iomfb.Swap{Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: {
		ID: uint32(1 + i), IOVA: b.Bus, Format: iomfb.FormatBGRA, Width: m.Width, Height: m.Height, Stride: s,
		Src: r, Dst: r, Opaque: true,
	}}}
	if h.ptrOn { // the desktop draws the pointer itself here
		sw.Clear = 1 << 1
	}
	d, err := h.disp.Swap(ctx, sw)
	if err != nil {
		e.lost() // either buffer may be on the monitor: send all of it again
		return fmt.Errorf("extended desktop %v: %w", e.size, err)
	}
	h.ptrOn = false
	e.on, e.back = true, 1-i
	e.frames++
	h.mu.Lock()
	h.showing = "extended"
	h.mirrorLine = fmt.Sprintf("extends the desktop: %dx%d, %d frames, last swap %v", m.Width, m.Height, e.frames, d.Round(10*time.Microsecond))
	h.mu.Unlock()
	return nil
}

// extendTest shows a second of moving pictures on the monitor alone and
// counts how many reached it.
func (h *HDMI) extendTest(ctx context.Context) (string, error) {
	d, ok := h.Monitor().(*extension)
	if !ok {
		return "", errors.New("the monitor isn't a display")
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	g, err := d.NewSurface(sctx, d.size.X, d.size.Y)
	if err != nil {
		return "", err
	}
	testCard(g.Pix(), d.size.X, d.size.Y, g.Stride())
	if err := d.Show(sctx, g); err != nil {
		return "", err
	}
	h.Extend(true)
	defer h.Extend(false)
	count := func() int {
		select {
		case h.busy <- struct{}{}:
			defer func() { <-h.busy }()
			return d.frames
		case <-sctx.Done():
			return 0
		}
	}
	before := count()
	var box image.Rectangle
	tick := time.NewTicker(time.Second / 60)
	defer tick.Stop()
	var slow time.Duration
	const frames = 60
	for i := range frames {
		old := box
		cardRows(g.Pix(), d.size.X, d.size.Y, g.Stride(), old)
		box = boxAt(i, d.size.X, d.size.Y)
		fill(g.Pix(), g.Stride(), box, 0xffffffff)
		t0 := time.Now()
		if err := g.Present(sctx, old.Union(box)); err != nil {
			return "", err
		}
		slow = max(slow, time.Since(t0))
		select {
		case <-tick.C:
		case <-sctx.Done():
			return "", sctx.Err()
		}
	}
	n := count() - before
	note := fmt.Sprintf("%d frames of its own, %d shown, slowest present %v", frames, n, slow.Round(10*time.Microsecond))
	if n < frames/3 {
		return "", fmt.Errorf("the extended desktop is too slow: %s", note)
	}
	return note, nil
}
