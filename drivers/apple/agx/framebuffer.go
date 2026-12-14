package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// FrameStats reports one completed AGX compute framebuffer pass.
type FrameStats struct {
	Stamp       uint32
	Elapsed     time.Duration
	Pixels      int
	GPUDuration uint64
}

// FrameBuffer is a persistent UAT-mapped BGRA8 pixel buffer backed by an
// isolated user GPU VM. Reusing one FrameBuffer across frames avoids per-frame
// VM allocation and TLB flushes while executing real G13S compute shaders on
// every frame.
type FrameBuffer struct {
	g      *GPU
	vm     *VM
	obj    *Object
	w, h   int
	stride int
	size   int
}

// NewFrameBuffer allocates a W×H BGRA8 pixel buffer mapped into a user GPU VM.
func (g *GPU) NewFrameBuffer(ctx context.Context, w, h int) (*FrameBuffer, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("agx: invalid framebuffer size %dx%d", w, h)
	}
	if err := g.WaitReady(ctx); err != nil {
		return nil, fmt.Errorf("agx: firmware not ready: %w", err)
	}
	vm, err := g.NewVM(ctx)
	if err != nil {
		return nil, fmt.Errorf("agx: new VM: %w", err)
	}
	stride := w * 4
	size := stride * h
	obj, err := vm.Alloc(size, ProtGPUSharedRW)
	if err != nil {
		_ = vm.Close(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("agx: alloc %dx%d framebuffer: %w", w, h, err)
	}
	return &FrameBuffer{
		g:      g,
		vm:     vm,
		obj:    obj,
		w:      w,
		h:      h,
		stride: stride,
		size:   size,
	}, nil
}

// Width returns the framebuffer width in pixels.
func (fb *FrameBuffer) Width() int { return fb.w }

// Height returns the framebuffer height in pixels.
func (fb *FrameBuffer) Height() int { return fb.h }

// Stride returns the row stride in bytes (Width * 4).
func (fb *FrameBuffer) Stride() int { return fb.stride }

// Bytes returns the live CPU-visible BGRA8 pixel slice backed by GPU DMA memory.
func (fb *FrameBuffer) Bytes() []byte {
	if fb.obj == nil {
		return nil
	}
	return fb.obj.Bytes()[:fb.size]
}

// DiagStats returns live DMA diagnostics for this framebuffer's user VM and
// the GPU's bump-only kernel allocator.
func (fb *FrameBuffer) DiagStats() (vmBytes, vmObjs, kernBytes int) {
	if fb.vm != nil {
		vmBytes, vmObjs = fb.vm.Stats()
	}
	if fb.g != nil {
		kernBytes = fb.g.KernelAllocBytes()
	}
	return vmBytes, vmObjs, kernBytes
}

// Close releases the underlying user GPU VM and its mapped pixel buffer.
func (fb *FrameBuffer) Close(ctx context.Context) error {
	if fb.vm == nil {
		return nil
	}
	vm := fb.vm
	fb.vm = nil
	fb.obj = nil
	return vm.Close(ctx)
}

// ComputeWave executes a single real G13S ShaderSeq32 compute pass across the
// entire framebuffer (used for a compact live GPU wave strip copied once into
// a cached RAM render target without stalling CPU rasterization on NormalNC DMA).
func (fb *FrameBuffer) ComputeWave(ctx context.Context, waveSeed uint32) (FrameStats, error) {
	if fb.vm == nil || fb.obj == nil || fb.g == nil {
		return FrameStats{}, errors.New("agx: framebuffer closed")
	}
	pixels := fb.w * fb.h
	var uni [12]byte
	binary.LittleEndian.PutUint64(uni[0:8], fb.obj.VA)
	binary.LittleEndian.PutUint32(uni[8:12], waveSeed)

	t0 := time.Now()
	res, err := fb.g.SubmitCompute(ctx, ComputeJob{
		VM:       fb.vm,
		Shader:   ShaderSeq32,
		Global:   [3]uint32{uint32(pixels), 1, 1},
		Group:    [3]uint32{64, 1, 1},
		Uniforms: uni[:],
	})
	if err != nil {
		return FrameStats{}, fmt.Errorf("agx: seq32 wave: %w", err)
	}
	return FrameStats{
		Stamp:       res.Stamp,
		Elapsed:     time.Since(t0),
		Pixels:      pixels,
		GPUDuration: res.EndTS - res.StartTS,
	}, nil
}

// ClearAndStrip executes real G13S compute shaders directly on the framebuffer:
//  1. ShaderFill32 clears all W×H pixels to bgBGRA (little-endian BGRA8).
//  2. If stripRows > 0, ShaderSeq32 writes a live GPU-computed color wave into
//     the top stripRows scanlines using waveSeed so real shader-core output is
//     visibly animated on every frame.
func (fb *FrameBuffer) ClearAndStrip(ctx context.Context, bgBGRA, waveSeed uint32, stripRows int) (FrameStats, error) {
	if fb.vm == nil || fb.obj == nil || fb.g == nil {
		return FrameStats{}, errors.New("agx: framebuffer closed")
	}
	pixels := fb.w * fb.h
	var uni [12]byte
	binary.LittleEndian.PutUint64(uni[0:8], fb.obj.VA)
	binary.LittleEndian.PutUint32(uni[8:12], bgBGRA)

	t0 := time.Now()
	res, err := fb.g.SubmitCompute(ctx, ComputeJob{
		VM:       fb.vm,
		Shader:   ShaderFill32,
		Global:   [3]uint32{uint32(pixels), 1, 1},
		Group:    [3]uint32{64, 1, 1},
		Uniforms: uni[:],
	})
	if err != nil {
		return FrameStats{}, fmt.Errorf("agx: fill32 clear: %w", err)
	}
	stats := FrameStats{
		Stamp:       res.Stamp,
		Elapsed:     time.Since(t0),
		Pixels:      pixels,
		GPUDuration: res.EndTS - res.StartTS,
	}

	if stripRows > 0 {
		if stripRows > fb.h {
			stripRows = fb.h
		}
		stripPixels := fb.w * stripRows
		binary.LittleEndian.PutUint64(uni[0:8], fb.obj.VA)
		binary.LittleEndian.PutUint32(uni[8:12], waveSeed)
		sres, err := fb.g.SubmitCompute(ctx, ComputeJob{
			VM:       fb.vm,
			Shader:   ShaderSeq32,
			Global:   [3]uint32{uint32(stripPixels), 1, 1},
			Group:    [3]uint32{64, 1, 1},
			Uniforms: uni[:],
		})
		if err != nil {
			return stats, fmt.Errorf("agx: seq32 strip: %w", err)
		}
		stats.Stamp = sres.Stamp
		stats.Elapsed = time.Since(t0)
		stats.GPUDuration += sres.EndTS - sres.StartTS
	}
	return stats, nil
}
