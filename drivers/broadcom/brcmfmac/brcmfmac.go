package brcmfmac

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"godeep/drivers/pci"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

// PCI identification for Broadcom BCM4387 Wi-Fi on M1 Pro.
const (
	Compatible     = "pciclass,028000"
	VendorBroadcom = 0x14e4
	DeviceBCM4387  = 0x4433
)

// Firmware holds the blobs uploaded into the BCM4387. Image and NVRAM are
// required to boot. CLM and TxCap are the regulatory and transmit-cap blobs
// downloaded over iovars after the firmware is up. Empty slices are absent
// (a build without `make wififw`).
type Firmware struct {
	Image []byte // firmware.bin (TRX or raw)
	NVRAM []byte // nvram.txt (plain text; packed via PackNVRAM)
	CLM   []byte // clm.blob
	TxCap []byte // txcap.blob
}

// Device is the published service for a discovered Broadcom Wi-Fi controller.
// Once Boot succeeds, it serves as a full netdev.NIC.
type Device struct {
	mu            sync.Mutex
	ioctlMu       sync.Mutex
	fn            *pci.Function
	bp            *Backplane
	tcm           mmio.Regs
	alloc         *dma.Allocator
	chip          ChipInfo
	cores         []Core
	pcie2Base     uint32
	shared        SharedInfo
	booted        bool
	linkUp        bool
	ssid          string
	joinSSID      string
	joinPass      string
	pendingRejoin bool
	rejoins       int
	mac           [6]byte
	state         string

	transID   uint16
	nextPktID uint32
	h2dCtrl   *Ring
	d2hCtrl   *Ring
	h2dRxPost *Ring
	d2hRxCpl  *Ring
	h2dTxFlow *Ring
	d2hTxCpl  *Ring
	rxSlots   map[uint32]*dma.Buffer
	txSlots   map[uint32]*dma.Buffer
	rxFrames  atomic.Uint64
	txFrames  atomic.Uint64
}

// Chip returns the identified Broadcom chip info.
func (w *Device) Chip() ChipInfo { return w.chip }

// Cores returns the AXI/DMP cores enumerated from EROM.
func (w *Device) Cores() []Core { return append([]Core(nil), w.cores...) }

// Backplane returns the synchronized BAR0 backplane accessor.
func (w *Device) Backplane() *Backplane { return w.bp }

// UploadFirmware loads a firmware image (at offset 0) and packed NVRAM (at the
// top of tcmSize) into BAR2 TCM using 32-bit word writes.
func (w *Device) UploadFirmware(fw Firmware, tcmSize uint64) error {
	if w.tcm == nil || tcmSize < 4096 {
		return errors.New("brcmfmac: TCM window unavailable")
	}
	payload, err := ParseTRX(fw.Image)
	if err != nil {
		return err
	}
	nvram := PackNVRAM(fw.NVRAM)
	if uint64(len(payload)+len(nvram)) > tcmSize {
		return fmt.Errorf("brcmfmac: firmware (%d) + nvram (%d) exceeds TCM (%d)", len(payload), len(nvram), tcmSize)
	}
	writeWords(w.tcm, 0, payload)
	writeWords(w.tcm, tcmSize-uint64(len(nvram)), nvram)
	w.mu.Lock()
	w.state = fmt.Sprintf("firmware loaded (%d B code, %d B NVRAM)", len(payload), len(nvram))
	w.mu.Unlock()
	return nil
}

func writeWords(r mmio.Regs, base uint64, data []byte) {
	for off := 0; off < len(data); off += 4 {
		var w [4]byte
		copy(w[:], data[off:])
		r.Write32(base+uint64(off), binary.LittleEndian.Uint32(w[:]))
	}
}

// Devices reports controller identification and state for lsdev.
func (w *Device) Devices() []string {
	w.mu.Lock()
	st := w.state
	booted := w.booted
	w.mu.Unlock()
	line := fmt.Sprintf("%s (PCI %04x:%04x, %d AXI cores): %s",
		w.chip, w.fn.Vendor, w.fn.Device, len(w.cores), st)
	if booted {
		line += fmt.Sprintf("; rx %d frames, tx %d frames", w.rxFrames.Load(), w.txFrames.Load())
	}
	return []string{line}
}

// Driver returns the PCI driver for Broadcom FullMAC Wi-Fi controllers.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		fn, ok := d.Config.(*pci.Function)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("brcmfmac: no PCI function")
		}
		if fn.Vendor != VendorBroadcom {
			return fmt.Errorf("brcmfmac: unsupported vendor %04x:%04x", fn.Vendor, fn.Device)
		}
		if fn.BARs[0].Size == 0 {
			return errors.New("brcmfmac: BAR0 not assigned")
		}
		bp := NewBackplane(fn, regs(fn.BARs[0].CPU))
		chip := bp.ReadChipInfo()
		cores := bp.EnumerateCores(chip.EROMPtr)

		var tcm mmio.Regs
		if fn.BARs[2].Size > 0 {
			tcm = regs(fn.BARs[2].CPU)
		}

		svc := &Device{
			fn:    fn,
			bp:    bp,
			tcm:   tcm,
			alloc: fn.DMA,
			chip:  chip,
			cores: cores,
			state: "probed, booting firmware",
		}
		defer svc.CloseRings()
		fw, err := LoadFirmware()
		if err != nil {
			return err
		}
		if len(fw.Image) == 0 || len(fw.NVRAM) == 0 {
			svc.state = "probed, no firmware in the image (make wififw, then rebuild)"
			d.Ready(unbooted{svc})
			<-ctx.Done()
			return nil
		}
		if fn.BARs[2].Size < 4096 {
			svc.state = "probed, BAR2 TCM window unavailable"
			d.Ready(unbooted{svc})
			<-ctx.Done()
			return nil
		}
		// Publish the chip id before the boot wait, and stay up if the
		// boot fails. Returning the error would restart the driver and
		// lsdev would never show which step stopped.
		d.Ready(unbooted{svc})
		if err := svc.bringUp(ctx, fw, fn.BARs[2].Size); err != nil {
			svc.mu.Lock()
			svc.state = err.Error()
			svc.mu.Unlock()
			d.Ready(unbooted{svc})
			<-ctx.Done()
			return nil
		}
		d.Ready(svc)
		return svc.serve(ctx)
	}}
}

// unbooted is the lsdev service before firmware is in the image. It is not a
// netdev.NIC, so netd does not bind to a radio that cannot send.
type unbooted struct{ w *Device }

func (u unbooted) Devices() []string { return u.w.Devices() }

// bringUp boots the firmware, downloads regulatory blobs, and reads the MAC.
// On success the Device is a netdev.NIC that sends once it has associated.
func (w *Device) bringUp(ctx context.Context, fw Firmware, tcmSize uint64) error {
	if err := w.Boot(ctx, fw, tcmSize); err != nil {
		return err
	}
	if err := w.LoadBlob(ctx, "clmload", BlobCLM, fw.CLM); err != nil {
		return fmt.Errorf("brcmfmac: clm: %w", err)
	}
	if err := w.LoadBlob(ctx, "txcapload", BlobTxCap, fw.TxCap); err != nil {
		return fmt.Errorf("brcmfmac: txcap: %w", err)
	}
	mac, err := w.ReadMAC(ctx)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.state = fmt.Sprintf("up %s, not associated", netHardware(mac))
	w.mu.Unlock()
	return nil
}

func netHardware(mac [6]byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}
