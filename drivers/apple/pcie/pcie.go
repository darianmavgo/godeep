// Package pcie drives Apple's PCIe root complex ("apple,t6000-pcie"), the
// internal bus of the M1 Pro: Wi-Fi/Bluetooth (BCM4387) on port 0, the SD
// card reader (GL9755) on port 1.
//
// Ported from Asahi Linux's drivers/pci/controller/pcie-apple.c (Alyssa
// Rosenzweig, Marc Zyngier, Mark Kettenis; GPL-2.0). m1n1 initializes the
// root complex before the kernel. GoBoot does not, and instead puts the
// ADT bases and tunable blobs on the node (apple,apcie-phy and the rest);
// this driver applies that T6000 sequence after the power domains are on
// and before the first port read. With no apple,apcie-phy the old path
// remains: the loader already programmed the controller. The driver then
// brings each port's link up, sets up MSIs and the RID→SID table the
// DARTs need, and hands the ECAM window to drivers/pci, which numbers
// buses, assigns BARs and publishes each function.
//
// Differences from Linux: no INTx or port interrupt domain (link-up is
// polled; nothing here needs INTx), and every port's DART maps the whole
// DMA region once at IOVABase, as the DWC3 driver does.
package pcie

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/gpio"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/pci"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
)

// Compatible is the root complex's device-tree string on the M1 Pro.
const Compatible = "apple,t6000-pcie"

// Registers (pcie-apple.c, T8103 family, which includes T6000).
const (
	PHY_LANE_CFG            = 0x00000
	PHY_LANE_CFG_REFCLK0REQ = 1 << 0
	PHY_LANE_CFG_REFCLK1REQ = 1 << 1
	PHY_LANE_CFG_REFCLK0ACK = 1 << 2
	PHY_LANE_CFG_REFCLK1ACK = 1 << 3
	PHY_LANE_CFG_REFCLKEN   = 1<<9 | 1<<10
	PHY_LANE_CFG_REFCLKCGEN = 1<<30 | 1<<31
	PHY_LANE_CTL            = 0x00004
	PHY_LANE_CTL_CFGACC     = 1 << 15

	PORT_LTSSMCTL       = 0x00080
	PORT_LTSSMCTL_START = 1 << 0
	PORT_INTSTAT        = 0x00100
	PORT_INTMSK         = 0x00104
	PORT_MSICFG         = 0x00124
	PORT_MSICFG_EN      = 1 << 0
	PORT_MSICFG_L2NUM   = 4 // shift of log2(vectors)
	PORT_MSIBASE        = 0x00128
	PORT_MSIADDR        = 0x00168
	PORT_LINKSTS        = 0x00208
	PORT_LINKSTS_UP     = 1 << 0
	PORT_LINKCMDSTS     = 0x00210
	PORT_APPCLK         = 0x00800
	PORT_APPCLK_EN      = 1 << 0
	PORT_APPCLK_CGDIS   = 1 << 8
	PORT_STATUS         = 0x00804
	PORT_STATUS_READY   = 1 << 0
	PORT_REFCLK         = 0x00810
	PORT_REFCLK_EN      = 1 << 0
	PORT_REFCLK_CGDIS   = 1 << 8
	PORT_PERST          = 0x00814
	PORT_PERST_OFF      = 1 << 0
	PORT_RID2SID        = 0x00828
	PORT_RID2SID_VALID  = 1 << 31
	PORT_RID2SID_SID    = 16 // shift

	maxRID2SID = 64
)

// DoorbellAddr is where devices write MSIs: the port turns the write into
// an AIC interrupt. By convention the address macOS uses (bottom 4 GB,
// outside the DMA region's IOVAs).
const DoorbellAddr = 0xfffff000

// IOVABase is where the board's DMA region appears to devices.
const IOVABase = 0x1000_0000

func phyDefaultBase(port int) uint64 { return 0x84000 + 0x4000*uint64(port) }

// Timeouts, as Linux.
var (
	refclkTimeout = 50 * time.Millisecond
	readyTimeout  = 250 * time.Millisecond
	linkTimeout   = 500 * time.Millisecond
	pwrenDelay    = 100 * time.Millisecond // Tpvperl
	perstDelay    = 100 * time.Millisecond // after PERST# deassertion
)

// Port is one root port.
type Port struct {
	Index    int    // pci@N,0: the port's slot on bus 0
	Name     string // e.g. "pci@0,0"
	Base     uint64 // "portN" registers
	PHY      uint64 // its lane PHY (in the rc window)
	Resets   []gpio.Pin
	PowerKey string // SMC GPIO key of pwren ("gP0d"); "": none
	DART     uint64
	SID      int

	// Raw 24-byte tunables for the T6000 bring-up. Empty on an m1n1 tree.
	ConfigTun, RCTun, Gen3Tun, Gen4Tun []byte
	MaxSpeed                           uint32
	HasSpeed                           bool
}

// Config is what the board resolves from the device tree.
type Config struct {
	Host     pci.HostConfig
	RC       uint64
	Ports    []Port
	MSIBase  int // first MSI's interrupt ID at the board's controller
	MSICount int
	Power    []pmgr.Domain
	Pins     []gpio.Mux
	// Bringup is set when GoBoot handed over a t6000 controller. Nil means
	// the loader (m1n1) already programmed it.
	Bringup *T6000
}

// SMC is the slice of the SMC the ports' power switches need.
type SMC interface {
	WriteU32(ctx context.Context, key string, v uint32) error
}

// SMCDevice is the device the SMC publishes as (the board's name for it).
var SMCDevice = "smc"

const smcGPIOOutput = 1 << 24 // gpio-macsmc's CMD_OUTPUT

// Driver returns the root-complex driver; regs maps register windows.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		switch c := d.Config.(type) {
		case Config:
			return run(ctx, d, regs, c)
		case error:
			return c
		}
		return errors.New("pcie: no configuration from the board")
	}}
}

// Service is the root complex's lsdev view.
type Service struct {
	mu    sync.Mutex
	ports []string
	fns   []string
	darts []mmio.Regs
}

func (s *Service) Devices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append(append([]string{}, s.ports...), s.fns...)
	for _, r := range s.darts {
		if f := dart.Fault(r); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

func run(ctx context.Context, d *dev.Device, regs func(uint64) mmio.Regs, c Config) error {
	if d.DMA == nil {
		return errors.New("pcie: the board has no DMA region")
	}
	d.Logf("powering %d domains", len(c.Power))
	for _, p := range c.Power {
		if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
			return fmt.Errorf("pcie: power domain %s: %w", p.Name, err)
		}
	}
	d.Logf("power on")
	for _, m := range c.Pins {
		gpio.Block{R: regs(m.Block)}.Mux(m.Pin.Pin, m.Func)
	}
	// Controller init before any port read. An unclocked port register
	// read does not return, so a missing handoff has to fail here, in
	// the log, rather than inside setup.
	var skip map[int]error
	if c.Bringup != nil {
		var err error
		skip, err = bringupT6000(ctx, d, regs, c)
		if err != nil {
			return err
		}
	} else {
		d.Logf("no t6000 handoff; the loader is assumed to have initialized the controller")
	}
	var smc SMC
	for _, p := range c.Ports {
		if p.PowerKey != "" {
			v, err := d.Lookup(ctx, SMCDevice)
			if err != nil {
				return fmt.Errorf("pcie: %s needs the SMC for power: %w", p.Name, err)
			}
			if smc, _ = v.(SMC); smc == nil {
				return fmt.Errorf("pcie: %q is not an SMC (%T)", SMCDevice, v)
			}
			break
		}
	}

	svc := &Service{}
	ports := map[int]*portState{}
	for _, p := range c.Ports {
		if err := skip[p.Index]; err != nil {
			svc.ports = append(svc.ports, fmt.Sprintf("%s (port %d): bring-up: %s", p.Name, p.Index, err))
			continue
		}
		d.Logf("%s: reading link status", p.Name)
		ps := &portState{Port: p, r: regs(p.Base), phy: regs(p.PHY)}
		for _, pin := range p.Resets {
			ps.resets = append(ps.resets, resetPin{b: gpio.Block{R: regs(pin.Block)}, pin: pin.Pin, activeLow: pin.Flags&1 != 0})
		}
		info, err := ps.setup(ctx, smc, c.MSICount)
		svc.ports = append(svc.ports, fmt.Sprintf("%s (port %d): %s", p.Name, p.Index, info))
		if err != nil {
			continue // its devices won't show up; the others still can
		}
		ports[p.Index] = ps
	}

	if len(ports) == 0 { // nothing to scan: report why and stay up for lsdev
		d.Ready(svc)
		<-ctx.Done()
		return nil
	}

	// One set of DART tables for the whole DMA region, shared by every
	// port's DART (each port has its own DART and stream).
	base, size := d.DMA.Region()
	tables, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), IOVABase)
	if err != nil {
		return err
	}
	defer tables.Free()
	for _, ps := range ports {
		r := regs(ps.DART)
		if err := dart.Attach(r, ps.SID, tables); err != nil {
			svc.ports = append(svc.ports, fmt.Sprintf("%s: DART %#x: %v", ps.Name, ps.DART, err))
			continue
		}
		svc.darts = append(svc.darts, r)
	}

	fns, err := pci.Scan(regs(c.Host.ECAM), c.Host.Windows)
	if err != nil {
		return err
	}
	// Map every function's requester ID to its port's stream ID before it
	// can do DMA.
	for _, f := range fns {
		rp := pci.RootPort(fns, f)
		if rp == nil || rp == f {
			continue
		}
		ps := ports[rp.Dev]
		if ps == nil {
			continue
		}
		if err := ps.mapRID(f.RID()); err != nil {
			svc.ports = append(svc.ports, fmt.Sprintf("%s: %v", f.Name, err))
		}
	}
	var msi pci.MSI
	if c.MSICount > 0 {
		msi = newMSI(c.MSIBase, c.MSICount)
	}
	svc.fns = pci.Publish(d, fns, d.DMA.Translated(IOVABase), msi)
	d.Ready(svc)
	<-ctx.Done()
	return nil
}

// resetPin is a PERST# line. assert drives it to its active level
// (GPIO_ACTIVE_LOW, flag bit 0, in the device tree: low).
type resetPin struct {
	b         gpio.Block
	pin       int
	activeLow bool
}

func (r resetPin) set(asserted bool) { r.b.Set(r.pin, asserted != r.activeLow) }

// portState is one port being brought up.
type portState struct {
	Port
	r, phy  mmio.Regs
	resets  []resetPin
	sidUsed []bool // RID2SID slots in use
}

func setBits(r mmio.Regs, off uint64, v uint32) { r.Write32(off, r.Read32(off)|v) }
func clearBits(r mmio.Regs, off uint64, v uint32) {
	r.Write32(off, r.Read32(off)&^v)
}

// poll waits until cond holds, checking every 100 µs (like Linux's
// readl_poll_timeout), or ctx ends.
func poll(ctx context.Context, timeout time.Duration, cond func() bool) error {
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			return errors.New("timed out")
		}
		if err := sleep(ctx, 100*time.Microsecond); err != nil {
			return err
		}
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// setup brings the port up (apple_pcie_setup_port) and reports what it
// did.
func (p *portState) setup(ctx context.Context, smc SMC, msis int) (string, error) {
	var notes []string
	if p.r.Read32(PORT_LINKSTS)&PORT_LINKSTS_UP != 0 {
		notes = append(notes, "link already up (m1n1)")
	} else if err := p.setupLink(ctx, smc); err != nil {
		return "link setup: " + err.Error(), err
	}
	// Clock gating back on.
	clearBits(p.r, PORT_REFCLK, PORT_REFCLK_CGDIS)
	clearBits(p.r, PORT_APPCLK, PORT_APPCLK_CGDIS)

	// Port interrupts off (link state is polled), MSIs on.
	p.r.Write32(PORT_INTMSK, ^uint32(0))
	p.r.Write32(PORT_INTSTAT, ^uint32(0))
	p.r.Write32(PORT_LINKCMDSTS, ^uint32(0))
	p.r.Write32(PORT_MSIADDR, DoorbellAddr)
	p.r.Write32(PORT_MSIBASE, 0)
	if msis > 0 {
		p.r.Write32(PORT_MSICFG, uint32(log2(msis))<<PORT_MSICFG_L2NUM|PORT_MSICFG_EN)
	}

	// Reset the RID→SID table; count the slots that hold a value.
	n := 0
	for ; n < maxRID2SID; n++ {
		if p.rid2sid(n, 0xbad1d) != 0xbad1d {
			break
		}
		p.rid2sid(n, 0)
	}
	p.sidUsed = make([]bool, n)
	notes = append(notes, fmt.Sprintf("%d RID/SID slots", n))

	if p.r.Read32(PORT_LINKSTS)&PORT_LINKSTS_UP == 0 {
		start := time.Now()
		p.r.Write32(PORT_LTSSMCTL, PORT_LTSSMCTL_START)
		if err := poll(ctx, linkTimeout, func() bool { return p.r.Read32(PORT_LINKSTS)&PORT_LINKSTS_UP != 0 }); err != nil {
			notes = append(notes, "link didn't come up")
			return strings.Join(notes, ", "), errors.New("link down")
		}
		notes = append(notes, fmt.Sprintf("link up after %v", time.Since(start).Round(time.Millisecond)))
	}
	return strings.Join(notes, ", "), nil
}

// setupLink powers the port's device and takes it out of reset
// (apple_pcie_setup_link).
func (p *portState) setupLink(ctx context.Context, smc SMC) error {
	setBits(p.r, PORT_APPCLK, PORT_APPCLK_EN)
	for _, rp := range p.resets { // assert PERST#
		rp.set(true)
	}
	if p.PowerKey != "" {
		if smc == nil {
			return errors.New("no SMC for pwren")
		}
		if err := smc.WriteU32(ctx, p.PowerKey, smcGPIOOutput|1); err != nil {
			return fmt.Errorf("pwren %s: %w", p.PowerKey, err)
		}
	}
	if err := p.setupRefclk(ctx); err != nil {
		return err
	}
	wait := 200 * time.Microsecond // Tperst-clk ≥ 100 µs
	if p.PowerKey != "" {
		wait = pwrenDelay
	}
	if err := sleep(ctx, wait); err != nil {
		return err
	}
	setBits(p.r, PORT_PERST, PORT_PERST_OFF)
	for _, rp := range p.resets { // deassert PERST#
		rp.set(false)
	}
	if err := sleep(ctx, perstDelay); err != nil {
		return err
	}
	if err := poll(ctx, readyTimeout, func() bool { return p.r.Read32(PORT_STATUS)&PORT_STATUS_READY != 0 }); err != nil {
		return fmt.Errorf("port ready: %w", err)
	}
	return nil
}

func (p *portState) setupRefclk(ctx context.Context) error {
	setBits(p.phy, PHY_LANE_CTL, PHY_LANE_CTL_CFGACC)
	setBits(p.phy, PHY_LANE_CFG, PHY_LANE_CFG_REFCLK0REQ)
	if err := poll(ctx, refclkTimeout, func() bool { return p.phy.Read32(PHY_LANE_CFG)&PHY_LANE_CFG_REFCLK0ACK != 0 }); err != nil {
		return fmt.Errorf("refclk0: %w", err)
	}
	setBits(p.phy, PHY_LANE_CFG, PHY_LANE_CFG_REFCLK1REQ)
	if err := poll(ctx, refclkTimeout, func() bool { return p.phy.Read32(PHY_LANE_CFG)&PHY_LANE_CFG_REFCLK1ACK != 0 }); err != nil {
		return fmt.Errorf("refclk1: %w", err)
	}
	clearBits(p.phy, PHY_LANE_CTL, PHY_LANE_CTL_CFGACC)
	setBits(p.phy, PHY_LANE_CFG, PHY_LANE_CFG_REFCLKEN)
	setBits(p.r, PORT_REFCLK, PORT_REFCLK_EN)
	return nil
}

// rid2sid writes slot i and reads it back (the read completes the write).
func (p *portState) rid2sid(i int, v uint32) uint32 {
	off := PORT_RID2SID + 4*uint64(i)
	p.r.Write32(off, v)
	return p.r.Read32(off)
}

// mapRID points requester ID rid at the port's stream.
func (p *portState) mapRID(rid uint16) error {
	for i, used := range p.sidUsed {
		if !used {
			p.sidUsed[i] = true
			p.rid2sid(i, PORT_RID2SID_VALID|uint32(p.SID)<<PORT_RID2SID_SID|uint32(rid))
			return nil
		}
	}
	return fmt.Errorf("pcie: port %d: no free RID/SID slot for %#x", p.Index, rid)
}

func log2(n int) int {
	l := 0
	for 1<<(l+1) <= n {
		l++
	}
	return l
}

// msiPool hands out vectors from the root complex's range. Vector v
// arrives as interrupt base+v; the device writes data v to DoorbellAddr.
type msiPool struct {
	mu   sync.Mutex
	base int
	used []bool
}

func newMSI(base, n int) *msiPool { return &msiPool{base: base, used: make([]bool, n)} }

// Alloc returns n consecutive vectors, aligned to n rounded up to a power
// of two (multi-message MSI needs that).
func (m *msiPool) Alloc(n int) (uint64, uint32, []int, error) {
	if n < 1 {
		return 0, 0, nil, errors.New("pcie: MSI count < 1")
	}
	align := 1 << log2(n)
	if align < n {
		align <<= 1
	}
	m.mu.Lock()
	defer m.mu.Unlock()
next:
	for v := 0; v+n <= len(m.used); v += align {
		for i := v; i < v+n; i++ {
			if m.used[i] {
				continue next
			}
		}
		irqs := make([]int, n)
		for i := range irqs {
			m.used[v+i] = true
			irqs[i] = m.base + v + i
		}
		return DoorbellAddr, uint32(v), irqs, nil
	}
	return 0, 0, nil, fmt.Errorf("pcie: no %d free MSI vectors", n)
}

func (m *msiPool) Free(data uint32, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := int(data); i < int(data)+n && i < len(m.used); i++ {
		m.used[i] = false
	}
}

var _ pci.MSI = (*msiPool)(nil)
