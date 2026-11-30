package agx

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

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
	flushFn func(asid uint8, addr, size uint64) // optional CPU TLBI broadcast hook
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

// VM is one isolated user GPU virtual address space in UAT slot [1, NumCtx).
type VM struct {
	mu     sync.Mutex
	mgr    *VMManager
	slot   int
	pt     *PageTable
	nextVA uint64
	objs   []*Object
	closed bool
}

// NewVM allocates a free UAT slot, builds a fresh user PageTable, and installs
// its TTB0 into the TTBAT under the handoff lock.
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
	if err := m.ttbs.SetUser(ctx, m.handoff, slot, pt.TTB(), m.kernTTB); err != nil {
		pt.Free()
		m.releaseSlot(slot)
		return nil, err
	}
	return &VM{
		mgr:    m,
		slot:   slot,
		pt:     pt,
		nextVA: 0x0010_0000, // leave low 1 MB unmapped as a guard
	}, nil
}

func (m *VMManager) releaseSlot(slot int) {
	m.mu.Lock()
	m.used[slot] = false
	m.mu.Unlock()
}

// Slot returns the VM's UAT context slot (1..63).
func (v *VM) Slot() int { return v.slot }

// Alloc allocates a page-aligned DMA buffer and maps it into this VM's GPU
// virtual address space with prot.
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

// Map maps an existing page-aligned DMA buffer into this VM and returns an Object.
func (v *VM) Map(buf *dma.Buffer, prot Prot) (*Object, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil, errors.New("agx: VM closed")
	}
	size := uint64((len(buf.Bytes) + PageSize - 1) &^ (PageSize - 1))
	va := v.nextVA
	if va+size > UserTop {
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
	if v.mgr.flushFn != nil {
		v.mgr.flushFn(uint8(v.slot), va, n)
	}
	return v.mgr.handoff.RequestFlush(ctx, v.slot, va, n)
}

// Close clears the VM's TTBAT slot, frees its page tables and allocated buffers.
func (v *VM) Close(ctx context.Context) error {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil
	}
	v.closed = true
	objs := v.objs
	v.objs = nil
	v.mu.Unlock()

	err := v.mgr.ttbs.ClearUser(ctx, v.mgr.handoff, v.slot)
	if v.mgr.flushFn != nil {
		v.mgr.flushFn(uint8(v.slot), 0, UserTop)
	}
	for _, o := range objs {
		if o.Buf != nil {
			o.Buf.Free()
		}
	}
	v.pt.Free()
	v.mgr.releaseSlot(v.slot)
	return err
}
