// Package pmgr is Apple's power manager as m1n1 drives it from the ADT
// (src/pmgr.c): /arm-io/pmgr's "devices" table (48-byte records), its
// "ps-regs" (which reg window and offset each power-state register bank is
// at) and per-device power-state registers. Power-on walks a device's
// parents first, as pmgr_set_mode_recursive does.
//
// drivers/apple/pmgr is the kernel's driver for the same block, from the
// FDT that GoBoot builds; this package exists because GoBoot runs before
// there is an FDT.
package pmgr

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/adt"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/adtx"
)

// Power-state register fields (pmgr.c).
const (
	Reset        = 1 << 31
	AutoEnable   = 1 << 28
	WasClkgated  = 1 << 9
	WasPwrgated  = 1 << 8
	PSActualMask = 0xf << 4
	PSTargetMask = 0xf

	PSActive  = 0xf
	PSPwrgate = 0x0

	flagVirtual = 0x10
	maxDepth    = 32
	recordSize  = 48

	// DieOffset is the distance between dies' PMGR blocks (pmgr.h).
	DieOffset = 0x2000000000
)

// Device is one record of the "devices" table.
type Device struct {
	Flags      uint8
	ID1        uint8
	Parent8    [2]uint8  // parents when IDs are u8
	Parent16   [2]uint16 // parents when IDs are u16
	AddrOffset uint8
	PSRegIdx   uint8
	GroupOff   uint32 // group_and_offset: offset 23:0, group 31:24
	ID2        uint16
	Name       string
}

// PMGR is the parsed tables plus the register windows they point at.
type PMGR struct {
	Devices  []Device
	psregs   []uint32 // triples: reg index, offset, mask
	regs     []uint64 // pmgr reg windows (translated)
	dies     int
	u8id     bool
	grouped  bool
	features *adt.Node
}

// FromADT parses /arm-io/pmgr.
func FromADT(root *adt.Node) (*PMGR, error) {
	n := root.Find("/arm-io/pmgr")
	if n == nil {
		return nil, errors.New("pmgr: no /arm-io/pmgr")
	}
	p := &PMGR{dies: 1, features: n}
	if d, ok := adtx.U32(root.Find("/arm-io"), "die-count"); ok {
		p.dies = int(d)
	}
	if p.dies < 1 || p.dies > 16 {
		return nil, fmt.Errorf("pmgr: die-count %d", p.dies)
	}
	p.psregs = adtx.U32s(n, "ps-regs")
	if len(p.psregs) == 0 {
		p.grouped = true
		p.psregs = adtx.U32s(n, "ps-groups")
	}
	if len(p.psregs) == 0 || len(p.psregs)%3 != 0 {
		return nil, errors.New("pmgr: no ps-regs")
	}
	for i := 0; ; i++ {
		a, _, err := adtx.Reg(n, "reg", i)
		if err != nil {
			break
		}
		p.regs = append(p.regs, a)
	}
	raw, ok := n.Prop("devices")
	if !ok || len(raw) == 0 || len(raw)%recordSize != 0 {
		return nil, errors.New("pmgr: no devices table")
	}
	le := binary.LittleEndian
	for o := 0; o < len(raw); o += recordSize {
		r := raw[o : o+recordSize]
		name := r[32:48]
		if i := bytes.IndexByte(name, 0); i >= 0 {
			name = name[:i]
		}
		p.Devices = append(p.Devices, Device{
			Flags: r[0], ID1: r[3],
			Parent8:    [2]uint8{r[4], r[5]},
			Parent16:   [2]uint16{le.Uint16(r[4:]), le.Uint16(r[6:])},
			AddrOffset: r[10], PSRegIdx: r[11],
			GroupOff: le.Uint32(r[16:]),
			ID2:      le.Uint16(r[26:]),
			Name:     string(name),
		})
	}
	if len(p.Devices) >= 2 {
		p.u8id = p.Devices[0].ID1 != p.Devices[1].ID1
	}
	return p, p.validate()
}

// ID is a device's ID (u8 or u16 tables).
func (p *PMGR) ID(d *Device) uint16 {
	if p.u8id {
		return uint16(d.ID1)
	}
	return d.ID2
}

func (p *PMGR) parents(d *Device) [2]uint16 {
	if p.u8id {
		return [2]uint16{uint16(d.Parent8[0]), uint16(d.Parent8[1])}
	}
	return d.Parent16
}

// ByID finds a device.
func (p *PMGR) ByID(id uint16) (*Device, bool) {
	for i := range p.Devices {
		if p.ID(&p.Devices[i]) == id {
			return &p.Devices[i], true
		}
	}
	return nil, false
}

// ByName finds a device by its name ("DISP0_CPU0", "ANS2").
func (p *PMGR) ByName(name string) (*Device, bool) {
	for i := range p.Devices {
		if p.Devices[i].Name == name {
			return &p.Devices[i], true
		}
	}
	return nil, false
}

// Addr is the power-state register of d on die (pmgr_device_get_addr).
func (p *PMGR) Addr(die int, d *Device) (uint64, error) {
	if die >= p.dies {
		return 0, fmt.Errorf("pmgr: die %d of %d", die, p.dies)
	}
	idx := int(d.PSRegIdx)
	if p.grouped {
		idx = int(d.GroupOff >> 24)
	}
	if (idx+1)*3 > len(p.psregs) {
		return 0, fmt.Errorf("pmgr: %s: ps-reg %d out of range", d.Name, idx)
	}
	ri, off := int(p.psregs[3*idx]), uint64(p.psregs[3*idx+1])
	if ri >= len(p.regs) {
		return 0, fmt.Errorf("pmgr: %s: reg window %d out of range", d.Name, ri)
	}
	a := p.regs[ri] + off + uint64(die)*DieOffset
	if p.grouped {
		a += uint64(d.GroupOff & 0xffffff)
	} else {
		a += uint64(d.AddrOffset) << 3
	}
	return a, nil
}

// validate checks the parent graph has no loops and every real device has
// an address (pmgr_validate_topology).
func (p *PMGR) validate() error {
	ids := map[uint16]bool{}
	for i := range p.Devices {
		d := &p.Devices[i]
		id := p.ID(d)
		if id == 0 || ids[id] {
			return fmt.Errorf("pmgr: device %q has ID %d (zero or repeated)", d.Name, id)
		}
		ids[id] = true
		if err := p.checkParents(id, nil); err != nil {
			return err
		}
		if d.Flags&flagVirtual == 0 {
			for die := 0; die < p.dies; die++ {
				if _, err := p.Addr(die, d); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (p *PMGR) checkParents(id uint16, anc []uint16) error {
	if len(anc) >= maxDepth {
		return errors.New("pmgr: parent chain too deep")
	}
	d, ok := p.ByID(id)
	if !ok {
		if len(anc) == 0 {
			return fmt.Errorf("pmgr: no device %d", id)
		}
		return nil // Apple's tables name parents they don't list (as upstream m1n1)
	}
	for _, a := range anc {
		if a == id {
			return fmt.Errorf("pmgr: parent loop at %s", d.Name)
		}
	}
	for _, par := range p.parents(d) {
		if par != 0 {
			if err := p.checkParents(par, append(anc, id)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Feature is a pmgr feature property (pmgr_get_feature), 0 if absent.
func (p *PMGR) Feature(name string) uint32 {
	v, _ := adtx.U32(p.features, name)
	return v
}

// SetMode moves one power-state register to mode and waits for it
// (pmgr_set_mode, PMGR_POLL_TIMEOUT 10 ms).
func SetMode(bus mmio.Regs, addr uint64, mode uint32) error {
	v := bus.Read32(addr)
	v = v&^(AutoEnable|WasClkgated|WasPwrgated|PSTargetMask) | mode
	bus.Write32(addr, v)
	deadline := time.Now().Add(10 * time.Millisecond)
	for (bus.Read32(addr)&PSActualMask)>>4 != mode {
		if time.Now().After(deadline) {
			return fmt.Errorf("pmgr: %#x stuck at %#x (wanted mode %#x)", addr, bus.Read32(addr), mode)
		}
	}
	return nil
}

// PowerOn turns a device and its parents on, parents first.
func (p *PMGR) PowerOn(bus mmio.Regs, die int, id uint16) error { return p.setRec(bus, die, id, PSActive, 0) }

// PowerOff gates one device (not its parents: pmgr_power_disable).
func (p *PMGR) PowerOff(bus mmio.Regs, die int, id uint16) error {
	d, ok := p.ByID(id)
	if !ok {
		return fmt.Errorf("pmgr: no device %d", id)
	}
	if d.Flags&flagVirtual != 0 {
		return nil
	}
	a, err := p.Addr(die, d)
	if err != nil {
		return err
	}
	return SetMode(bus, a, PSPwrgate)
}

func (p *PMGR) setRec(bus mmio.Regs, die int, id uint16, mode uint32, depth int) error {
	if id == 0 || depth >= maxDepth {
		return errors.New("pmgr: bad device or chain")
	}
	d, ok := p.ByID(id)
	if !ok {
		return fmt.Errorf("pmgr: no device %d", id)
	}
	for _, par := range p.parents(d) {
		if par != 0 {
			if err := p.setRec(bus, die, par, mode, depth+1); err != nil {
				return err
			}
		}
	}
	if d.Flags&flagVirtual != 0 {
		return nil
	}
	a, err := p.Addr(die, d)
	if err != nil {
		return err
	}
	return SetMode(bus, a, mode)
}

// PowerOnNode turns on every device in an ADT node's clock-gates
// (pmgr_adt_power_enable): IDs with the die in bits 31:28.
func (p *PMGR) PowerOnNode(bus mmio.Regs, n *adt.Node) error {
	gates := adtx.U32s(n, "clock-gates")
	if len(gates) == 0 {
		return fmt.Errorf("pmgr: %s has no clock-gates", n.Path)
	}
	for _, g := range gates {
		if err := p.PowerOn(bus, int(g>>28), uint16(g)); err != nil {
			return err
		}
	}
	return nil
}

// PowerOffNode turns off every device in an ADT node's clock-gates
// (pmgr_adt_power_disable).
func (p *PMGR) PowerOffNode(bus mmio.Regs, n *adt.Node) error {
	gates := adtx.U32s(n, "clock-gates")
	if len(gates) == 0 {
		return fmt.Errorf("pmgr: %s has no clock-gates", n.Path)
	}
	for i := len(gates) - 1; i >= 0; i-- {
		g := gates[i]
		if err := p.PowerOff(bus, int(g>>28), uint16(g)); err != nil {
			return err
		}
	}
	return nil
}

// Init is pmgr_init's clean-up: every device that is on (or set to come on
// by itself) gets its parents on too, so nothing runs with a gated parent.
func (p *PMGR) Init(bus mmio.Regs) error {
	for die := 0; die < p.dies; die++ {
		for i := range p.Devices {
			d := &p.Devices[i]
			if d.Flags&flagVirtual != 0 {
				continue
			}
			a, err := p.Addr(die, d)
			if err != nil {
				return err
			}
			r := bus.Read32(a)
			if r&AutoEnable == 0 && r&PSTargetMask != PSActive {
				continue
			}
			for _, par := range p.parents(d) {
				if par == 0 {
					continue
				}
				pd, ok := p.ByID(par)
				if !ok || pd.Flags&flagVirtual != 0 {
					continue
				}
				pa, err := p.Addr(die, pd)
				if err != nil {
					return err
				}
				pr := bus.Read32(pa)
				if pr&AutoEnable == 0 && pr&PSTargetMask != PSActive {
					if err := SetMode(bus, pa, PSActive); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// Chain is the power-state register addresses that turning id on touches,
// parents first, without repeats or virtual devices (the order PowerOn
// uses): for drivers that switch domains themselves, like
// drivers/apple/ans.
func (p *PMGR) Chain(die int, id uint16) ([]Named, error) {
	var out []Named
	seen := map[uint64]bool{}
	var walk func(id uint16, depth int) error
	walk = func(id uint16, depth int) error {
		if depth >= maxDepth {
			return errors.New("pmgr: parent chain too deep")
		}
		d, ok := p.ByID(id)
		if !ok {
			return fmt.Errorf("pmgr: no device %d", id)
		}
		for _, par := range p.parents(d) {
			if par != 0 {
				if _, ok := p.ByID(par); !ok {
					continue // unlisted parent, as checkParents
				}
				if err := walk(par, depth+1); err != nil {
					return err
				}
			}
		}
		if d.Flags&flagVirtual != 0 {
			return nil
		}
		a, err := p.Addr(die, d)
		if err != nil {
			return err
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, Named{d.Name, a})
		}
		return nil
	}
	return out, walk(id, 0)
}

// Named is a device's name and power-state register.
type Named struct {
	Name string
	Addr uint64
}
