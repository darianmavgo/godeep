package pcie

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/mmio"
)

// T6000 is m1n1's pcie_init_controller for apcie,t6000 (the T81XX sequence,
// not T602X). GoBoot copies it out of the ADT; this driver applies it after
// the power domains are on. Applying it earlier would be wiped if a domain
// powers on afterwards.
//
// PHY is the shared PHY (ADT reg index 2), not a port's lane PHY.
// Tunable blobs are raw 24-byte local records.
type T6000 struct {
	AXI, PHY, PHYIP, Fuse  uint64
	AXI2AF, Common, PHYTun []byte
	PLL, AUSPMA            []byte
}

// Registers m1n1 programs before Linux (or this driver) trains the link.
// T602X-only registers are intentionally absent.
const (
	phyCtrl        = 0x000
	phyCtrlClk0Req = 1 << 0
	phyCtrlClk1Req = 1 << 1
	phyCtrlClk0Ack = 1 << 2
	phyCtrlClk1Ack = 1 << 3
	phyCtrlReset   = 1 << 7 // APCIE_PHY_CTRL_RESET_T8103

	phyIfCtrl    = 0x024
	phyIfCtrlRun = 1 << 0

	linkstsBusy = 1 << 2

	// DesignWare DBI, accessed through the port's ECAM window.
	dbiROWr       = 0x8bc
	dbiROWrEn     = 1 << 0
	dbiPortLink   = 0x710
	dbiLinkMode   = 0x3f << 16 // one lane is 1 in this field
	dbiLinkWidth  = 0x80c
	dbiWidthField = 0x1f << 8
	dbiSpeedChg   = 1 << 17

	pcieCap    = 0x70
	lnkCap     = 0x0c
	lnkCapSLS  = 0xf
	lnkCapMLW  = 0x3f << 4
	lnkCap2    = 0x2c
	lnkCap2SLS = 0x7e // bits 6:1
	lnkCtl2    = 0x30
	lnkCtl2TLS = 0xf
)

// tunableRegs is the width m1n1's tunables use. Window implements it; a
// 32-bit-only mapping cannot apply these records.
type tunableRegs interface {
	mmio.Regs
	Read8(off uint64) uint8
	Store8(off uint64, v uint8)
	Read16(off uint64) uint16
	Write16(off uint64, v uint16)
	Read64(off uint64) uint64
	Write64(off uint64, v uint64)
}

// localTunable is one ADT record: offset, access size in bytes, mask, value.
type localTunable struct {
	Off         uint32
	Size        uint32
	Mask, Value uint64
}

// parseLocalTunables decodes m1n1's struct tunable_local (24 bytes,
// little-endian). Size must be 1, 2, 4 or 8.
func parseLocalTunables(raw []byte) ([]localTunable, error) {
	if len(raw)%24 != 0 {
		return nil, fmt.Errorf("length %d is not a multiple of 24", len(raw))
	}
	le := binary.LittleEndian
	out := make([]localTunable, 0, len(raw)/24)
	for o := 0; o < len(raw); o += 24 {
		sz := le.Uint32(raw[o+4:])
		switch sz {
		case 1, 2, 4, 8:
		default:
			return nil, fmt.Errorf("record %d has size %d", o/24, sz)
		}
		out = append(out, localTunable{
			Off:   le.Uint32(raw[o:]),
			Size:  sz,
			Mask:  le.Uint64(raw[o+8:]),
			Value: le.Uint64(raw[o+16:]),
		})
	}
	return out, nil
}

// rmw is m1n1's mask8/16/32/64: (cur &^ mask) | value. The value is not
// masked again; bits of value outside mask are written.
func rmw(cur, mask, value uint64) uint64 { return cur&^mask | value }

func checkLocal(name string, raw []byte, required bool) error {
	if len(raw) == 0 {
		if required {
			return fmt.Errorf("pcie: %s missing", name)
		}
		return nil
	}
	if _, err := parseLocalTunables(raw); err != nil {
		return fmt.Errorf("pcie: %s: %w", name, err)
	}
	return nil
}

func (b *T6000) validate() error {
	if b == nil {
		return nil
	}
	if b.PHY == 0 || b.PHYIP == 0 || b.Fuse == 0 {
		return fmt.Errorf("pcie: t6000 bases incomplete (phy %#x phy-ip %#x fuse %#x)", b.PHY, b.PHYIP, b.Fuse)
	}
	if len(b.AXI2AF) > 0 && b.AXI == 0 {
		return errors.New("pcie: apcie-axi2af-tunables with no axi base")
	}
	for _, c := range []struct {
		name string
		raw  []byte
		req  bool
	}{
		{"apcie-axi2af-tunables", b.AXI2AF, false},
		{"apcie-common-tunables", b.Common, false},
		{"apcie-phy-tunables", b.PHYTun, false},
		{"apcie-phy-ip-pll-tunables", b.PLL, true},
		{"apcie-phy-ip-auspma-tunables", b.AUSPMA, true},
	} {
		if err := checkLocal(c.name, c.raw, c.req); err != nil {
			return err
		}
	}
	return nil
}

// fuseField is one row of m1n1's pcie_fuse_bits_t6000: width bits of src
// at srcBit, placed at dstBit. clear/set go into mask32.
func fuseField(src uint32, srcBit, dstBit, width int) (clear, set uint32) {
	if width <= 0 || width > 32 || srcBit < 0 || dstBit < 0 || srcBit+width > 32 || dstBit+width > 32 {
		return 0, 0
	}
	m := uint32((1 << width) - 1)
	return m << dstBit, ((src >> srcBit) & m) << dstBit
}

// t6000Fuses matches pcie_fuse_bits_t6000, including the repeated row.
var t6000Fuses = []struct {
	src, dst              uint16
	srcBit, dstBit, width uint8
}{
	{0x004c, 0x1004, 3, 2, 5},
	{0x0048, 0x522c, 26, 16, 5},
	{0x0048, 0x522c, 29, 9, 2},
	{0x0048, 0x522c, 26, 12, 3},
	{0x0048, 0x522c, 26, 16, 5},
	{0x0048, 0x52a4, 24, 17, 2},
	{0x004c, 0x5018, 2, 3, 1},
	{0x0048, 0x50a4, 14, 17, 2},
	{0x0048, 0x62a4, 14, 17, 2},
	{0x0048, 0x6220, 8, 14, 3},
	{0x0048, 0x6238, 2, 0, 6},
}

// bringupT6000 programs the controller. A returned error is fatal (the
// ports must not be touched). Per-port errors are in skip: that port is
// left alone so a bad blob cannot hang the read of an unprogrammed port.
func bringupT6000(ctx context.Context, d *dev.Device, regs func(uint64) mmio.Regs, c Config) (map[int]error, error) {
	b := c.Bringup
	if err := b.validate(); err != nil {
		return nil, err
	}
	if _, ok := regs(c.RC).(tunableRegs); !ok {
		return nil, errors.New("pcie: register window has no 8/16/64-bit access for tunables")
	}

	d.Logf("t6000: axi %#x phy %#x phy-ip %#x fuse %#x tunables axi2af %d common %d phy %d pll %d auspma %d ports %d",
		b.AXI, b.PHY, b.PHYIP, b.Fuse, len(b.AXI2AF), len(b.Common), len(b.PHYTun), len(b.PLL), len(b.AUSPMA), len(c.Ports))
	if len(b.AXI2AF) > 0 {
		d.Logf("t6000: apcie-axi2af-tunables")
		if err := applyLocal(regs(b.AXI), b.AXI2AF); err != nil {
			return nil, fmt.Errorf("pcie: apcie-axi2af-tunables: %w", err)
		}
	}
	d.Logf("t6000: rc+4")
	regs(c.RC).Write32(0x4, 0)
	if len(b.Common) > 0 {
		d.Logf("t6000: apcie-common-tunables")
		if err := applyLocal(regs(c.RC), b.Common); err != nil {
			return nil, fmt.Errorf("pcie: apcie-common-tunables: %w", err)
		}
	}
	if len(b.PHYTun) > 0 {
		d.Logf("t6000: apcie-phy-tunables")
		if err := applyLocal(regs(b.PHY), b.PHYTun); err != nil {
			return nil, fmt.Errorf("pcie: apcie-phy-tunables: %w", err)
		}
	}

	phy := regs(b.PHY)
	d.Logf("t6000: phy clk0")
	setBits(phy, phyCtrl, phyCtrlClk0Req)
	if err := poll(ctx, refclkTimeout, func() bool { return phy.Read32(phyCtrl)&phyCtrlClk0Ack != 0 }); err != nil {
		return nil, fmt.Errorf("pcie: phy clk0: %w", err)
	}
	d.Logf("t6000: phy clk1")
	setBits(phy, phyCtrl, phyCtrlClk1Req)
	if err := poll(ctx, refclkTimeout, func() bool { return phy.Read32(phyCtrl)&phyCtrlClk1Ack != 0 }); err != nil {
		return nil, fmt.Errorf("pcie: phy clk1: %w", err)
	}
	clearBits(phy, phyCtrl, phyCtrlReset)
	if err := sleep(ctx, time.Microsecond); err != nil {
		return nil, err
	}
	d.Logf("t6000: phyif run")
	setBits(regs(c.RC), phyIfCtrl, phyIfCtrlRun)
	if err := sleep(ctx, time.Microsecond); err != nil {
		return nil, err
	}

	d.Logf("t6000: fuses")
	applyFuses(regs(b.Fuse), regs(b.PHYIP))
	d.Logf("t6000: phy-ip pll")
	if err := applyLocal(regs(b.PHYIP), b.PLL); err != nil {
		return nil, fmt.Errorf("pcie: apcie-phy-ip-pll-tunables: %w", err)
	}
	d.Logf("t6000: phy-ip auspma")
	if err := applyLocal(regs(b.PHYIP), b.AUSPMA); err != nil {
		return nil, fmt.Errorf("pcie: apcie-phy-ip-auspma-tunables: %w", err)
	}

	ports := append([]Port(nil), c.Ports...)
	sort.Slice(ports, func(i, j int) bool { return ports[i].Index < ports[j].Index })
	skip := map[int]error{}
	for _, p := range ports {
		if err := bringupPort(ctx, d, regs, c, p); err != nil {
			d.Logf("%s: %v", p.Name, err)
			skip[p.Index] = err
		}
	}
	if len(skip) == 0 {
		return nil, nil
	}
	return skip, nil
}

func bringupPort(ctx context.Context, d *dev.Device, regs func(uint64) mmio.Regs, c Config, p Port) error {
	for _, item := range []struct {
		name string
		raw  []byte
	}{
		{"apcie-config-tunables", p.ConfigTun},
		{"pcie-rc-tunables", p.RCTun},
		{"pcie-rc-gen3-shadow-tunables", p.Gen3Tun},
		{"pcie-rc-gen4-shadow-tunables", p.Gen4Tun},
	} {
		if err := checkLocal(item.name, item.raw, true); err != nil {
			return fmt.Errorf("port %d: %w", p.Index, err)
		}
	}
	if p.HasSpeed && (p.MaxSpeed == 0 || p.MaxSpeed > 7) {
		return fmt.Errorf("pcie: port %d: invalid maximum-link-speed %d", p.Index, p.MaxSpeed)
	}

	port := regs(p.Base)
	d.Logf("port %d: config tunables at %#x", p.Index, p.Base)
	if err := applyLocal(port, p.ConfigTun); err != nil {
		return fmt.Errorf("pcie: port %d: apcie-config-tunables: %w", p.Index, err)
	}
	setBits(port, PORT_APPCLK, PORT_APPCLK_EN)
	setBits(port, PORT_PERST, PORT_PERST_OFF)
	d.Logf("port %d: waiting for status", p.Index)
	if err := poll(ctx, readyTimeout, func() bool { return port.Read32(PORT_STATUS)&PORT_STATUS_READY != 0 }); err != nil {
		return fmt.Errorf("pcie: port %d: status: %w", p.Index, err)
	}
	d.Logf("port %d: waiting for link idle", p.Index)
	if err := poll(ctx, readyTimeout, func() bool { return port.Read32(PORT_LINKSTS)&linkstsBusy == 0 }); err != nil {
		return fmt.Errorf("pcie: port %d: link idle: %w", p.Index, err)
	}

	cfgBase := c.Host.ECAM + uint64(p.Index)<<15
	cfg := regs(cfgBase)
	d.Logf("port %d: dbi at %#x", p.Index, cfgBase)
	setBits(cfg, dbiROWr, dbiROWrEn)
	if err := applyLocal(cfg, p.RCTun); err != nil {
		return fmt.Errorf("pcie: port %d: pcie-rc-tunables: %w", p.Index, err)
	}
	if err := applyLocal(cfg, p.Gen3Tun); err != nil {
		return fmt.Errorf("pcie: port %d: pcie-rc-gen3-shadow-tunables: %w", p.Index, err)
	}
	if err := applyLocal(cfg, p.Gen4Tun); err != nil {
		return fmt.Errorf("pcie: port %d: pcie-rc-gen4-shadow-tunables: %w", p.Index, err)
	}
	if p.HasSpeed {
		mask32(cfg, pcieCap+lnkCap, lnkCapSLS, p.MaxSpeed)
		mask32(cfg, pcieCap+lnkCap2, lnkCap2SLS, ((uint32(1)<<p.MaxSpeed)-1)<<1)
		w, ok := cfg.(tunableRegs)
		if !ok {
			return errors.New("pcie: register window has no 16-bit access")
		}
		off := uint64(pcieCap + lnkCtl2)
		w.Write16(off, uint16(rmw(uint64(w.Read16(off)), lnkCtl2TLS, uint64(p.MaxSpeed))))
		setBits(cfg, dbiLinkWidth, dbiSpeedChg)
	}
	mask32(cfg, dbiPortLink, dbiLinkMode, 1<<16)
	mask32(cfg, dbiLinkWidth, dbiWidthField, 1<<8)
	mask32(cfg, pcieCap+lnkCap, lnkCapMLW, 1<<4)
	clearBits(cfg, dbiROWr, dbiROWrEn)

	sts := port.Read32(PORT_LINKSTS)
	d.Logf("port %d: controller ready, linksts %#x", p.Index, sts)
	return nil
}

func mask32(r mmio.Regs, off uint64, clear, set uint32) {
	r.Write32(off, r.Read32(off)&^clear|set)
}

func applyFuses(fuse, phyIP mmio.Regs) {
	for _, f := range t6000Fuses {
		src := fuse.Read32(uint64(f.src))
		clear, set := fuseField(src, int(f.srcBit), int(f.dstBit), int(f.width))
		off := uint64(f.dst)
		phyIP.Write32(off, phyIP.Read32(off)&^clear|set)
	}
}

func applyLocal(r mmio.Regs, raw []byte) error {
	w, ok := r.(tunableRegs)
	if !ok {
		return errors.New("register window has no 8/16/64-bit access")
	}
	ts, err := parseLocalTunables(raw)
	if err != nil {
		return err
	}
	for _, t := range ts {
		off := uint64(t.Off)
		switch t.Size {
		case 1:
			w.Store8(off, uint8(rmw(uint64(w.Read8(off)), t.Mask, t.Value)))
		case 2:
			w.Write16(off, uint16(rmw(uint64(w.Read16(off)), t.Mask, t.Value)))
		case 4:
			w.Write32(off, uint32(rmw(uint64(w.Read32(off)), t.Mask, t.Value)))
		case 8:
			w.Write64(off, rmw(w.Read64(off), t.Mask, t.Value))
		default:
			return fmt.Errorf("size %d", t.Size)
		}
	}
	return nil
}
