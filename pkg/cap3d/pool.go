package cap3d

import "godeep/kernel/gpu"

const maxPoolWorkers = gpu.MaxPoolWorkers

type poolAdapter struct{}

var globalPool poolAdapter

func (poolAdapter) run(numStrips int, fn func(wid, strip int)) {
	gpu.ParallelStrips(numStrips, fn)
}

// ParallelBlit2x delegates to gpu.ParallelBlit2x.
func ParallelBlit2x(dst []byte, dstride int, src []byte, srcW, srcH, srcStride int) {
	gpu.ParallelBlit2x(dst, dstride, src, srcW, srcH, srcStride)
}

// ParallelCopyRect delegates to gpu.ParallelCopyRect.
func ParallelCopyRect(dst []byte, dstride int, src []byte, sstride, rowBytes, h int) {
	gpu.ParallelCopyRect(dst, dstride, src, sstride, rowBytes, h)
}
