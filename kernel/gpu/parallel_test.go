package gpu

import (
	"encoding/binary"
	"sync"
	"testing"
)

func TestParallelCopyRectAndBlit2x(t *testing.T) {
	const w, h = 96, 65
	src := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			src[off+0] = byte(x * 3)
			src[off+1] = byte(y * 5)
			src[off+2] = byte((x + y) * 7)
			src[off+3] = 0x80 // Blit2x sets alpha to 0xff
		}
	}

	// Verify ParallelCopyRect with both packed and padded strides.
	dstCopy := make([]byte, (w+7)*h*4)
	ParallelCopyRect(dstCopy, (w+7)*4, src, w*4, w*4, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w*4; x++ {
			if got, want := dstCopy[y*(w+7)*4+x], src[y*w*4+x]; got != want {
				t.Fatalf("ParallelCopyRect mismatch at y=%d x=%d: got %#x want %#x", y, x, got, want)
			}
		}
	}

	// Verify ParallelBlit2x pixel doubling across all 4 quadrants of each 2x2 block.
	dw, dh := w*2, h*2
	dst2x := make([]byte, dw*dh*4)
	ParallelBlit2x(dst2x, dw*4, src, w, h, w*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			want := binary.LittleEndian.Uint32(src[(y*w+x)*4:]) | 0xff000000
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					got := binary.LittleEndian.Uint32(dst2x[((y*2+dy)*dw+(x*2+dx))*4:])
					if got != want {
						t.Fatalf("ParallelBlit2x mismatch at src(%d,%d) sub(%d,%d): got %#x want %#x", x, y, dx, dy, got, want)
					}
				}
			}
		}
	}

	// Verify concurrent callers serialize cleanly with zero races.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, dw*dh*4)
			ParallelBlit2x(buf, dw*4, src, w, h, w*4)
		}()
	}
	wg.Wait()
}
