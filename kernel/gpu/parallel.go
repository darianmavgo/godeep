package gpu

import (
	"context"
	"encoding/binary"
	"image"
	"runtime"
	"sync"
	"sync/atomic"

	"godeep/kernel/proc"
)

// Bands runs fn over r split into horizontal bands, one goroutine of p per
// core (GOMAXPROCS), and returns when every band is drawn: the CPU's cores
// as the "GPU". fn must touch only the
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

// MaxPoolWorkers is the upper bound on persistent strip-pool workers.
const MaxPoolWorkers = 16

type stripPool struct {
	mu      sync.Mutex
	workers []chan struct{}
	scratch [MaxPoolWorkers][]byte

	fn        func(wid, strip int)
	numStrips int
	next      atomic.Int32
	remaining atomic.Int32
	done      chan struct{}
}

var sharedPool = &stripPool{
	done: make(chan struct{}, 1),
}

// ParallelStrips runs fn(wid, 0..numStrips-1) across up to GOMAXPROCS cores
// using a persistent, zero-allocation work-stealing worker pool. wid is a
// unique worker index in [0, MaxPoolWorkers) safe for lock-free worker-local
// scratch indexing. Dynamic strip claiming keeps heterogeneous cores (Apple
// M1 Pro's 8 Firestorm P-cores + 2 Icestorm E-cores) load-balanced.
func ParallelStrips(numStrips int, fn func(wid, strip int)) {
	if numStrips <= 0 {
		return
	}
	p := sharedPool
	p.mu.Lock()
	defer p.mu.Unlock()

	procs := runtime.GOMAXPROCS(0)
	if numStrips == 1 || procs <= 1 {
		for s := 0; s < numStrips; s++ {
			fn(0, s)
		}
		return
	}

	want := min(procs-1, MaxPoolWorkers-1)
	for len(p.workers) < want {
		wid := len(p.workers) + 1
		kick := make(chan struct{}, 1)
		p.workers = append(p.workers, kick)
		go p.workerLoop(wid, kick)
	}

	active := min(want, numStrips-1)
	p.fn = fn
	p.numStrips = numStrips
	p.next.Store(0)
	p.remaining.Store(int32(active + 1))

	for i := 0; i < active; i++ {
		p.workers[i] <- struct{}{}
	}
	p.drain(0)
	<-p.done
	p.fn = nil
}

func (p *stripPool) workerLoop(wid int, kick <-chan struct{}) {
	for range kick {
		p.drain(wid)
	}
}

func (p *stripPool) drain(wid int) {
	fn := p.fn
	n := int32(p.numStrips)
	for {
		s := p.next.Add(1) - 1
		if s >= n {
			break
		}
		fn(wid, int(s))
	}
	if p.remaining.Add(-1) == 0 {
		p.done <- struct{}{}
	}
}

// ParallelCopyRect copies h rows of rowBytes from src to dst across all CPU
// cores using dynamic work-stealing strips. Safe for write-only DMA targets
// (never reads dst).
func ParallelCopyRect(dst []byte, dstride int, src []byte, sstride, rowBytes, h int) {
	if h <= 0 || rowBytes <= 0 {
		return
	}
	if dstride == rowBytes && sstride == rowBytes {
		numStrips := min(32, max(1, h/16))
		ParallelStrips(numStrips, func(_, s int) {
			y0 := s * h / numStrips
			y1 := (s + 1) * h / numStrips
			copy(dst[y0*dstride:y1*dstride], src[y0*sstride:y1*sstride])
		})
		return
	}
	numStrips := min(32, h)
	ParallelStrips(numStrips, func(_, s int) {
		y0 := s * h / numStrips
		y1 := (s + 1) * h / numStrips
		for y := y0; y < y1; y++ {
			copy(dst[y*dstride:y*dstride+rowBytes], src[y*sstride:y*sstride+rowBytes])
		}
	})
}

// ParallelBlit2x copies a BGRA8 buffer (srcW×srcH) into dst (2× upscale:
// srcW*2 × srcH*2) across all CPU cores using a persistent worker-local
// L1-cached staging row so destination writes are pure sequential 64-byte
// bursts with zero reads from dst (essential when dst is NormalNC DMA memory)
// and zero per-frame allocations.
func ParallelBlit2x(dst []byte, dstride int, src []byte, srcW, srcH, srcStride int) {
	if srcW <= 0 || srcH <= 0 {
		return
	}
	rowBytes := srcW * 8
	numStrips := min(32, srcH)
	ParallelStrips(numStrips, func(wid, s int) {
		rowBuf := sharedPool.scratch[wid]
		if len(rowBuf) < rowBytes {
			rowBuf = make([]byte, rowBytes)
			sharedPool.scratch[wid] = rowBuf
		}
		rowBuf = rowBuf[:rowBytes]
		_ = rowBuf[rowBytes-1]

		y0 := s * srcH / numStrips
		y1 := (s + 1) * srcH / numStrips
		for sy := y0; sy < y1; sy++ {
			srow := src[sy*srcStride : sy*srcStride+srcW*4]
			_ = srow[srcW*4-1]
			for sx := 0; sx < srcW; sx++ {
				p := uint64(binary.LittleEndian.Uint32(srow[sx*4:])) | 0xff000000
				binary.LittleEndian.PutUint64(rowBuf[sx*8:], p|(p<<32))
			}
			d0 := dst[(sy*2)*dstride : (sy*2)*dstride+rowBytes]
			d1 := dst[(sy*2+1)*dstride : (sy*2+1)*dstride+rowBytes]
			copy(d0, rowBuf)
			copy(d1, rowBuf)
		}
	})
}

// CopyRows copies h rows of rowBytes, on several cores if that is worth
// waking them.
func CopyRows(dst []byte, dstride int, src []byte, sstride, rowBytes, h int) {
	if rowBytes*h >= 1<<19 {
		ParallelCopyRect(dst, dstride, src, sstride, rowBytes, h)
		return
	}
	for y := 0; y < h && rowBytes > 0; y++ {
		copy(dst[y*dstride:y*dstride+rowBytes], src[y*sstride:y*sstride+rowBytes])
	}
}
