package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/dma"
	"godeep/kernel/gpu"
)

// pendingSwap tracks one asynchronous swap submitted to DCP whose
// swap_complete callback has not yet been retired. While active, bufIdx is the
// buffer queued for the next vsync and front (if >= 0) is still scanning out.
type pendingSwap struct {
	active bool
	id     uint32
	t0     time.Time
	bufIdx int
	dirty  gpu.Areas // to mark stale on the other buffer once completed
	width  int
	height int
	stride int
	scaled bool
	direct bool // drawn past the surface's own pixels (presentScaled)
}

// screen is dcp0's gpu.Display once IOMFB is up: the whole panel, notch
// rows included, scanned out from godeep's own buffers by swaps.
//
// Programs draw on surfaces in ordinary (cached) memory. Present copies
// the damaged rows into the back one of two scanout buffers in the DMA
// window (which the display DART maps at the same bus address as the DCP's)
// and swaps it in as surface 0; the firmware's swap_complete says it is on
// the panel, and the buffers trade places. PresentScaled additionally lets
// high-framerate renderers upload a smaller BGRA8 frame (e.g. 1728×1117 ->
// 3456×2234) directly into the back scanout buffer across all CPU cores,
// using DCP's hardware scaler and overlapping vsync wait with next-frame CPU
// rendering to sustain 120 FPS ProMotion.
type screen struct {
	x     *display
	size  image.Point
	notch image.Rectangle

	mu          sync.Mutex
	bufs        [2]*dma.Buffer
	stale       [2]gpu.Areas // per buffer: what it lacks
	front       int          // the buffer on the panel; -1: iBoot's
	frontW      int          // active width/height/stride in bufs[front]
	frontH      int
	frontStride int
	pending     pendingSwap // in-flight async swap (at most one at a time)
	noHWScale   bool        // set if DCP firmware rejects a hardware-scaled swap
	hwScaled    bool        // whether the last swap used DCP hardware scaling
	shown       *surface
	followers   map[chan struct{}]struct{} // mirror.go
	history     []*surface                 // shown, oldest first, still alive
	ptr         pointer                    // the hardware pointer (pointer.go)
	ptrOn       bool                       // it is on the panel
	ptrDirty    bool                       // it changed since the last swap
	ptrErr      error                      // the firmware refused it
	ptrWake     chan struct{}              // for runPointer
	ptrSwaps    int                        // swaps that only moved the pointer
	frames      int
	last        time.Duration // the last swap's submit-to-complete
	copyT       time.Duration // the last present's copy into the scanout buffer
	copyB       int           // its bytes
}

// notchMargin widens the measured notch on both sides: its edges were
// read off a photo of the ruler (screens/IMG_2433.JPG, 12-08) to about 8 px.
const notchMargin = 8

// measuredNotch is the 16" MacBook Pro's notch on the 3456-pixel-wide
// panel: the ruler's 128-pixel bands 12 to 14 (x 1536-1920) disappear
// behind it. The device tree gives only its height.
var measuredNotch = image.Rect(1536, 0, 1920, 0)

func newScreen(x *display) *screen {
	b := x.cfg.Boot
	s := &screen{x: x, size: image.Pt(b.Width, b.Height), front: -1, ptrWake: make(chan struct{}, 1)}
	if rows := x.cfg.NotchHeight; rows > 0 && b.Width == 3456 {
		s.notch = image.Rect(measuredNotch.Min.X-notchMargin, 0, measuredNotch.Max.X+notchMargin, rows)
	}
	return s
}

func (s *screen) Size() image.Point          { return s.size }
func (s *screen) Scale() int                 { return 2 }
func (s *screen) NotchRect() image.Rectangle { return s.notch }

func (s *screen) Vsync(ctx context.Context) <-chan time.Time { return s.x.vsync(ctx) }

// alloc makes the two scanout buffers (once).
func (s *screen) alloc() error {
	if s.bufs[0] != nil {
		return nil
	}
	n := 4 * s.size.X * s.size.Y
	for i := range s.bufs {
		b, err := s.x.alloc.Alloc(n, dart.PageSize)
		if err != nil {
			if i == 1 {
				s.bufs[0].Free()
				s.bufs[0] = nil
			}
			return fmt.Errorf("dcp: scanout buffer %d (%d MB): %w", i, n>>20, err)
		}
		s.bufs[i] = b
		s.stale[i] = s.all()
	}
	return nil
}

// finishPendingLocked waits for any in-flight async swap to complete before
// reusing the previously-front scanout buffer or submitting a new swap.
// Called with s.mu held.
func (s *screen) finishPendingLocked(ctx context.Context) error {
	if !s.pending.active {
		return nil
	}
	p := s.pending
	d, err := s.x.waitSwap(ctx, p.id, p.t0)
	if err != nil {
		// If caller's ctx was cancelled, keep pending marked active so a
		// subsequent bootBack/Show drains it cleanly with a fresh context.
		if ctx.Err() != nil {
			return err
		}
		s.pending = pendingSwap{}
		s.stale = [2]gpu.Areas{s.all(), s.all()}
		return err
	}
	s.pending = pendingSwap{}
	s.stale[p.bufIdx] = gpu.Areas{}
	s.stale[1-p.bufIdx].AddAll(p.dirty)
	if p.direct { // neither buffer holds the surface's own pixels now
		s.stale = [2]gpu.Areas{s.all(), s.all()}
	}
	s.front = p.bufIdx
	s.frontW, s.frontH, s.frontStride = p.width, p.height, p.stride
	s.hwScaled = p.scaled
	s.frames++
	s.last = d
	s.changed()
	return nil
}

// submit swaps buffer buf in with the pointer over it, and leaves the swap
// pending. No other may be. Called with s.mu held.
func (s *screen) submit(ctx context.Context, buf, w, h, stride int, dirty gpu.Areas) error {
	sw := iomfb.Swap{
		Timestamps: s.x.has120Hz(),
		Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: {
			ID: 1, IOVA: s.bufs[buf].Bus, Format: iomfb.FormatBGRA,
			Width: w, Height: h, Stride: stride,
			Src: image.Rect(0, 0, w, h), Dst: image.Rectangle{Max: s.size}, Opaque: true,
		}},
	}
	var ptr *iomfb.Surface
	if s.ptrErr == nil {
		ptr = s.ptr.surface(s.size)
	}
	sw.Surfaces[1] = ptr
	if ptr == nil && s.ptrOn {
		sw.Clear = 1 << 1
	}
	s.ptrDirty = false
	id, t0, err := s.x.submitSwap(ctx, sw)
	if ptr != nil && errors.Is(err, errRefused) {
		// Is it the pointer it doesn't like?
		sw.Surfaces[1], sw.Clear = nil, 1<<1
		why := err
		if id, t0, err = s.x.submitSwap(ctx, sw); err == nil {
			s.ptrErr, ptr = fmt.Errorf("%w: %v", errPointer, why), nil
			s.x.event("%v", s.ptrErr)
		}
	}
	if err != nil {
		return err
	}
	s.ptrOn = ptr != nil
	s.pending = pendingSwap{active: true, id: id, t0: t0, bufIdx: buf, dirty: dirty,
		width: w, height: h, stride: stride, scaled: w != s.size.X || h != s.size.Y}
	return nil
}

func (s *screen) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	if w < 1 || h < 1 || w > 16384 || h > 16384 {
		return nil, errors.New("dcp: bad surface size")
	}
	sf := &surface{s: s, w: w, h: h, pix: make([]byte, 4*w*h)}
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.forget(sf)
		if s.shown != sf {
			return
		}
		s.shown = nil
		if n := len(s.history); n > 0 {
			s.shown = s.history[n-1]
			s.present(context.Background(), s.shown, s.shown.Bounds())
			return
		}
		s.bootBack()
	})
	return sf, nil
}

func (s *screen) forget(sf *surface) {
	for i, x := range s.history {
		if x == sf {
			s.history = append(s.history[:i], s.history[i+1:]...)
			return
		}
	}
}

func (s *screen) Show(ctx context.Context, g gpu.Surface) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g == nil {
		s.shown, s.history = nil, nil
		s.bootBack()
		return nil
	}
	sf, ok := g.(*surface)
	if !ok || sf.s != s {
		return errors.New("dcp: not this display's surface")
	}
	if err := s.alloc(); err != nil {
		return err
	}
	s.shown = sf
	s.forget(sf)
	s.history = append(s.history, sf)
	return s.present(ctx, sf, sf.Bounds())
}

// bootBack swaps iBoot's framebuffer back in: the text console's. Called
// with s.mu held.
func (s *screen) bootBack() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.finishPendingLocked(ctx)
	if s.front < 0 {
		return
	}
	if _, err := s.x.SwapBoot(ctx, 1<<1); err != nil {
		s.x.event("back to the console: %v", err)
		return
	}
	s.ptrOn = false
	s.ptr.set(nil, image.Point{}, s.ptr.at) // whoever draws next sets its own
	s.front = -1
	s.hwScaled = false
	s.changed()
	// Both buffers lack whatever the next surface draws.
	s.stale = [2]gpu.Areas{s.all(), s.all()}
}

// all is the whole panel.
func (s *screen) all() gpu.Areas { return gpu.AreasOf(image.Rectangle{Max: s.size}) }

// suspend drains any in-flight swap and marks the panel powered off under
// s.mu so no concurrent present/pointer swap can race with SetPowerState(false).
func (s *screen) suspend(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.finishPendingLocked(ctx); err != nil {
		return err
	}
	s.x.poweredOff.Store(true)
	return nil
}

// resume marks both scanout buffers stale after SetPowerState(true) and swaps
// the active surface (or boot framebuffer) back onto the panel.
func (s *screen) resume(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stale = [2]gpu.Areas{s.all(), s.all()}
	if s.shown != nil {
		return s.present(ctx, s.shown, s.shown.Bounds())
	}
	if s.front < 0 {
		_, err := s.x.SwapBoot(ctx, 0)
		return err
	}
	if err := s.submit(ctx, s.front, s.frontW, s.frontH, s.frontStride, gpu.Areas{}); err != nil {
		return err
	}
	return s.finishPendingLocked(ctx)
}

// present copies damage of sf (and whatever the back buffer lacks) into the
// back buffer in parallel across CPU cores and swaps it in. Called with s.mu held.
func (s *screen) present(ctx context.Context, sf *surface, damage ...image.Rectangle) error {
	if s.x.poweredOff.Load() {
		for _, r := range damage {
			c := r.Intersect(sf.Bounds()).Intersect(image.Rectangle{Max: s.size})
			s.stale[0].Add(c)
			s.stale[1].Add(c)
		}
		return nil
	}
	if err := s.finishPendingLocked(ctx); err != nil {
		return err
	}
	back := 0
	if s.front == 0 {
		back = 1
	}
	var changed gpu.Areas
	for _, r := range damage {
		changed.Add(r.Intersect(sf.Bounds()).Intersect(image.Rectangle{Max: s.size}))
	}
	todo := s.stale[back]
	todo.AddAll(changed)
	if todo.Empty() && s.front >= 0 && !s.hwScaled {
		return nil
	}
	stride := 4 * s.size.X
	t0 := time.Now()
	s.copyB = 0
	for _, r := range todo.All() {
		s.fill(back, sf, r)
		s.copyB += 4 * r.Dx() * r.Dy()
	}
	s.copyT = time.Since(t0)
	// Once submitted, the swap stays pending until the firmware says it is
	// on the panel, also if ctx ends first: until then this buffer may be
	// the one on the panel and must not be drawn in.
	if err := s.submit(ctx, back, s.size.X, s.size.Y, stride, changed); err != nil {
		s.stale[back].AddAll(changed)
		return err
	}
	return s.finishPendingLocked(ctx)
}

// fill copies dirty, a part of the panel, from sf into a buffer.
func (s *screen) fill(back int, sf *surface, dirty image.Rectangle) {
	b := s.bufs[back].Bytes
	stride := 4 * s.size.X
	if dirty.Min.X == 0 && dirty.Max.X == s.size.X && sf.w == s.size.X && dirty.Max.Y <= sf.h {
		// Fast full-width parallel DMA upload across all cores.
		gpu.ParallelCopyRect(
			b[dirty.Min.Y*stride:], stride,
			sf.pix[dirty.Min.Y*4*sf.w:], 4*sf.w,
			stride, dirty.Dy(),
		)
	} else if dirty.Max.X <= sf.w && dirty.Max.Y <= sf.h {
		gpu.CopyRows(b[dirty.Min.Y*stride+4*dirty.Min.X:], stride,
			sf.pix[dirty.Min.Y*4*sf.w+4*dirty.Min.X:], 4*sf.w, 4*dirty.Dx(), dirty.Dy())
	} else {
		for y := dirty.Min.Y; y < dirty.Max.Y; y++ {
			row := b[y*stride+4*dirty.Min.X : y*stride+4*dirty.Max.X]
			if y >= sf.h || dirty.Min.X >= sf.w {
				clear(row)
				continue
			}
			n := copy(row, sf.pix[y*4*sf.w+4*dirty.Min.X:y*4*sf.w+4*min(dirty.Max.X, sf.w)])
			clear(row[n:])
		}
	}
}

// canHWScale reports whether (w, h, stride) satisfies Apple DCP's linear
// hardware scaler constraints (Asahi plane.c: >=32x32, 64-byte aligned pitch,
// up to 4x upscale / 2x downscale, fits in scanout buffer).
func (s *screen) canHWScale(w, h, stride int) bool {
	if s.noHWScale || w < 32 || h < 32 || stride < w*4 || stride&63 != 0 {
		return false
	}
	if s.size.X > w*4 || s.size.Y > h*4 || w > s.size.X*2 || h > s.size.Y*2 {
		return false
	}
	return stride*h <= 4*s.size.X*s.size.Y
}

// presentScaled uploads a BGRA8 render buffer (w×h, stride) directly into the
// back DMA scanout buffer across all CPU cores and submits an asynchronous
// 120 Hz ProMotion swap so the caller can immediately render the next frame
// while DCP waits for vsync. When supported (e.g. 1728×1117 -> 3456×2234),
// DCP scales in silicon with zero CPU blit and 4× less DMA write bandwidth; if
// DCP ever rejects a scaled swap, it falls back automatically to a parallel
// direct 2× blit into the DMA scanout buffer.
func (s *screen) presentScaled(ctx context.Context, sf *surface, src []byte, w, h, srcStride int) error {
	if w <= 0 || h <= 0 || srcStride < w*4 || len(src) < h*srcStride {
		return errors.New("dcp: invalid scaled frame dimensions")
	}
	if s.x.poweredOff.Load() {
		s.stale = [2]gpu.Areas{s.all(), s.all()}
		return nil
	}
	// Wait for the previous frame's swap_complete so the other scanout buffer
	// is guaranteed idle before we write into it.
	if err := s.finishPendingLocked(ctx); err != nil {
		return err
	}
	if s.shown != sf {
		return nil
	}
	back := 0
	if s.front == 0 {
		back = 1
	}
	b := s.bufs[back].Bytes

	// Fast path 1: Apple DCP hardware scaler (4x less DMA bandwidth, 0 CPU upscale).
	if s.canHWScale(w, h, srcStride) {
		t0 := time.Now()
		gpu.ParallelCopyRect(b, srcStride, src, srcStride, w*4, h)
		s.copyT, s.copyB = time.Since(t0), w*h*4

		err := s.submit(ctx, back, w, h, srcStride, s.all())
		if err == nil {
			s.hwScaled, s.pending.direct = true, true
			s.changed()
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		// Automatic fail-safe: DCP firmware rejected scaled swap; disable HW
		// scaling and immediately present via full-panel direct parallel blit.
		s.noHWScale = true
		s.x.event("hw scale %dx%d->%dx%d unsupported (%v), falling back to parallel direct blit", w, h, s.size.X, s.size.Y, err)
	}

	// Fast path 2 (fallback or exact 1:1): write directly into DMA scanout
	// buffer across all cores with zero intermediate sf.pix copy.
	dstride := 4 * s.size.X
	t0 := time.Now()
	if w == s.size.X && h == s.size.Y {
		gpu.ParallelCopyRect(b, dstride, src, srcStride, dstride, h)
	} else if w*2 == s.size.X && h*2 == s.size.Y {
		gpu.ParallelBlit2x(b, dstride, src, w, h, srcStride)
	} else {
		// Arbitrary non-2x fallback: copy/scale row-by-row via L1 staging row.
		rowBuf := make([]byte, dstride)
		xOff := make([]int, s.size.X)
		for x := 0; x < s.size.X; x++ {
			xOff[x] = ((x * w) / s.size.X) * 4
		}
		prevSY := -1
		for y := 0; y < s.size.Y; y++ {
			sy := (y * h) / s.size.Y
			if sy != prevSY {
				prevSY = sy
				srow := src[sy*srcStride:]
				for x, si := range xOff {
					rowBuf[x*4+0] = srow[si+0]
					rowBuf[x*4+1] = srow[si+1]
					rowBuf[x*4+2] = srow[si+2]
					rowBuf[x*4+3] = 0xff
				}
			}
			copy(b[y*dstride:(y+1)*dstride], rowBuf)
		}
	}
	s.copyT, s.copyB = time.Since(t0), 4*s.size.X*s.size.Y

	if err := s.submit(ctx, back, s.size.X, s.size.Y, dstride, s.all()); err != nil {
		return err
	}
	s.hwScaled, s.pending.direct = false, true
	s.changed()
	return nil
}

// reswap swaps what is on screen in again (iBoot's buffer or the front
// one), unchanged: a brightness change takes effect with it.
func (s *screen) reswap(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.x.poweredOff.Load() {
		return nil
	}
	if err := s.finishPendingLocked(ctx); err != nil {
		return err
	}
	if s.front < 0 {
		_, err := s.x.SwapBoot(ctx, 0)
		return err
	}
	if err := s.submit(ctx, s.front, s.frontW, s.frontH, s.frontStride, gpu.Areas{}); err != nil {
		return err
	}
	return s.finishPendingLocked(ctx)
}

func (s *screen) status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	on := "iBoot's framebuffer (console)"
	if s.front >= 0 {
		on = fmt.Sprintf("godeep buffer %d", s.front)
		if s.hwScaled {
			on += " (hw-scaled)"
		}
	}
	ptr := "hidden"
	switch {
	case s.ptrErr != nil:
		ptr = s.ptrErr.Error()
	case s.ptrOn:
		ptr = fmt.Sprintf("at %v", s.ptr.at)
	}
	return fmt.Sprintf("display %dx%d, notch %v, on screen: %s, pointer %s (%d swaps of its own), %d frames, last swap %v, last copy %v for %d KB",
		s.size.X, s.size.Y, s.notch, on, ptr, s.ptrSwaps, s.frames, s.last.Round(10*time.Microsecond), s.copyT.Round(10*time.Microsecond), s.copyB>>10)
}

// SnapshotPixels copies the shown surface as B, G, R, X bytes (debugd).
func (s *screen) SnapshotPixels() ([]byte, int, image.Point) { return s.SnapshotInto(nil) }

// SnapshotInto is SnapshotPixels in the memory of buf, if that is enough.
func (s *screen) SnapshotInto(buf []byte) ([]byte, int, image.Point) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shown == nil {
		return nil, 0, image.Point{}
	}
	return append(buf[:0], s.shown.pix...), 4 * s.shown.w, image.Pt(s.shown.w, s.shown.h)
}

type surface struct {
	s    *screen
	w, h int
	pix  []byte
}

func (f *surface) Bounds() image.Rectangle { return image.Rect(0, 0, f.w, f.h) }
func (f *surface) Pix() []byte             { return f.pix }
func (f *surface) Stride() int             { return 4 * f.w }

func (f *surface) Present(ctx context.Context, r image.Rectangle) error {
	return f.PresentAreas(ctx, []image.Rectangle{r})
}

// PresentAreas implements gpu.AreasPresenter: one swap for all of them.
func (f *surface) PresentAreas(ctx context.Context, damage []image.Rectangle) error {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if f.s.shown != f {
		return nil
	}
	return f.s.present(ctx, f, damage...)
}

// PresentScaled implements gpu.ScaledPresenter for direct hardware-scaled
// 120 Hz async-pipelined presentation on Apple DCP.
func (f *surface) PresentScaled(ctx context.Context, src []byte, w, h, stride int) error {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if f.s.shown != f {
		return nil
	}
	return f.s.presentScaled(ctx, f, src, w, h, stride)
}

var _ gpu.ScaledPresenter = (*surface)(nil)
