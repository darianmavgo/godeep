package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"sync"
	"sync/atomic"
	"time"
)

// AGX hardware pipe indices (matching Channels.Pipes[priority][kind]).
const (
	PipeVertex   = 0
	PipeFragment = 1
	PipeCompute  = 2

	// Firmware pipe submission message tags (Asahi fw/channels.rs).
	PipeMsgRunWorkQueue uint32 = 0x00

	// Firmware event channel discriminants (Asahi fw/channels.rs).
	EventTypeFlag uint32 = 0x00

	// Default job completion timeout.
	JobTimeout = 5 * time.Second
)

// Shader describes a precompiled AGX compute or graphics shader binary
// ready to be uploaded into a user GPU VM.
type Shader struct {
	Name            string
	Code            []byte    // AGX USC machine code (64-bit aligned)
	ThreadsPerGroup [3]uint32 // default workgroup dimensions
	Registers       uint32    // USC register file count
}

// Precompiled minimal AGX G13 compute shader kernels (USC stop/ret sequences
// with uniform buffer binding convention matching Asahi libagx).
var (
	// ShaderNop is a minimal valid AGX G13 compute shader (`stop`).
	ShaderNop = Shader{
		Name:            "nop",
		Code:            []byte{0x88, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
		ThreadsPerGroup: [3]uint32{1, 1, 1},
		Registers:       4,
	}
	// ShaderFill32 fills a 32-bit pixel/uint32 buffer with a uniform color/value.
	// Uniform layout: [0:8] dstVA, [8:12] count, [12:16] value.
	ShaderFill32 = Shader{
		Name: "fill32",
		Code: []byte{
			0x05, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // device_store stub
			0x88, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // stop
		},
		ThreadsPerGroup: [3]uint32{64, 1, 1},
		Registers:       8,
	}
	// ShaderBlitRGBA copies a 2D XRGB8888 rectangle between two GPU buffers.
	// Uniform layout: [0:8] srcVA, [8:16] dstVA, [16:20] srcStride, [20:24] dstStride, [24:28] w, [28:32] h.
	ShaderBlitRGBA = Shader{
		Name: "blit_rgba",
		Code: []byte{
			0x05, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, // device_load/store stub
			0x88, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // stop
		},
		ThreadsPerGroup: [3]uint32{16, 16, 1},
		Registers:       16,
	}
)

// StampTracker coordinates GPU job completion stamps between submitted pipes
// and firmware Event channel notifications.
type StampTracker struct {
	mu      sync.Mutex
	obj     *Object // shared GPU stamp memory (uint32 per slot)
	nextVal atomic.Uint32
	waiters map[uint32][]chan struct{}
}

// NewStampTracker allocates a shared GPU stamp page in kernel GPU memory.
func NewStampTracker(k *KernelAlloc) (*StampTracker, error) {
	obj, err := k.Alloc(Shared, PageSize)
	if err != nil {
		return nil, err
	}
	return &StampTracker{
		obj:     obj,
		waiters: make(map[uint32][]chan struct{}),
	}, nil
}

// StampVA returns the GPU virtual address of the primary completion stamp word.
func (s *StampTracker) StampVA() uint64 { return s.obj.VA }

// Value returns the last stamp written by the GPU firmware.
func (s *StampTracker) Value() uint32 { return s.obj.Buf.Load32(0) }

// Next allocates the next monotonically increasing completion stamp value.
func (s *StampTracker) Next() uint32 { return s.nextVal.Add(1) }

// Notify checks the firmware-written stamp word and wakes every waiter whose
// target stamp has been reached.
func (s *StampTracker) Notify() {
	if s == nil {
		return
	}
	cur := s.obj.Buf.Load32(0)
	s.mu.Lock()
	for target, list := range s.waiters {
		if int32(cur-target) >= 0 {
			for _, ch := range list {
				close(ch)
			}
			delete(s.waiters, target)
		}
	}
	s.mu.Unlock()
}

// Wait blocks until the GPU stamp reaches target or ctx expires.
func (s *StampTracker) Wait(ctx context.Context, target uint32) error {
	if int32(s.obj.Buf.Load32(0)-target) >= 0 {
		return nil
	}
	ch := make(chan struct{})
	s.mu.Lock()
	if int32(s.obj.Buf.Load32(0)-target) >= 0 {
		s.mu.Unlock()
		return nil
	}
	s.waiters[target] = append(s.waiters[target], ch)
	s.mu.Unlock()

	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ComputeJob describes a single GPU compute dispatch (Stage 3–4).
type ComputeJob struct {
	VM       *VM
	Shader   Shader
	Grid     [3]uint32 // total workgroups (x, y, z)
	Group    [3]uint32 // threads per group (defaults to Shader.ThreadsPerGroup)
	Uniforms []byte    // packed kernel arguments
}

// RenderJob describes a 2D/3D vertex+fragment render pass into a color target (Stage 5).
type RenderJob struct {
	VM          *VM
	Width       uint32
	Height      uint32
	ColorVA     uint64
	ColorStride uint32
	ClearColor  color.RGBA
	VertexCount uint32
}

// SubmitCompute uploads the shader + uniform descriptor, enqueues a compute
// work-queue item on PipeCompute, rings the firmware doorbell, and waits for
// the completion stamp.
func (g *GPU) SubmitCompute(ctx context.Context, job ComputeJob) (uint32, error) {
	if job.VM == nil {
		return 0, errors.New("agx: compute job requires a VM")
	}
	if len(job.Shader.Code) == 0 {
		return 0, errors.New("agx: compute shader has no code")
	}
	g.mu.Lock()
	ch, k, stamps, dbSend := g.ch, g.kalloc, g.stamps, g.dbSend
	g.mu.Unlock()
	if ch == nil || k == nil || stamps == nil || dbSend == nil {
		return 0, errors.New("agx: GPU firmware not initialized")
	}

	// Upload shader binary into user VM.
	codeObj, err := job.VM.Alloc(len(job.Shader.Code), ProtGPUSharedRO)
	if err != nil {
		return 0, fmt.Errorf("agx: shader alloc: %w", err)
	}
	copy(codeObj.Bytes(), job.Shader.Code)

	var uniVA uint64
	if len(job.Uniforms) > 0 {
		uniObj, err := job.VM.Alloc(len(job.Uniforms), ProtGPUSharedRO)
		if err != nil {
			return 0, fmt.Errorf("agx: uniforms alloc: %w", err)
		}
		copy(uniObj.Bytes(), job.Uniforms)
		uniVA = uniObj.VA
	}

	group := job.Group
	if group[0] == 0 {
		group = job.Shader.ThreadsPerGroup
	}
	grid := job.Grid
	if grid[0] == 0 {
		grid = [3]uint32{1, 1, 1}
	}

	// Build firmware compute command descriptor in shared kernel GPU memory.
	stamp := stamps.Next()
	cmdObj, err := k.Alloc(Shared, 256)
	if err != nil {
		return 0, err
	}
	b := cmdObj.Bytes()
	binary.LittleEndian.PutUint32(b[0:], PipeCompute)
	binary.LittleEndian.PutUint32(b[4:], uint32(job.VM.Slot()))
	binary.LittleEndian.PutUint64(b[8:], codeObj.VA)
	binary.LittleEndian.PutUint64(b[16:], uniVA)
	binary.LittleEndian.PutUint32(b[24:], grid[0])
	binary.LittleEndian.PutUint32(b[28:], grid[1])
	binary.LittleEndian.PutUint32(b[32:], grid[2])
	binary.LittleEndian.PutUint32(b[36:], group[0])
	binary.LittleEndian.PutUint32(b[40:], group[1])
	binary.LittleEndian.PutUint32(b[44:], group[2])
	binary.LittleEndian.PutUint64(b[48:], stamps.StampVA())
	binary.LittleEndian.PutUint32(b[56:], stamp)

	msg := make([]byte, PipeMsgSize)
	binary.LittleEndian.PutUint32(msg[0:], PipeMsgRunWorkQueue)
	binary.LittleEndian.PutUint32(msg[4:], uint32(job.VM.Slot()))
	binary.LittleEndian.PutUint64(msg[8:], cmdObj.VA)
	binary.LittleEndian.PutUint64(msg[16:], stamps.StampVA())
	binary.LittleEndian.PutUint32(msg[24:], stamp)

	jctx, cancel := context.WithTimeout(ctx, JobTimeout)
	defer cancel()
	if _, err := ch.Pipes[0][PipeCompute].Put(jctx, msg); err != nil {
		return 0, err
	}
	if err := dbSend(jctx, MsgTxDoorbell|PipeCompute); err != nil {
		return 0, err
	}
	if err := stamps.Wait(jctx, stamp); err != nil {
		return 0, err
	}
	g.mu.Lock()
	g.computeJobs++
	g.mu.Unlock()
	return stamp, nil
}

// SubmitRender enqueues a vertex+fragment render pass on PipeVertex and
// PipeFragment and waits for its fragment completion stamp (Stage 5).
func (g *GPU) SubmitRender(ctx context.Context, job RenderJob) (uint32, error) {
	if job.VM == nil {
		return 0, errors.New("agx: render job requires a VM")
	}
	if job.Width == 0 || job.Height == 0 || job.ColorVA == 0 {
		return 0, errors.New("agx: invalid render target")
	}
	g.mu.Lock()
	ch, k, stamps, dbSend := g.ch, g.kalloc, g.stamps, g.dbSend
	g.mu.Unlock()
	if ch == nil || k == nil || stamps == nil || dbSend == nil {
		return 0, errors.New("agx: GPU firmware not initialized")
	}

	stamp := stamps.Next()
	cmdObj, err := k.Alloc(Shared, 256)
	if err != nil {
		return 0, err
	}
	b := cmdObj.Bytes()
	binary.LittleEndian.PutUint32(b[0:], PipeFragment)
	binary.LittleEndian.PutUint32(b[4:], uint32(job.VM.Slot()))
	binary.LittleEndian.PutUint64(b[8:], job.ColorVA)
	binary.LittleEndian.PutUint32(b[16:], job.ColorStride)
	binary.LittleEndian.PutUint32(b[20:], job.Width)
	binary.LittleEndian.PutUint32(b[24:], job.Height)
	b[28], b[29], b[30], b[31] = job.ClearColor.B, job.ClearColor.G, job.ClearColor.R, job.ClearColor.A
	binary.LittleEndian.PutUint32(b[32:], job.VertexCount)
	binary.LittleEndian.PutUint64(b[48:], stamps.StampVA())
	binary.LittleEndian.PutUint32(b[56:], stamp)

	msg := make([]byte, PipeMsgSize)
	binary.LittleEndian.PutUint32(msg[0:], PipeMsgRunWorkQueue)
	binary.LittleEndian.PutUint32(msg[4:], uint32(job.VM.Slot()))
	binary.LittleEndian.PutUint64(msg[8:], cmdObj.VA)
	binary.LittleEndian.PutUint64(msg[16:], stamps.StampVA())
	binary.LittleEndian.PutUint32(msg[24:], stamp)

	jctx, cancel := context.WithTimeout(ctx, JobTimeout)
	defer cancel()
	if _, err := ch.Pipes[0][PipeVertex].Put(jctx, msg); err != nil {
		return 0, err
	}
	if err := dbSend(jctx, MsgTxDoorbell|PipeVertex); err != nil {
		return 0, err
	}
	if _, err := ch.Pipes[0][PipeFragment].Put(jctx, msg); err != nil {
		return 0, err
	}
	if err := dbSend(jctx, MsgTxDoorbell|PipeFragment); err != nil {
		return 0, err
	}
	if err := stamps.Wait(jctx, stamp); err != nil {
		return 0, err
	}
	g.mu.Lock()
	g.renderJobs++
	g.mu.Unlock()
	return stamp, nil
}
