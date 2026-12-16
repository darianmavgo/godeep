package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	"godeep/kernel/gpu"
)

// SelfTest (selftest TestDCP): the firmware is up, IOMFB finished its start
// sequence, and a swap of iBoot's own framebuffer completes. The note says
// how long the firmware ever waited for an answer: it crashes itself when
// that gets to about 90 ms.
func (s *Status) SelfTest(ctx context.Context) (string, error) {
	x := s.disp
	if x == nil {
		return "", errors.New("no display state")
	}
	for s.pending.Load() {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return "", fmt.Errorf("IOMFB still starting: %s", strings.Join(x.lines(), "; "))
		}
	}
	if x.conn == nil {
		return "", errors.New("IOMFB was never started (godeep.noiomfb?)")
	}
	st := x.conn.Stats()
	x.mu.Lock()
	modes := len(x.modes)
	x.mu.Unlock()
	switch {
	case st.Err != nil:
		return "", st.Err
	case modes == 0:
		return "", errors.New("the firmware listed no display modes")
	}
	note := fmt.Sprintf("%d modes; %d calls, %d callbacks, slowest answer %v (%s)", modes, st.Calls, st.Callbacks, st.Slowest, st.SlowestCallback)
	if x.cfg.Boot.Width == 0 {
		return note, nil
	}
	took, err := x.SwapBoot(ctx, 0)
	if err != nil {
		return "", fmt.Errorf("swap: %w (%s)", err, note)
	}
	note = fmt.Sprintf("%s; swap completed in %v", note, took)
	if x.scr == nil {
		return note, nil
	}
	motion, err := x.scr.motionTest(ctx)
	if err != nil {
		return "", fmt.Errorf("%w (%s)", err, note)
	}
	return note + "; " + motion, nil
}

// motionTest is motion, again when something else (the desktop, starting)
// took the screen meanwhile.
func (s *screen) motionTest(ctx context.Context) (string, error) {
	for tries := 1; ; tries++ {
		note, lost, err := s.motion(ctx)
		if err == nil || !lost || tries == 3 {
			return note, err
		}
		s.x.event("test: the screen was taken over (%v): again", err)
	}
}

// motion draws a moving box for a second, then moves only the pointer
// for another, into every corner and past the edges. Frames must reach the
// panel one refresh apart, and pointer moves must copy no pixels. That
// nothing tears on the glass takes a person (or a camera) to see.
func (s *screen) motion(ctx context.Context) (note string, lost bool, err error) {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel() // the panel goes back to what it showed
	size := s.size
	g, err := s.NewSurface(sctx, size.X, size.Y)
	if err != nil {
		return "", false, err
	}
	testCard(g.Pix(), size.X, size.Y, g.Stride())
	if err := s.Show(sctx, g); err != nil {
		return "", false, fmt.Errorf("the test picture: %w", err)
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if lost = gpu.Surface(s.shown) != g; lost && err == nil {
			err = errors.New("another program took the screen")
		}
	}()
	refresh := time.Second / 60
	if s.x.has120Hz() {
		refresh = time.Second / 120
	}
	var box image.Rectangle
	frame := func(i int) error {
		old := box
		cardRows(g.Pix(), size.X, size.Y, g.Stride(), old)
		box = boxAt(i, size.X, size.Y)
		fill(g.Pix(), g.Stride(), box, 0xffffffff)
		return g.Present(sctx, old.Union(box))
	}
	const frames = 120
	seen := s.x.vsync(sctx)
	var gaps []time.Duration
	var last time.Time
	for i := range frames {
		if err := frame(i); err != nil {
			return "", false, fmt.Errorf("frame %d: %w", i, err)
		}
		select {
		case t := <-seen:
			if !last.IsZero() {
				gaps = append(gaps, t.Sub(last))
			}
			last = t
		default:
			return "", false, fmt.Errorf("frame %d returned before it was on the panel", i)
		}
	}
	slices.Sort(gaps)
	mid, worst := gaps[len(gaps)/2], gaps[len(gaps)-1]
	note = fmt.Sprintf("%d frames, %v apart (shortest %v, longest %v)", frames,
		mid.Round(10*time.Microsecond), gaps[0].Round(10*time.Microsecond), worst.Round(10*time.Microsecond))
	if mid < refresh*3/4 { // the panel can't show them this fast: some were never whole
		return "", false, fmt.Errorf("frames don't wait for the panel's refresh: %s", note)
	}

	// The pointer: a filled square, so an error in its place or edges shows.
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for i := range 40 * 40 {
		img.SetNRGBA(i%40, i/40, color.NRGBA{R: 0xff, A: 0xc0})
	}
	s.mu.Lock()
	prev, prevErr := s.ptr, s.ptrErr
	swaps0, copied := s.ptrSwaps, s.copyT
	s.mu.Unlock()
	if prevErr != nil {
		return "", false, prevErr
	}
	defer func() { // the desktop's own pointer
		s.mu.Lock()
		s.ptr.set(prev.img, prev.hot, prev.at)
		s.ptrMoved()
		s.mu.Unlock()
	}()
	if err := s.SetCursor(sctx, img, image.Pt(5, 5), image.Pt(size.X/2, size.Y/2)); err != nil {
		return "", false, fmt.Errorf("pointer: %w", err)
	}
	corners := []image.Point{{}, {X: size.X - 1}, {X: size.X - 1, Y: size.Y - 1}, {Y: size.Y - 1}, {}}
	const steps = 60
	t0 := time.Now()
	for i := range steps * (len(corners) - 1) {
		a, b := corners[i/steps], corners[i/steps+1]
		if err := s.MoveCursor(sctx, a.Add(b.Sub(a).Mul(i%steps+1).Div(steps))); err != nil {
			return "", false, fmt.Errorf("pointer move %d: %w", i, err)
		}
		select {
		case <-time.After(refresh / 2):
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
	}
	took := time.Since(t0)
	select { // the last move's own swap
	case <-time.After(pointerDelay + 4*refresh):
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
	s.mu.Lock()
	err = s.finishPendingLocked(ctx)
	swaps, on, perr, sameCopy := s.ptrSwaps-swaps0, s.ptrOn, s.ptrErr, s.copyT == copied
	s.mu.Unlock()
	note += fmt.Sprintf("; pointer: %d swaps in %v", swaps, took.Round(time.Millisecond))
	switch {
	case err != nil:
		return "", false, fmt.Errorf("pointer: %w (%s)", err, note)
	case perr != nil:
		return "", false, perr
	case !on || swaps < int(took/refresh)/4:
		return "", false, fmt.Errorf("the pointer doesn't follow its moves: %s", note)
	case !sameCopy:
		return "", false, fmt.Errorf("moving the pointer copied pixels: %s", note)
	}
	// Frames and pointer together, for the swaps that carry both.
	for i := range 30 {
		if err := s.MoveCursor(sctx, image.Pt(size.X/2+8*i, size.Y/2)); err != nil {
			return "", false, err
		}
		if err := frame(i); err != nil {
			return "", false, fmt.Errorf("frame %d with the pointer: %w", i, err)
		}
	}
	return note, false, nil
}
