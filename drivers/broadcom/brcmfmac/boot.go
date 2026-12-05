package brcmfmac

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/dma"
)

// PCIe2 core doorbell & mailbox register offsets (Linux brcmfmac/pcie.c).
// Core revision 64 and above uses the second pair.
const (
	PCIE2_H2D_MAILBOX_0    = 0x140
	PCIE2_H2D_MAILBOX_1    = 0x144
	PCIE2_H2D_MAILBOX_0_64 = 0xA20
	PCIE2_H2D_MAILBOX_1_64 = 0xA24

	BootPollTimeout = 3 * time.Second
	IoctlTimeout    = 2 * time.Second

	nCtrlPosts = 8
)

func (w *Device) findCore(ids ...uint16) (Core, bool) {
	for _, id := range ids {
		for _, c := range w.cores {
			if c.ID == id {
				return c, true
			}
		}
	}
	return Core{}, false
}

// mailbox picks the H2D doorbell registers from the PCIe2 core revision.
func (w *Device) mailbox() (mb0, mb1 uint32) {
	rev := uint8(0)
	if c, ok := w.findCore(CorePCIe2); ok {
		rev = c.Rev
		if w.pcie2Base == 0 {
			w.pcie2Base = c.Base
		}
	}
	if rev >= 64 {
		return PCIE2_H2D_MAILBOX_0_64, PCIE2_H2D_MAILBOX_1_64
	}
	return PCIE2_H2D_MAILBOX_0, PCIE2_H2D_MAILBOX_1
}

// ringBell tells the firmware an H2D write index moved. The value is 1;
// the index itself was already published.
func (w *Device) ringBell() {
	if w.pcie2Base == 0 || w.bp == nil {
		return
	}
	w.bp.Write32(w.pcie2Base+w.mb0, 1)
}

func (w *Device) hostReady() {
	if w.shared.Flags&SharedHostReady1 == 0 || w.pcie2Base == 0 || w.bp == nil {
		w.log("host ready: mailbox flag clear (flags %#x)", w.shared.Flags)
		return
	}
	w.bp.Write32(w.pcie2Base+w.mb1, 1)
	w.log("host ready")
}

// Boot uploads firmware and NVRAM into TCM (BAR2), releases the BCM4387 ARM
// core, waits for the firmware's SharedInfo handshake at the top of TCM,
// allocates all H2D/D2H MsgBuf DMA rings, and initializes the data/control plane.
func (w *Device) Boot(ctx context.Context, fw Firmware, tcmSize uint64) error {
	if w.tcm == nil || tcmSize < 4096 {
		return errors.New("brcmfmac: BAR2 TCM window unavailable")
	}
	alloc := w.alloc
	if alloc == nil && w.fn != nil {
		alloc = w.fn.DMA
	}
	if alloc == nil {
		return errors.New("brcmfmac: no DMA allocator for MsgBuf rings")
	}
	w.alloc = alloc

	if pcieCore, ok := w.findCore(CorePCIe2); ok {
		w.pcie2Base = pcieCore.Base
	}
	arm, ok := w.findCore(CoreARMCR4, CoreARMCA7)
	if !ok || arm.WrapBase == 0 {
		return fmt.Errorf("brcmfmac: %s has no ARM core", w.chip)
	}
	l, err := w.ramLayout(arm, tcmSize)
	if err != nil {
		return err
	}
	// Halt the ARM (in Linux's way: out of reset, CPUHALT set), load,
	// then start it at the image's reset vector.
	w.setPassive(arm)
	rstvec, err := w.UploadFirmware(fw, l)
	if err != nil {
		return err
	}
	shAddr := uint64(l.ramBase + l.ramSize - 4)
	written := w.tcm.Read32(shAddr)
	w.setActive(arm, rstvec)

	// Wait for the firmware to replace that word with its shared-info address.
	deadline := time.Now().Add(BootPollTimeout)
	var sharedPtr uint32
	for {
		sharedPtr = w.tcm.Read32(shAddr)
		if sharedPtr != written {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("brcmfmac: firmware didn't start (shared-info word still %#x at %#x)", sharedPtr, shAddr)
		}
		t := time.NewTimer(2 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
	if sharedPtr < l.ramBase || sharedPtr >= l.ramBase+l.ramSize || uint64(sharedPtr)+80 > tcmSize {
		return fmt.Errorf("brcmfmac: invalid shared RAM address %#x", sharedPtr)
	}

	rawShared := w.readTCM(sharedPtr, 80)
	sh, err := ParseSharedInfo(rawShared)
	if err != nil {
		return err
	}
	w.shared = sh
	w.rxDataOff = sh.RxDataOffset
	w.mb0, w.mb1 = w.mailbox()
	w.log("shared version %d flags %#x rxpost %d dataoff %d ringinfo %#x",
		sh.Version, sh.Flags, sh.MaxRxPost, sh.RxDataOffset, sh.RingInfoPtr)

	if err := w.initRings(alloc, sh, tcmSize); err != nil {
		return err
	}
	if err := w.initScratch(sharedPtr); err != nil {
		return err
	}
	if err := w.postCtrlBufs(nCtrlPosts); err != nil {
		return err
	}
	if err := w.postRXBuffers(alloc, int(sh.MaxRxPost)); err != nil {
		return err
	}
	w.hostReady()

	w.mu.Lock()
	w.booted = true
	w.state = fmt.Sprintf("firmware booted (shared v%d, MsgBuf rings up)", sh.Version)
	w.mu.Unlock()
	return nil
}

func (w *Device) readTCM(addr uint32, n int) []byte {
	n4 := (n + 3) &^ 3
	b := make([]byte, n4)
	for i := 0; i < n4; i += 4 {
		binary.LittleEndian.PutUint32(b[i:], w.tcm.Read32(uint64(addr)+uint64(i)))
	}
	return b[:n]
}

func (w *Device) writeTCM32(addr uint32, v uint32) {
	w.tcm.Write32(uint64(addr), v)
}

func (w *Device) initRings(alloc *dma.Allocator, sh SharedInfo, tcmSize uint64) error {
	if uint64(sh.RingInfoPtr)+60 > tcmSize {
		return fmt.Errorf("brcmfmac: ring info %#x outside TCM", sh.RingInfoPtr)
	}
	info := w.readTCM(sh.RingInfoPtr, 60)
	plan, err := PlanRings(sh.Version, sh.idxSize(), info)
	if err != nil {
		return err
	}
	w.idxSize = sh.idxSize()
	w.idxStride = plan.Stride
	w.flowW, w.flowR = plan.FlowW, plan.FlowR
	w.maxFlow = plan.MaxFlow
	if plan.DMAIdx {
		buf, err := alloc.Alloc(plan.IdxSize, 64)
		if err != nil {
			return err
		}
		w.idxBuf = buf
		// Four host index-block addresses, at ringinfo+20, in Linux's order.
		base := buf.Bus
		submit := uint64(plan.Submit) * uint64(plan.Stride)
		complete := uint64(plan.Complete) * uint64(plan.Stride)
		addrs := []uint64{base, base + submit, base + 2*submit, base + 2*submit + complete}
		for i, addr := range addrs {
			off := sh.RingInfoPtr + 20 + uint32(i*8)
			w.writeTCM32(off, uint32(addr))
			w.writeTCM32(off+4, uint32(addr>>32))
		}
		w.log("rings: %d submit, %d flow, %d complete, host indices %d bytes at IOVA %#x",
			plan.Submit, plan.MaxFlow, plan.Complete, plan.IdxSize, base)
	} else {
		w.log("rings: %d submit, %d flow, %d complete, TCM indices", plan.Submit, plan.MaxFlow, plan.Complete)
	}
	var rings [nCommonRings]*Ring
	for i, spec := range plan.Common {
		r, err := NewRing(alloc, spec.ItemSize, spec.Items)
		if err != nil {
			return err
		}
		r.WOff, r.ROff, r.H2D = spec.W, spec.R, spec.H2D
		w.writeTCM32(spec.Mem+4, uint32(spec.Items)|uint32(spec.ItemSize)<<16)
		w.writeTCM32(spec.Mem+8, uint32(r.Buf.Bus))
		w.writeTCM32(spec.Mem+12, uint32(r.Buf.Bus>>32))
		rings[i] = r
	}
	w.h2dCtrl, w.h2dRxPost = rings[0], rings[1]
	w.d2hCtrl, w.d2hTxCpl, w.d2hRxCpl = rings[2], rings[3], rings[4]
	return nil
}

func (w *Device) initScratch(sharedAddr uint32) error {
	scratch, err := w.alloc.Alloc(8, 8)
	if err != nil {
		return err
	}
	ringupd, err := w.alloc.Alloc(1024, 64)
	if err != nil {
		scratch.Free()
		return err
	}
	w.scratch, w.ringupd = scratch, ringupd
	put := func(addrOff, lenOff uint32, b *dma.Buffer, n uint32) {
		w.writeTCM32(sharedAddr+addrOff, uint32(b.Bus))
		w.writeTCM32(sharedAddr+addrOff+4, uint32(b.Bus>>32))
		w.writeTCM32(sharedAddr+lenOff, n)
	}
	put(56, 52, scratch, 8)
	put(68, 64, ringupd, 1024)
	return nil
}

func (w *Device) readIdx(off uint32) uint16 {
	if w.idxSize == 0 {
		if w.tcm == nil {
			return 0
		}
		return uint16(w.tcm.Read32(uint64(off)))
	}
	if w.idxBuf == nil || int(off)+2 > len(w.idxBuf.Bytes) {
		return 0
	}
	return binary.LittleEndian.Uint16(w.idxBuf.Bytes[off:])
}

func (w *Device) writeIdx(off uint32, v uint16) {
	if w.idxSize == 0 {
		if w.tcm != nil {
			w.tcm.Write32(uint64(off), uint32(v))
		}
		return
	}
	if w.idxBuf == nil || int(off)+2 > len(w.idxBuf.Bytes) {
		return
	}
	binary.LittleEndian.PutUint16(w.idxBuf.Bytes[off:], v)
}

// push publishes one H2D item. bell rings the doorbell; a batch bells once.
func (w *Device) push(r *Ring, item []byte, bell bool) error {
	if r == nil {
		return errors.New("brcmfmac: no ring")
	}
	r.RIdx = w.readIdx(r.ROff)
	if err := r.Push(item); err != nil {
		return err
	}
	w.writeIdx(r.WOff, r.WIdx)
	if bell {
		w.ringBell()
	}
	return nil
}

// pull takes one D2H item the firmware has published.
func (w *Device) pull(r *Ring) ([]byte, bool) {
	if r == nil || r.Buf == nil {
		return nil, false
	}
	r.WIdx = w.readIdx(r.WOff)
	item, ok := r.Pop()
	if ok {
		w.writeIdx(r.ROff, r.RIdx)
	}
	return item, ok
}

func (w *Device) allocPktID() uint32 {
	for {
		id := w.nextPktID.Add(1)
		if id != 0 && id != IoctlReqPktID {
			return id
		}
	}
}

func (w *Device) postCtrlBufs(n int) error {
	if w.ioctlBufs == nil {
		w.ioctlBufs = map[uint32]*dma.Buffer{}
	}
	if w.eventBufs == nil {
		w.eventBufs = map[uint32]*dma.Buffer{}
	}
	post := func(kind uint8, slots map[uint32]*dma.Buffer) error {
		for i := 0; i < n; i++ {
			buf, err := w.alloc.Alloc(CtrlBufLen, 64)
			if err != nil {
				return err
			}
			id := w.allocPktID()
			slots[id] = buf
			if err := w.push(w.h2dCtrl, ctrlPostItem(kind, id, buf.Bus, CtrlBufLen), false); err != nil {
				return err
			}
		}
		return nil
	}
	if err := post(MsgIoctlRespPost, w.ioctlBufs); err != nil {
		return err
	}
	if err := post(MsgEventPost, w.eventBufs); err != nil {
		return err
	}
	w.ringBell()
	return nil
}

// CloseRings releases all DMA buffers allocated for MsgBuf rings and RX/TX slots.
func (w *Device) CloseRings() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range []*Ring{w.h2dCtrl, w.d2hCtrl, w.h2dRxPost, w.d2hRxCpl, w.d2hTxCpl} {
		if r != nil {
			r.Free()
		}
	}
	w.h2dCtrl, w.d2hCtrl, w.h2dRxPost, w.d2hRxCpl, w.d2hTxCpl = nil, nil, nil, nil, nil
	for _, r := range w.flows {
		r.Free()
	}
	w.flows = nil
	freeSlots := func(m map[uint32]*dma.Buffer) {
		for id, b := range m {
			b.Free()
			delete(m, id)
		}
	}
	freeSlots(w.rxSlots)
	freeSlots(w.txSlots)
	freeSlots(w.ioctlBufs)
	freeSlots(w.eventBufs)
	for _, b := range []*dma.Buffer{w.idxBuf, w.scratch, w.ringupd} {
		if b != nil {
			b.Free()
		}
	}
	w.idxBuf, w.scratch, w.ringupd = nil, nil, nil
}
