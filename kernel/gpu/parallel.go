package gpu

import (
	"context"
	"image"
	"runtime"
	"sync"

	"godeep/kernel/proc"
)

// Bands runs fn over r split into horizontal bands, one goroutine of p per
// core (GOMAXPROCS), and returns when every band is drawn: the CPU's cores
// as the "GPU" (docs/GoGpuSupport.md option 4). fn must touch only the
// pixels of its band. It returns ctx's error if ctx ends first (bands
// still running finish on their own), or proc.ErrKilled if p is dying.
func Bands(ctx context.Context, p *proc.Proc, r image.Rectangle, fn func(band image.Rectangle)) error {
	n := min(runtime.GOMAXPROCS(0), max(1, r.Dy()))
	if n <= 1 || p == nil {
		fn(r)
		return nil
	}
	var wg sync.WaitGroup
	for i := range n {
		band := image.Rect(r.Min.X, r.Min.Y+i*r.Dy()/n, r.Max.X, r.Min.Y+(i+1)*r.Dy()/n)
		wg.Add(1)
		if !p.Go(func(context.Context) { defer wg.Done(); fn(band) }) {
			wg.Done()
			wg.Wait()
			return proc.ErrKilled
		}
	}
	done := make(chan struct{})
	if !p.Go(func(context.Context) { wg.Wait(); close(done) }) {
		wg.Wait()
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
