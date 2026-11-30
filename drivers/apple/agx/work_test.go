package agx

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"testing"
	"time"

	"godeep/kernel/dma"
	"godeep/kernel/gpu"
	"godeep/kernel/mmio"
)

// physMemFake models a flat physical memory window backed by a Go slice so
// UAT page tables, handoff, and TTBAT run identically to bare metal.
type physMemFake struct {
	base uint64
	mem  []byte
}

func (p *physMemFake) slice(off uint64, n int) []byte {
	i := off - p.base
	return p.mem[i : i+uint64(n)]
}
func (p *physMemFake) Read8(off uint64) uint8   { return p.slice(off, 1)[0] }
func (p *physMemFake) Write8(off uint64, v uint8) { p.slice(off, 1)[0] = v }
func (p *physMemFake) Read32(off uint64) uint32 {
	return binary.LittleEndian.Uint32(p.slice(off, 4))
}
func (p *physMemFake) Write32(off uint64, v uint32) {
	binary.LittleEndian.PutUint32(p.slice(off, 4), v)
}
func (p *physMemFake) Read64(off uint64) uint64 {
	return binary.LittleEndian.Uint64(p.slice(off, 8))
}
func (p *physMemFake) Write64(off uint64, v uint64) {
	binary.LittleEndian.PutUint64(p.slice(off, 8), v)
}

var _ mmio.Shared = (*physMemFake)(nil)

func TestStages3To5VMComputeRenderDisplay(t *testing.T) {
	const memBase = 0x1_0000_0000
	mem := make([]byte, 32<<20)
	phys := &physMemFake{base: memBase, mem: mem}
	alloc := dma.New(dma.Region{Base: memBase + (1 << 20), Mem: mem[1<<20:]})

	// Handoff + TTBAT in the first 1 MB of our fake physical memory.
	h := NewHandoff(&physMemFake{base: 0, mem: mem[0:0x4000]})
	ttbs := NewTTBs(&physMemFake{base: 0, mem: mem[0x4000:0x8000]})
	h.m.Write64(hoMagicFW, PPLMagic)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Init(ctx); err != nil {
		t.Fatal(err)
	}

	pages := &DMAPages{A: alloc}
	kern, err := NewPageTable(phys, pages, T6000.OAS, KernBase, KernTop)
	if err != nil {
		t.Fatal(err)
	}
	lower, err := NewPageTable(phys, pages, T6000.OAS, UserBase, UserTop)
	if err != nil {
		t.Fatal(err)
	}
	if err := ttbs.SetKernel(ctx, h, lower.TTB(), kern.TTB()); err != nil {
		t.Fatal(err)
	}

	k := NewKernelAlloc(kern, alloc)
	ch, err := NewChannels(k, [3]uint32{13, 5, 0})
	if err != nil {
		t.Fatal(err)
	}
	stamps, err := NewStampTracker(k)
	if err != nil {
		t.Fatal(err)
	}
	vms := NewVMManager(phys, pages, alloc, h, ttbs, kern.TTB(), T6000.OAS)

	// Simulated GPU firmware: consumes PipeCompute / PipeVertex / PipeFragment
	// messages when doorbells ring, advances read pointers, writes the target
	// completion stamp, and notifies StampTracker.
	g := &GPU{
		kalloc: k,
		vms:    vms,
		ch:     ch,
		stamps: stamps,
	}
	g.dbSend = func(_ context.Context, msg uint64) error {
		pipe := int(msg & 0xff)
		if pipe > PipeCompute {
			return nil
		}
		tx := ch.Pipes[0][pipe]
		rptr := tx.State.Buf.Load32(tx.ptr(0, tx.kind.ReadPtr))
		wptr := tx.State.Buf.Load32(tx.ptr(0, tx.kind.WritePtr))
		for rptr != wptr {
			slot := tx.Msgs.Bytes()[int(rptr)*tx.size : int(rptr+1)*tx.size]
			stamp := binary.LittleEndian.Uint32(slot[24:])
			rptr = (rptr + 1) % tx.count
			tx.State.Buf.Store32(tx.ptr(0, tx.kind.ReadPtr), rptr)
			if pipe == PipeCompute || pipe == PipeFragment {
				stamps.obj.Buf.Store32(0, stamp)
				stamps.Notify()
			}
		}
		return nil
	}

	// Stage 3: User VM creation, mapping, unmapping, and TTBAT slot assignment.
	vm, err := g.NewVM(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if vm.Slot() != 1 {
		t.Fatalf("VM slot = %d, want 1", vm.Slot())
	}
	t0, _ := ttbs.Slot(1)
	if t0&ttbrValid == 0 {
		t.Fatal("user VM TTB0 not installed in TTBAT")
	}

	// Stage 3 & 4: Compute job submission with precompiled shader.
	st1, err := g.SubmitCompute(ctx, ComputeJob{
		VM:     vm,
		Shader: ShaderNop,
		Grid:   [3]uint32{4, 1, 1},
	})
	if err != nil || st1 != 1 {
		t.Fatalf("SubmitCompute = %d, %v", st1, err)
	}

	// Stage 5: Render job submission + gpu.Display surface & scanout.
	colorBuf, err := vm.Alloc(64*64*4, ProtGPUSharedRW)
	if err != nil {
		t.Fatal(err)
	}
	st2, err := g.SubmitRender(ctx, RenderJob{
		VM:          vm,
		Width:       64,
		Height:      64,
		ColorVA:     colorBuf.VA,
		ColorStride: 64 * 4,
		ClearColor:  color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff},
		VertexCount: 3,
	})
	if err != nil || st2 != 2 {
		t.Fatalf("SubmitRender = %d, %v", st2, err)
	}
	if err := vm.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if t0After, _ := ttbs.Slot(1); t0After != 0 {
		t.Fatalf("slot 1 not cleared after VM.Close: %#x", t0After)
	}

	// Display implementing kernel/gpu.Display.
	var scanned int
	disp, err := NewDisplay(ctx, g, image.Pt(64, 64), func(pix []byte, stride int, damage image.Rectangle) error {
		scanned++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer disp.Close(ctx)

	surf, err := disp.NewSurface(ctx, 64, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := surf.(*Surface).ClearGPU(ctx, color.RGBA{R: 0x22, G: 0x44, B: 0x66, A: 0xff}); err != nil {
		t.Fatal(err)
	}
	gpu.TestPattern(surf)
	if err := disp.Show(ctx, surf); err != nil {
		t.Fatal(err)
	}
	if err := surf.Present(ctx, image.Rect(0, 0, 32, 32)); err != nil {
		t.Fatal(err)
	}
	if scanned != 2 {
		t.Fatalf("scanned = %d, want 2 (Show + Present)", scanned)
	}
}
