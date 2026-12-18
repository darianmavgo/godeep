package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
)

// The HDMI port shows what the built-in panel shows. Nothing is copied:
// both coprocessors' DARTs map godeep's DMA window at the same bus address,
// so the port's display pipe reads the panel's own scanout buffer (or
// iBoot's framebuffer, while the console is on screen) and its scaler fits
// it to the monitor. The panel draws its next frame into the buffer the
// monitor may still be reading, so fast motion can tear there.

// follow returns a channel that receives after every change of what is on
// the panel (one is kept if the reader is slow), until ctx ends.
func (s *screen) follow(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	if s.followers == nil {
		s.followers = map[chan struct{}]struct{}{}
	}
	s.followers[ch] = struct{}{}
	s.mu.Unlock()
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		delete(s.followers, ch)
		s.mu.Unlock()
	})
	return ch
}

// changed tells the followers. Called with s.mu held.
func (s *screen) changed() {
	for ch := range s.followers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// showing is the surface on the panel, or on its way there. ok is false
// while that is iBoot's framebuffer.
func (s *screen) showing() (sf iomfb.Surface, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, w, h, stride := s.front, s.frontW, s.frontH, s.frontStride
	if s.pending.active {
		i, w, h, stride = s.pending.bufIdx, s.pending.width, s.pending.height, s.pending.stride
	}
	if i < 0 || s.bufs[i] == nil || w <= 0 || h <= 0 {
		return sf, false
	}
	return iomfb.Surface{IOVA: s.bufs[i].Bus, Format: iomfb.FormatBGRA, Width: w, Height: h, Stride: stride, Src: image.Rect(0, 0, w, h)}, true
}

// bootSurface is iBoot's framebuffer at its address in the display DARTs.
func bootSurface(b BootFB) (sf iomfb.Surface, ok bool) {
	if b.Bus == 0 || b.Width == 0 || b.Height == 0 {
		return sf, false
	}
	format := iomfb.FormatL10R
	if b.Format == "a8r8g8b8" || b.Format == "x8r8g8b8" {
		format = iomfb.FormatBGRA
	}
	return iomfb.Surface{IOVA: b.Bus, Format: format, Width: b.Width, Height: b.Height, Stride: b.Stride, Src: image.Rect(0, 0, b.Width, b.Height)}, true
}

// region is the framebuffer's mapping, for another coprocessor's DART.
func (b BootFB) region() []dart.Region {
	if b.Bus == 0 || b.Size == 0 {
		return nil
	}
	return []dart.Region{{Phys: b.Phys, Bus: b.Bus, Size: b.Size}}
}

// The display's scaler makes a layer at most about twice smaller
// ("min_scale=1/2" in its refusal), though it took 2.07 (3456 wide on 1670,
// 2026-12-17). shrinkNum/shrinkDen is what shrinkable allows.
const shrinkNum, shrinkDen = 9, 4

// shrinkable is the middle of src that the scaler can bring down to dst: all
// of it unless that is more than 2.25 times dst (a 3456x2234 panel on a
// 640x480 monitor, which the firmware refuses).
func shrinkable(src image.Rectangle, dst image.Point) image.Rectangle {
	w, h := min(src.Dx(), dst.X*shrinkNum/shrinkDen), min(src.Dy(), dst.Y*shrinkNum/shrinkDen)
	at := src.Min.Add(image.Pt((src.Dx()-w)/2&^1, (src.Dy()-h)/2&^1))
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
}

// fit is the largest rectangle of src's shape centred on the monitor, in
// whole pairs of pixels.
func fit(src, monitor image.Point) image.Rectangle {
	if src.X <= 0 || src.Y <= 0 || monitor.X <= 0 || monitor.Y <= 0 {
		return image.Rectangle{}
	}
	w, h := monitor.X, monitor.X*src.Y/src.X
	if h > monitor.Y {
		w, h = monitor.Y*src.X/src.Y, monitor.Y
	}
	w, h = w&^1, h&^1
	at := image.Pt((monitor.X-w)/2, (monitor.Y-h)/2)
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
}

// findPanel keeps looking for the built-in panel's screen and hands each
// one it finds to watch: dcp0 becomes a display only once IOMFB is up, and
// again after a restart.
func (h *HDMI) findPanel(ctx context.Context, lookup func(context.Context, string) (any, error)) {
	var last *screen
	for {
		if v, err := lookup(ctx, "dcp0"); err == nil {
			if p, ok := v.(*Display); ok && p.screen != last {
				last = p.screen
				select {
				case h.panels <- last:
				case <-ctx.Done():
					return
				}
			}
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

// mirror puts what the panel shows on the monitor.
func (h *HDMI) mirror(ctx context.Context, m iomfb.Mode) error {
	var sf iomfb.Surface
	ok := false
	h.mu.Lock()
	panel := h.panel
	h.mu.Unlock()
	if panel != nil {
		sf, ok = panel.showing()
	}
	if !ok {
		if sf, ok = bootSurface(h.cfg.Console); !ok {
			return errors.New("nothing to show: no built-in panel and no boot framebuffer")
		}
	}
	sf.ID, sf.Opaque = 1, true
	sf.Dst = fit(sf.Src.Size(), image.Pt(m.Width, m.Height))
	sf.Src = shrinkable(sf.Src, sf.Dst.Size())
	sw := iomfb.Swap{Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: &sf}}
	if panel != nil && !h.ptrRefused {
		sw.Surfaces[1] = h.pointer(panel, sf.Dst, image.Pt(m.Width, m.Height))
	}
	if sw.Surfaces[1] == nil && h.ptrOn {
		sw.Clear = 1 << 1
	}
	d, err := h.disp.Swap(ctx, sw)
	if sw.Surfaces[1] != nil && errors.Is(err, errRefused) {
		h.logf("hdmi: no pointer on the monitor: %v", err)
		h.ptrRefused = true
		sw.Surfaces[1], sw.Clear = nil, 1<<1
		d, err = h.disp.Swap(ctx, sw)
	}
	if err == nil {
		h.ptrOn = sw.Surfaces[1] != nil
	}
	if err != nil {
		return fmt.Errorf("mirror %dx%d at %v: %w", sf.Width, sf.Height, sf.Dst, err)
	}
	h.mu.Lock()
	h.mirrored++
	h.showing = "mirrored"
	h.mirrorLine = fmt.Sprintf("mirrors the built-in panel: %dx%d shown at %v, %d frames, last swap %v", sf.Width, sf.Height, sf.Dst, h.mirrored, d.Round(10*time.Microsecond))
	h.mu.Unlock()
	return nil
}

// pointer is the panel's pointer where the panel's picture is in dst; nil
// while the panel shows none. The image is shrunk to the picture's size, the
// surface isn't: a smaller blended one could crash the firmware.
func (h *HDMI) pointer(panel *screen, dst image.Rectangle, monitor image.Point) *iomfb.Surface {
	panel.mu.Lock()
	src, size, on := panel.ptr, panel.size, panel.ptrOn
	panel.mu.Unlock()
	if !on || src.img == nil || dst.Empty() {
		return nil
	}
	if err := h.ptr.alloc(h.disp.alloc); err != nil {
		h.logf("hdmi: %v", err)
		return nil
	}
	w := min(dst.Dx(), size.X) // never larger than on the panel
	if h.ptr.img == nil || h.ptrGen != src.gen || h.ptrWidth != w {
		h.ptr.set(shrink(src.img, w, size.X), src.hot.Mul(w).Div(size.X), image.Point{})
		h.ptrGen, h.ptrWidth = src.gen, w
	}
	h.ptr.at = dst.Min.Add(image.Pt(src.at.X*dst.Dx()/size.X, src.at.Y*dst.Dy()/size.Y))
	return h.ptr.surface(monitor)
}

// mirrorTest shows a second of moving pictures on the built-in panel and
// counts how many of its frames reached the monitor.
func (h *HDMI) mirrorTest(ctx context.Context) (string, error) {
	count := func() (int, string, *screen) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.mirrored, h.mirrorLine, h.panel
	}
	var panel *screen
	for end := time.Now().Add(5 * time.Second); panel == nil; {
		if _, _, panel = count(); panel != nil {
			break
		}
		if time.Now().After(end) {
			return "", errors.New("the built-in panel never became a display to mirror")
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel() // the panel goes back to what it showed
	size := panel.Size()
	g, err := panel.NewSurface(sctx, size.X, size.Y)
	if err != nil {
		return "", err
	}
	testCard(g.Pix(), size.X, size.Y, g.Stride())
	if err := panel.Show(sctx, g); err != nil {
		return "", fmt.Errorf("the panel's picture: %w", err)
	}
	before, _, _ := count()
	var box image.Rectangle
	const frames = 120
	t0 := time.Now()
	for i := range frames {
		old := box
		cardRows(g.Pix(), size.X, size.Y, g.Stride(), old)
		box = boxAt(i, size.X, size.Y)
		fill(g.Pix(), g.Stride(), box, 0xffffffff)
		if err := g.Present(sctx, old.Union(box)); err != nil {
			return "", fmt.Errorf("the panel's frame %d: %w", i, err)
		}
	}
	took := time.Since(t0)
	after, line, _ := count()
	note := fmt.Sprintf("%d panel frames in %v, %d of them on the monitor; %s", frames, took.Round(time.Millisecond), after-before, line)
	// Never more than the monitor's refreshes; at least every third of them.
	if need := int(took.Seconds() * 20); after-before < max(need, 5) {
		return "", fmt.Errorf("the monitor doesn't follow the panel: %s", note)
	}
	return note, nil
}
