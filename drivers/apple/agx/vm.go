package agx

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

const (
	// UserShaderBase is the 4 GiB-aligned base of the per-VM USC executable
	// heap (Asahi/Mesa: agx_device.c dev->shader_base). USC_SHADER.Code and
	// CDM_LAUNCH_WORD_1.Pipeline carry 32-bit offsets relative to this base.
	UserShaderBase = 0x1_0000_0000
	// UserDataBase starts above the 4 GiB USC shader window.
	UserDataBase = 0x2_0000_0000
)

// TLBFlushFunc invalidates GPU UAT TLB entries via CPU outer-shareable TLBI
// instructions (Asahi: drm/asahi/mem.rs).
type TLBFlushFunc func(asid uint8, addr, size uint64)

// VMManager allocates UAT context slots 1..NumCtx-1 for user GPU VMs.
type VMManager struct {
	mu      sync.Mutex
	phys    mmio.Regs64
	pages   Pages
	alloc   *dma.Allocator
	handoff *Handoff
	ttbs    *TTBs
	kernTTB uint64
	oas     uint
	used    [NumCtx]bool
	flushFn TLBFlushFunc
}

// NewVMManager creates a manager over UAT context slots 1..NumCtx-1.
func NewVMManager(phys mmio.Regs64, pages Pages, alloc *dma.Allocator, h *Handoff, ttbs *TTBs, kernTTB uint64, oas uint) *VMManager {
	m := &VMManager{
		phys:    phys,
		pages:   pages,
		alloc:   alloc,
		handoff: h,
		ttbs:    ttbs,
		kernTTB: kernTTB,
		oas:     oas,
	}
	m.used[0] = true // slot 0 is reserved for the kernel/firmware
	return m
}

// SetFlush installs the board's ARM64 outer-shareable TLBI callback.
func (m *VMManager) SetFlush(fn TLBFlushFunc) {
	m.mu.Lock()
	m.flushFn = fn
	m.mu.Unlock()
}

func (m *VMManager) flush(slot int, addr, size uint64) {
	m.mu.Lock()
	fn := m.flushFn
	m.mu.Unlock()
	if fn != nil {
		fn(uint8(slot), addr, size)
	}
}

// VM is one isolated user GPU virtual address space in UAT slot [1, NumCtx).
type VM struct {
	mu           sync.Mutex
	mgr          *VMManager
	slot         int
	pt           *PageTable
	nextShaderVA uint64
	nextVA       uint64
	objs         []*Object
	preempt      *Object
	shaders      map[string]*Object // cached shader binaries by exact code bytes
	scratchUni   *Object            // reusable ProtGPUSharedRO uniform page
	scratchUSC   *Object            // reusable shader-heap USC pipeline page
	scratchCDM   *Object            // reusable ProtGPUSharedRO CDM stream page
	closed       bool
}

// NewVM allocates a free UAT slot, builds a fresh user PageTable (with the
// mandatory zero dummy page at iovaUnkPage), installs its TTB0 into the TTBAT
// under the handoff lock, and flushes any stale TLB entries for that ASID.
func (m *VMManager) NewVM(ctx context.Context) (*VM, error) {
	m.mu.Lock()
	slot := 0
	for i := 1; i < NumCtx; i++ {
		if !m.used[i] {
			m.used[i] = true
			slot = i
			break
		}
	}
	m.mu.Unlock()
	if slot == 0 {
		return nil, errors.New("agx: all 63 user GPU VM slots in use")
	}
	pt, err := NewPageTable(m.phys, m.pages, m.oas, UserBase, UserTop)
	if err != nil {
		m.releaseSlot(slot)
		return nil, err
	}
	// Asahi (file.rs:434-442): every user VM maps a zeroed dummy page at IOVA_UNK_PAGE.
	dummyBuf, err := m.alloc.Alloc(PageSize, PageSize)
	if err != nil {
		pt.Free()
		m.releaseSlot(slot)
		return nil, fmt.Errorf("agx: dummy page alloc: %w", err)
	}
	if err := pt.Map(iovaUnkPage, dummyBuf.Phys, PageSize, ProtGPUSharedRW); err != nil {
		dummyBuf.Free()
		pt.Free()
		m.releaseSlot(slot)
		return nil, fmt.Errorf("agx: dummy page map: %w", err)
	}
	if err := m.ttbs.SetUser(ctx, m.handoff, slot, pt.TTB(), m.kernTTB); err != nil {
		dummyBuf.Free()
		pt.Free()
		m.releaseSlot(slot)
		return nil, err
	}
	// Invalidate stale TLB entries from any previous owner of this ASID (Asahi: mmu.rs:1584).
	m.flush(slot, 0, UserTop)
	return &VM{
		mgr:          m,
		slot:         slot,
		pt:           pt,
		nextShaderVA: UserShaderBase + PageSize, // leave offset 0 unmapped as null guard
		nextVA:       UserDataBase,
		objs:         []*Object{{VA: iovaUnkPage, Buf: dummyBuf}},
	}, nil
}

func (m *VMManager) releaseSlot(slot int) {
	m.mu.Lock()
	m.used[slot] = false
	m.mu.Unlock()
}

// Slot returns the VM's UAT context slot (1..63).
func (v *VM) Slot() int { return v.slot }

// Stats returns the total DMA bytes and object count currently mapped in this VM.
func (v *VM) Stats() (bytes int, objects int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, o := range v.objs {
		if o != nil && o.Buf != nil {
			bytes += len(o.Buf.Bytes)
		}
	}
	return bytes, len(v.objs)
}

// ShaderBase returns the 4 GiB-aligned USC executable base address for this VM.
func (v *VM) ShaderBase() uint64 { return UserShaderBase }

// Alloc allocates a page-aligned DMA buffer and maps it into this VM's general
// data GPU virtual address space with prot.
func (v *VM) Alloc(size int, prot Prot) (*Object, error) {
	if size <= 0 {
		return nil, fmt.Errorf("agx: vm alloc size %d", size)
	}
	n := (size + PageSize - 1) &^ (PageSize - 1)
	buf, err := v.mgr.alloc.Alloc(n, PageSize)
	if err != nil {
		return nil, err
	}
	obj, err := v.Map(buf, prot)
	if err != nil {
		buf.Free()
		return nil, err
	}
	return obj, nil
}

// AllocShader allocates a page-aligned DMA buffer in this VM's 4 GiB USC shader
// heap [UserShaderBase, UserDataBase), mapped ProtGPUSharedRO so the USC and
// CDM can address it via 32-bit offsets from ShaderBase().
func (v *VM) AllocShader(size int) (*Object, error) {
	if size <= 0 {
		return nil, fmt.Errorf("agx: vm shader alloc size %d", size)
	}
	n := (size + PageSize - 1) &^ (PageSize - 1)
	buf, err := v.mgr.alloc.Alloc(n, PageSize)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		buf.Free()
		return nil, errors.New("agx: VM closed")
	}
	va := v.nextShaderVA
	if va+uint64(n) > UserDataBase {
		v.mu.Unlock()
		buf.Free()
		return nil, errors.New("agx: user VM shader address space exhausted")
	}
	if err := v.pt.Map(va, buf.Phys, uint64(n), ProtGPUSharedRO); err != nil {
		v.mu.Unlock()
		buf.Free()
		return nil, err
	}
	v.nextShaderVA = va + uint64(n) + PageSize // one guard page between mappings
	obj := &Object{VA: va, Buf: buf}
	v.objs = append(v.objs, obj)
	v.mu.Unlock()
	return obj, nil
}

// UploadShader returns a cached shader-heap mapping for code, uploading it
// once per distinct shader binary so repeated compute jobs never leak pages
// and never overwrite live shader instructions.
func (v *VM) UploadShader(code []byte) (*Object, error) {
	if len(code) == 0 {
		return nil, errors.New("agx: empty shader code")
	}
	key := string(code)
	v.mu.Lock()
	if obj := v.shaders[key]; obj != nil {
		v.mu.Unlock()
		return obj, nil
	}
	v.mu.Unlock()

	obj, err := v.AllocShader(len(code))
	if err != nil {
		return nil, err
	}
	copy(obj.Bytes(), code)

	v.mu.Lock()
	if v.shaders == nil {
		v.shaders = make(map[string]*Object)
	}
	if prev := v.shaders[key]; prev != nil {
		v.mu.Unlock()
		return prev, nil
	}
	v.shaders[key] = obj
	v.mu.Unlock()
	return obj, nil
}

// ScratchUni returns a reusable ProtGPUSharedRO buffer of at least size bytes.
// Caller must serialize GPU compute submissions (ComputeQueue.mu).
func (v *VM) ScratchUni(size int) (*Object, error) {
	v.mu.Lock()
	if v.scratchUni != nil && len(v.scratchUni.Bytes()) >= size {
		o := v.scratchUni
		v.mu.Unlock()
		return o, nil
	}
	v.mu.Unlock()
	obj, err := v.Alloc(size, ProtGPUSharedRO)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if v.scratchUni == nil || len(v.scratchUni.Bytes()) < size {
		v.scratchUni = obj
	}
	o := v.scratchUni
	v.mu.Unlock()
	return o, nil
}

// ScratchUSC returns a reusable shader-heap buffer for the USC pipeline words.
// Caller must serialize GPU compute submissions (ComputeQueue.mu).
func (v *VM) ScratchUSC(size int) (*Object, error) {
	v.mu.Lock()
	if v.scratchUSC != nil && len(v.scratchUSC.Bytes()) >= size {
		o := v.scratchUSC
		v.mu.Unlock()
		return o, nil
	}
	v.mu.Unlock()
	obj, err := v.AllocShader(size)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if v.scratchUSC == nil || len(v.scratchUSC.Bytes()) < size {
		v.scratchUSC = obj
	}
	o := v.scratchUSC
	v.mu.Unlock()
	return o, nil
}

// ScratchCDM returns a reusable ProtGPUSharedRO buffer for the CDM control stream.
// Caller must serialize GPU compute submissions (ComputeQueue.mu).
func (v *VM) ScratchCDM(size int) (*Object, error) {
	v.mu.Lock()
	if v.scratchCDM != nil && len(v.scratchCDM.Bytes()) >= size {
		o := v.scratchCDM
		v.mu.Unlock()
		return o, nil
	}
	v.mu.Unlock()
	obj, err := v.Alloc(size, ProtGPUSharedRO)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if v.scratchCDM == nil || len(v.scratchCDM.Bytes()) < size {
		v.scratchCDM = obj
	}
	o := v.scratchCDM
	v.mu.Unlock()
	return o, nil
}

// PreemptBuf returns a reusable compute preemption buffer in this VM (size
// bytes, mapped ProtGPUSharedRW).
func (v *VM) PreemptBuf(size int) (*Object, error) {
	v.mu.Lock()
	if v.preempt != nil && len(v.preempt.Bytes()) >= size {
		p := v.preempt
		v.mu.Unlock()
		return p, nil
	}
	v.mu.Unlock()
	obj, err := v.Alloc(size, ProtGPUSharedRW)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if v.preempt == nil || len(v.preempt.Bytes()) < size {
		v.preempt = obj
	}
	p := v.preempt
	v.mu.Unlock()
	return p, nil
}

// Map maps an existing page-aligned DMA buffer into this VM and returns an Object.
func (v *VM) Map(buf *dma.Buffer, prot Prot) (*Object, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil, errors.New("agx: VM closed")
	}
	size := uint64((len(buf.Bytes) + PageSize - 1) &^ (PageSize - 1))
	va := v.nextVA
	if va+size > iovaUnkPage {
		return nil, errors.New("agx: user VM address space exhausted")
	}
	if err := v.pt.Map(va, buf.Phys, size, prot); err != nil {
		return nil, err
	}
	v.nextVA = va + size + PageSize // one guard page between mappings
	obj := &Object{VA: va, Buf: buf}
	v.objs = append(v.objs, obj)
	return obj, nil
}

// Unmap removes [va, va+size) from this VM and requests a UAT TLB flush.
func (v *VM) Unmap(ctx context.Context, va, size uint64) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	n := (size + PageSize - 1) &^ (PageSize - 1)
	if err := v.pt.Unmap(va, n); err != nil {
		return err
	}
	v.mgr.flush(v.slot, va, n)
	return v.mgr.handoff.RequestFlush(ctx, v.slot, va, n)
}

// Close clears the VM's TTBAT slot, flushes its ASID, and frees its page tables
// and allocated buffers.
func (v *VM) Close(ctx context.Context) error {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil
	}
	v.closed = true
	objs := v.objs
	v.objs = nil
	v.preempt = nil
	v.shaders = nil
	v.scratchUni = nil
	v.scratchUSC = nil
	v.scratchCDM = nil
	v.mu.Unlock()

	err := v.mgr.ttbs.ClearUser(ctx, v.mgr.handoff, v.slot)
	v.mgr.flush(v.slot, 0, UserTop)
	for _, o := range objs {
		if o.Buf != nil {
			o.Buf.Free()
		}
	}
	v.pt.Free()
	v.mgr.releaseSlot(v.slot)
	return err
}
