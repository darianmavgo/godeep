package pci

// The modern (virtio 1.x) PCI transport: Parallels Desktop's virtio-gpu
// (1af4:1050). The device's registers are spread over its BARs; vendor
// capabilities in config space (ID 0x09) say where each structure is:
//
//	common   queues, features, status (layout below)
//	notify   doorbells: queue Q at offset QueueNotifyOff(Q) * multiplier
//	isr      interrupt causes (reading clears them)
//	device   the device-specific configuration

import (
	"context"
	"errors"
	"fmt"
	"time"

	kpci "godeep/drivers/pci"
	vmmio "godeep/drivers/virtio/mmio"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

// Common configuration structure offsets.
const (
	cDeviceFeatureSel = 0x00
	cDeviceFeature    = 0x04
	cDriverFeatureSel = 0x08
	cDriverFeature    = 0x0c
	cNumQueues        = 0x12
	cStatus           = 0x14
	cConfigGeneration = 0x15
	cQueueSelect      = 0x16
	cQueueSize        = 0x18
	cQueueMSIX        = 0x1a
	cQueueEnable      = 0x1c
	cQueueNotifyOff   = 0x1e
	cQueueDesc        = 0x20
	cQueueDriver      = 0x28
	cQueueDevice      = 0x30
)

// Capability types (cfg_type).
const (
	capCommon = 1
	capNotify = 2
	capISR    = 3
	capDevice = 4
)

// ModernDeviceID is the PCI device ID of virtio device id under the modern
// interface: 0x1040 + id (virtio-gpu, 16: 0x1050).
func ModernDeviceID(id int) uint16 { return uint16(0x1040 + id) }

// Cap is one virtio structure: BAR window plus offset and length.
type Cap struct {
	BAR    int
	Offset uint64
	Length uint64
}

// Caps are the structures a modern device's capabilities describe.
type Caps struct {
	Common, Notify, ISR, Device Cap
	NotifyMultiplier            uint32
	found                       uint8
}

// FindCaps walks f's capability list for the virtio structures.
func FindCaps(f *kpci.Function) (Caps, error) {
	var c Caps
	read8 := func(off uint64) uint8 { return uint8(f.ConfigRead32(off&^3) >> (8 * (off & 3))) }
	if f.ConfigRead32(kpci.COMMAND)>>16&0x10 == 0 {
		return c, errors.New("virtio-pci: no capability list")
	}
	seen := 0
	for p := uint64(read8(0x34) &^ 3); p != 0 && seen < 48; seen++ {
		if read8(p) == 0x09 {
			typ, bar := read8(p+3), int(read8(p+4))
			cp := Cap{BAR: bar, Offset: uint64(f.ConfigRead32(p + 8)), Length: uint64(f.ConfigRead32(p + 12))}
			if bar < 6 && typ >= capCommon && typ <= capDevice && c.found&(1<<typ) == 0 {
				c.found |= 1 << typ
				switch typ {
				case capCommon:
					c.Common = cp
				case capNotify:
					c.Notify = cp
					c.NotifyMultiplier = f.ConfigRead32(p + 16)
				case capISR:
					c.ISR = cp
				case capDevice:
					c.Device = cp
				}
			}
		}
		p = uint64(read8(p+1) &^ 3)
	}
	for _, t := range []uint8{capCommon, capNotify, capISR} {
		if c.found&(1<<t) == 0 {
			return c, fmt.Errorf("virtio-pci: capability type %d missing (not a modern device?)", t)
		}
	}
	return c, nil
}

// Modern is one initialized modern virtio-pci device, with the transport
// methods virtio drivers use.
type Modern struct {
	Common, Notify, ISR, Device mmio.NarrowRegs
	multiplier                  uint32
	hasDevice                   bool
	Features                    uint64
	caps                        Caps
	notifyAt                    map[int]uint64
}

// Describe reports the transport's state (for errors and lsdev).
func (m *Modern) Describe() string {
	r := m.Common
	s := fmt.Sprintf("caps common BAR%d+%#x notify BAR%d+%#x (x%d) isr BAR%d+%#x device BAR%d+%#x; status %#x features %#x queues %d",
		m.caps.Common.BAR, m.caps.Common.Offset, m.caps.Notify.BAR, m.caps.Notify.Offset, m.multiplier,
		m.caps.ISR.BAR, m.caps.ISR.Offset, m.caps.Device.BAR, m.caps.Device.Offset,
		r.Read8(cStatus), m.Features, r.Read16(cNumQueues))
	for q, at := range m.notifyAt {
		m.Common.Write16(cQueueSelect, uint16(q))
		s += fmt.Sprintf("; q%d size %d notify +%#x", q, r.Read16(cQueueSize), at)
	}
	return s
}

// InitModern resets the device described by caps (regs maps a BAR's CPU
// address to registers, f gives the BARs) and negotiates VERSION_1 plus
// whatever of want it offers. Set up queues, then call DriverOK.
func InitModern(ctx context.Context, f *kpci.Function, caps Caps, regs func(base uint64) mmio.Regs, want uint64) (*Modern, error) {
	win := func(c Cap) (mmio.NarrowRegs, error) {
		b := f.BARs[c.BAR]
		if b.CPU == 0 || !b.Unsized && c.Offset+c.Length > b.Size {
			return nil, fmt.Errorf("virtio-pci: structure at BAR%d+%#x (%#x bytes) outside the BAR (%#x)", c.BAR, c.Offset, c.Length, b.Size)
		}
		r, ok := regs(b.CPU + c.Offset).(mmio.NarrowRegs)
		if !ok {
			return nil, errors.New("virtio-pci: registers without 8/16-bit access")
		}
		return r, nil
	}
	m := &Modern{multiplier: caps.NotifyMultiplier, caps: caps, notifyAt: map[int]uint64{}}
	var err error
	if m.Common, err = win(caps.Common); err != nil {
		return nil, err
	}
	if m.Notify, err = win(caps.Notify); err != nil {
		return nil, err
	}
	if m.ISR, err = win(caps.ISR); err != nil {
		return nil, err
	}
	if caps.found&(1<<capDevice) != 0 {
		if m.Device, err = win(caps.Device); err != nil {
			return nil, err
		}
		m.hasDevice = true
	}
	r := m.Common
	r.Store8(cStatus, 0) // reset
	for deadline := time.Now().Add(time.Second); r.Read8(cStatus) != 0; {
		if time.Now().After(deadline) {
			return nil, errors.New("virtio-pci: reset timed out")
		}
		if err := sleep(ctx, 100*time.Microsecond); err != nil {
			return nil, err
		}
	}
	r.Store8(cStatus, vmmio.StatusAcknowledge)
	r.Store8(cStatus, vmmio.StatusAcknowledge|vmmio.StatusDriver)
	r.Write32(cDeviceFeatureSel, 0)
	dev := uint64(r.Read32(cDeviceFeature))
	r.Write32(cDeviceFeatureSel, 1)
	dev |= uint64(r.Read32(cDeviceFeature)) << 32
	if dev&vmmio.FeatureVersion1 == 0 {
		r.Store8(cStatus, vmmio.StatusFailed)
		return nil, errors.New("virtio-pci: device doesn't offer VERSION_1")
	}
	feat := dev & (want | vmmio.FeatureVersion1)
	r.Write32(cDriverFeatureSel, 0)
	r.Write32(cDriverFeature, uint32(feat))
	r.Write32(cDriverFeatureSel, 1)
	r.Write32(cDriverFeature, uint32(feat>>32))
	r.Store8(cStatus, vmmio.StatusAcknowledge|vmmio.StatusDriver|vmmio.StatusFeaturesOK)
	if r.Read8(cStatus)&vmmio.StatusFeaturesOK == 0 {
		r.Store8(cStatus, vmmio.StatusFailed)
		return nil, fmt.Errorf("virtio-pci: device rejected features %#x", feat)
	}
	m.Features = feat
	return m, nil
}

// DriverOK tells the device the driver is ready: queues are live.
func (m *Modern) DriverOK() {
	m.Common.Store8(cStatus, vmmio.StatusAcknowledge|vmmio.StatusDriver|vmmio.StatusFeaturesOK|vmmio.StatusDriverOK)
}

// Reset stops the device; it releases every queue buffer.
func (m *Modern) Reset() { m.Common.Store8(cStatus, 0) }

// Has reports whether feature bit f was negotiated.
func (m *Modern) Has(f uint64) bool { return m.Features&f != 0 }

// Ack reads (and so clears) the interrupt causes: bit 0 used buffers,
// bit 1 configuration change.
func (m *Modern) Ack() uint32 { return uint32(m.ISR.Read8(0)) }

// Config32 reads a 32-bit word of the device configuration, retrying if
// the device changed it meanwhile.
func (m *Modern) Config32(off uint64) uint32 {
	if !m.hasDevice {
		return 0
	}
	for {
		g := m.Common.Read8(cConfigGeneration)
		v := m.Device.Read32(off)
		if m.Common.Read8(cConfigGeneration) == g {
			return v
		}
	}
}

// SetConfig32 writes a 32-bit word of the device configuration.
func (m *Modern) SetConfig32(off uint64, v uint32) {
	if m.hasDevice {
		m.Device.Write32(off, v)
	}
}

// Queue sets up virtqueue index with up to max entries (fewer if the device
// offers fewer; rounded down to a power of two). The queue has no MSI-X
// vector: drivers poll it.
func (m *Modern) Queue(index, max int, a *dma.Allocator) (*vmmio.Queue, error) {
	r := m.Common
	if index >= int(r.Read16(cNumQueues)) {
		return nil, fmt.Errorf("virtio-pci: no queue %d", index)
	}
	m.Common.Write16(cQueueSelect, uint16(index))
	if r.Read16(cQueueEnable) != 0 {
		return nil, fmt.Errorf("virtio-pci: queue %d already live", index)
	}
	n := min(int(r.Read16(cQueueSize)), max)
	if n == 0 {
		return nil, fmt.Errorf("virtio-pci: queue %d not available", index)
	}
	for n&(n-1) != 0 {
		n &= n - 1
	}
	// The device may keep its own size (Parallels ignores a smaller one and
	// runs a 256-entry ring regardless): the rings must have the size it
	// reads back, or past the first lap the two sides look at different
	// slots.
	m.Common.Write16(cQueueSize, uint16(n))
	if got := int(r.Read16(cQueueSize)); got != n {
		if got == 0 || got&(got-1) != 0 || got > 32768 {
			return nil, fmt.Errorf("virtio-pci: queue %d: bad size %d", index, got)
		}
		n = got
	}
	notifyAt := uint64(r.Read16(cQueueNotifyOff)) * uint64(m.multiplier)
	m.notifyAt[index] = notifyAt
	q, err := vmmio.NewSplitQueue(index, n, a, func() { m.Notify.Write16(notifyAt, uint16(index)) })
	if err != nil {
		return nil, err
	}
	desc, driver, device := q.Rings()
	m.Common.Write16(cQueueSelect, uint16(index))
	m.Common.Write16(cQueueMSIX, 0xffff) // VIRTIO_MSI_NO_VECTOR
	// Parallels reads the address and enable fields back as 0: no
	// read-back check is possible.
	for _, w := range []struct {
		off uint64
		v   uint64
	}{{cQueueDesc, desc}, {cQueueDriver, driver}, {cQueueDevice, device}} {
		r.Write32(w.off, uint32(w.v))
		r.Write32(w.off+4, uint32(w.v>>32))
	}
	m.Common.Write16(cQueueEnable, 1)
	return q, nil
}
