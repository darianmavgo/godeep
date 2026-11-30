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
const (
	PCIE2_INT_STATUS    = 0xc10
	PCIE2_INT_MASK      = 0xc14
	PCIE2_H2D_MAILBOX_0 = 0x140
	PCIE2_H2D_MAILBOX_1 = 0x144
	PCIE2_D2H_MAILBOX_0 = 0x148
	PCIE2_H2D_RING_DB   = 0x0ec // H2D ring write-index doorbell

	H2D_RING_CTRL   = 0
	H2D_RING_RXPOST = 1
	H2D_RING_TXFLOW = 2

	BootPollTimeout = 3 * time.Second
	IoctlTimeout    = 2 * time.Second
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

// ringDoorbell notifies BCM4387 firmware that an H2D ring write index advanced.
func (w *Device) ringDoorbell(ringID uint16, widx uint16) {
	if w.pcie2Base == 0 {
		return
	}
	w.bp.Write32(w.pcie2Base+PCIE2_H2D_RING_DB, uint32(ringID)<<16|uint32(widx))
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
	armCore, hasARM := w.findCore(CoreARMCA7, CoreARMCR4)
	if hasARM && armCore.WrapBase != 0 {
		// Hold ARM core in reset while loading firmware + NVRAM into TCM.
		w.bp.Write32(armCore.WrapBase+AI_IOCTRL, AI_IOCTRL_FGC|AI_IOCTRL_CLOCK)
		w.bp.Write32(armCore.WrapBase+AI_RESETCTRL, AI_RESET_ACTIVE)
	}

	// Clear top-of-TCM shared-info pointer before upload so we detect firmware's write.
	w.tcm.Write32(tcmSize-4, 0)
	if err := w.UploadFirmware(fw, tcmSize); err != nil {
		return err
	}

	if hasARM && armCore.WrapBase != 0 {
		// Release ARM core reset so firmware boots out of TCM.
		w.bp.Write32(armCore.WrapBase+AI_RESETCTRL, 0)
		w.bp.Write32(armCore.WrapBase+AI_IOCTRL, AI_IOCTRL_CLOCK)
	}

	// Wait for firmware to publish its SharedInfo address at TCM top - 4.
	deadline := time.Now().Add(BootPollTimeout)
	var sharedPtr uint32
	for {
		sharedPtr = w.tcm.Read32(tcmSize - 4)
		if sharedPtr != 0 && uint64(sharedPtr)+28 <= tcmSize {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("brcmfmac: firmware boot timed out (sharedPtr=%#x)", sharedPtr)
		}
		t := time.NewTimer(2 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}

	var rawShared [28]byte
	for i := 0; i < 28; i += 4 {
		binary.LittleEndian.PutUint32(rawShared[i:], w.tcm.Read32(uint64(sharedPtr)+uint64(i)))
	}
	sh, err := ParseSharedInfo(rawShared[:])
	if err != nil {
		return err
	}

	// Allocate all common H2D/D2H MsgBuf rings + TX flow ring.
	if err := w.initRings(alloc, sh.RingInfoPtr, tcmSize); err != nil {
		return err
	}

	w.mu.Lock()
	w.shared = sh
	w.booted = true
	w.state = fmt.Sprintf("firmware booted (fwid=%#x, MsgBuf rings up)", sh.FWID)
	w.mu.Unlock()
	return nil
}

func (w *Device) initRings(alloc *dma.Allocator, ringInfoPtr uint32, tcmSize uint64) error {
	allocRing := func(itemSize, count int) (*Ring, error) {
		return NewRing(alloc, itemSize, count)
	}
	var err error
	if w.h2dCtrl == nil {
		if w.h2dCtrl, err = allocRing(H2DCtrlItemSize, 64); err != nil {
			return err
		}
	}
	if w.d2hCtrl == nil {
		if w.d2hCtrl, err = allocRing(D2HCtrlItemSize, 64); err != nil {
			return err
		}
	}
	if w.h2dRxPost == nil {
		if w.h2dRxPost, err = allocRing(H2DRxPostSize, 64); err != nil {
			return err
		}
	}
	if w.d2hRxCpl == nil {
		if w.d2hRxCpl, err = allocRing(D2HRxCplSize, 64); err != nil {
			return err
		}
	}
	if w.h2dTxFlow == nil {
		if w.h2dTxFlow, err = allocRing(48, 64); err != nil {
			return err
		}
	}
	if w.d2hTxCpl == nil {
		if w.d2hTxCpl, err = allocRing(D2HTxCplSize, 64); err != nil {
			return err
		}
	}
	// Publish ring DMA bus addresses into firmware's RingInfo block in TCM.
	if ringInfoPtr != 0 && uint64(ringInfoPtr)+48 <= tcmSize {
		rings := []*Ring{w.h2dCtrl, w.d2hCtrl, w.h2dRxPost, w.d2hRxCpl, w.h2dTxFlow, w.d2hTxCpl}
		for i, r := range rings {
			off := uint64(ringInfoPtr) + uint64(i*8)
			w.tcm.Write32(off, uint32(r.Buf.Bus))
			w.tcm.Write32(off+4, uint32(r.Buf.Bus>>32))
		}
	}
	// Pre-post RX buffers for incoming Ethernet frames.
	if err := w.postRXBuffers(alloc, 16); err != nil {
		return err
	}
	return nil
}

// CloseRings releases all DMA buffers allocated for MsgBuf rings and RX/TX slots.
func (w *Device) CloseRings() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range []*Ring{w.h2dCtrl, w.d2hCtrl, w.h2dRxPost, w.d2hRxCpl, w.h2dTxFlow, w.d2hTxCpl} {
		if r != nil {
			r.Free()
		}
	}
	w.h2dCtrl, w.d2hCtrl, w.h2dRxPost, w.d2hRxCpl, w.h2dTxFlow, w.d2hTxCpl = nil, nil, nil, nil, nil, nil
	for id, b := range w.rxSlots {
		b.Free()
		delete(w.rxSlots, id)
	}
	for id, b := range w.txSlots {
		b.Free()
		delete(w.txSlots, id)
	}
}
