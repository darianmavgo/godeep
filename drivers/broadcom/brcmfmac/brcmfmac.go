package brcmfmac

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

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
	Cal   []byte // the platform's calibration blob (device tree brcm,cal-blob), not a file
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
	associated    bool // the firmware said link up (EventLink); linkUp is also set optimistically by Connect
	ssid          string
	joinSSID      string
	linkEvents    uint64 // events about the link so far
	joinPass      string
	pendingRejoin bool
	rejoins       int
	mac           [6]byte
	state         string
	off           bool      // the person turned the radio off (SetPower)
	left          bool      // the person left the network (Disconnect), and hasn't joined since
	joinAt        time.Time // when the last join was asked for
	joinFail      string    // why it didn't work ("": it did, or is under way)
	joins         uint64    // joins that worked since boot
	scan          *scanRun  // the scan in progress

	transID   uint16
	nextPktID atomic.Uint32
	h2dCtrl   *Ring
	d2hCtrl   *Ring
	h2dRxPost *Ring
	d2hRxCpl  *Ring
	d2hTxCpl  *Ring
	rxSlots   map[uint32]*dma.Buffer
	txSlots   map[uint32]*dma.Buffer
	ioctlBufs map[uint32]*dma.Buffer
	eventBufs map[uint32]*dma.Buffer
	flows     map[[6]byte]*Ring
	idxBuf    *dma.Buffer
	scratch   *dma.Buffer
	ringupd   *dma.Buffer
	idxSize   int
	idxStride uint32
	flowW     uint32
	flowR     uint32
	maxFlow   int
	nextFlow  uint16
	rxDataOff uint32
	mb0       uint32
	mb1       uint32
	assocOK   bool
	eapOK     bool
	logf      func(string, ...any)
	rxFrames  atomic.Uint64
	txFrames  atomic.Uint64
}

// Chip returns the identified Broadcom chip info.
func (w *Device) Chip() ChipInfo { return w.chip }

// Cores returns the AXI/DMP cores enumerated from EROM.
func (w *Device) Cores() []Core { return append([]Core(nil), w.cores...) }

// Backplane returns the synchronized BAR0 backplane accessor.
func (w *Device) Backplane() *Backplane { return w.bp }

// UploadFirmware writes the firmware at the chip's RAM base and the packed
// NVRAM at the top of its RAM, with the random seed below the NVRAM on
// chips that want one (brcmf_pcie_download_fw_nvram). The ARM must be
// halted (setPassive). It returns the reset vector (the image's first word).
func (w *Device) UploadFirmware(fw Firmware, l layout) (uint32, error) {
	payload, err := ParseTRX(fw.Image)
	if err != nil {
		return 0, err
	}
	if len(payload) < 4 {
		return 0, errors.New("brcmfmac: firmware image too short")
	}
	nvram := PackNVRAM(fw.NVRAM)
	top := l.ramBase + l.ramSize
	// the bootloader's heap sits above the firmware; nothing may go below it
	heapEnd := (l.ramBase+uint32(len(payload))+blHeapStartGap+3)&^3 + blHeapSize
	low := top - uint32(len(nvram))
	if l.seed {
		low -= 8 + randomSeedLength
	}
	if uint64(len(payload)+len(nvram)) > uint64(l.ramSize) || low < heapEnd {
		return 0, fmt.Errorf("brcmfmac: firmware (%d) + nvram (%d) don't fit in RAM %#x+%#x", len(payload), len(nvram), l.ramBase, l.ramSize)
	}
	writeWords(w.tcm, uint64(l.ramBase), payload)
	// the firmware puts its shared-info address here once it runs
	w.tcm.Write32(uint64(top-4), 0)
	addr := top - uint32(len(nvram))
	writeWords(w.tcm, uint64(addr), nvram)
	if l.seed {
		seed, err := randomSeed()
		if err != nil {
			return 0, err
		}
		footerAt, footer, seedAt := seedFooter(addr)
		writeWords(w.tcm, uint64(footerAt), footer[:])
		writeWords(w.tcm, uint64(seedAt), seed)
	}
	w.mu.Lock()
	w.state = fmt.Sprintf("firmware loaded (%d B code at %#x, %d B NVRAM, seed %v)", len(payload), l.ramBase, len(nvram), l.seed)
	w.mu.Unlock()
	return binary.LittleEndian.Uint32(payload), nil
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
func Driver(regs func(base uint64) mmio.Regs) dev.Driver { return DriverWith(regs, nil) }

// DriverWith is Driver with the platform's calibration blob: calBlob, if
// not nil, returns it when the driver starts (the device tree's
// brcm,cal-blob on Apple machines, which m1n1 copies from Apple's ADT;
// Linux's "Calibration blob provided by platform").
func DriverWith(regs func(base uint64) mmio.Regs, calBlob func() []byte) dev.Driver {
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
		if fn.Device != DeviceBCM4387 {
			// BCM4387's Bluetooth function (14e4:5f71) has the same class;
			// it is not a FullMAC radio and has no driver yet
			d.Ready(otherFunction{fn})
			<-ctx.Done()
			return nil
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
			logf:  d.Logf,
		}
		defer svc.CloseRings()
		fw, err := LoadFirmware()
		if err != nil {
			return err
		}
		if calBlob != nil {
			fw.Cal = calBlob()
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

// Snapshot is the radio's link before the firmware is up (Booted is false).
func (u unbooted) Snapshot() WiFiSnap { return u.w.Snapshot() }

// otherFunction is the lsdev service of a Broadcom function this driver
// does not run.
type otherFunction struct{ fn *pci.Function }

func (o otherFunction) Devices() []string {
	return []string{fmt.Sprintf("PCI %04x:%04x: not Wi-Fi (Bluetooth on BCM4387), no driver yet", o.fn.Vendor, o.fn.Device)}
}

// bringUp boots the firmware, downloads regulatory blobs, and reads the MAC.
// On success the Device is a netdev.NIC that sends once it has associated.
func (w *Device) bringUp(ctx context.Context, fw Firmware, tcmSize uint64) error {
	if err := w.Boot(ctx, fw, tcmSize); err != nil {
		return err
	}
	w.setState(fmt.Sprintf("firmware booted, downloading CLM (%d bytes)", len(fw.CLM)))
	if err := w.LoadBlob(ctx, "clmload", BlobCLM, fw.CLM); err != nil {
		return fmt.Errorf("brcmfmac: clm: %w", err)
	}
	w.setState(fmt.Sprintf("CLM loaded, downloading TxCap (%d bytes)", len(fw.TxCap)))
	if err := w.LoadBlob(ctx, "txcapload", BlobTxCap, fw.TxCap); err != nil {
		return fmt.Errorf("brcmfmac: txcap: %w", err)
	}
	// after CLM and TxCap, as Linux's brcmf_c_preinit_dcmds
	w.setState(fmt.Sprintf("TxCap loaded, downloading calibration (%d bytes)", len(fw.Cal)))
	if err := w.LoadBlob(ctx, "calload", BlobCLM, fw.Cal); err != nil {
		return fmt.Errorf("brcmfmac: calibration: %w", err)
	}
	mac, err := w.ReadMAC(ctx)
	if err != nil {
		return err
	}
	w.setState(fmt.Sprintf("MAC %s, preparing station", netHardware(mac)))
	if err := w.prepareStation(ctx); err != nil {
		return err
	}
	w.setState(fmt.Sprintf("up %s, not associated", netHardware(mac)))
	return nil
}

func (w *Device) setState(s string) {
	w.mu.Lock()
	w.state = s
	w.mu.Unlock()
	w.log(s)
}

func (w *Device) log(format string, args ...any) {
	if w.logf != nil {
		w.logf(format, args...)
	}
}

func netHardware(mac [6]byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}
