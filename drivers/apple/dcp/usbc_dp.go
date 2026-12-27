package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// CompatibleUSBCDP identifies the external DisplayPort-over-USB-C coprocessor
// (dcpext1 on t6000) that shares the three Type-C PHYs and display crossbars.
const CompatibleUSBCDP = "godeep,dcpext-dp"

// USBCDPPort describes one Type-C port's DisplayPort PHY and crossbar mux
// reachable by dcpext1.
type USBCDPPort struct {
	Name     string
	ATC      uint32
	Pipe     uint
	PHY      dwc3.DPConfig
	Crossbar uint64
	XBPower  []pmgr.Domain
}

// USBCDPConfig holds board-resolved hardware for dcpext1.
type USBCDPConfig struct {
	FDTConfig
	Index   uint32
	Ports   []USBCDPPort
	Sound   *SoundConfig
	Console BootFB
}

// IsUSBCDP reports whether n is an external DCP node for USB-C DisplayPort
// (i.e. apple,t6000-dcpext without HDMI-A connector properties).
func IsUSBCDP(n *fdt.Node) bool {
	return n.Compatible(CompatibleExt) && !IsHDMI(n)
}

// USBCDPConfigFromFDT resolves dcpext1 and all referenced Type-C dp-phys and
// display crossbars from the device tree.
func USBCDPConfigFromFDT(n *fdt.Node) (USBCDPConfig, error) {
	var c USBCDPConfig
	base, err := ConfigFromFDT(n, image.Point{})
	if err != nil {
		return c, err
	}
	c.FDTConfig = base
	c.External, c.Mode = true, image.Point{}
	if v := n.U32s("apple,dcp-index"); len(v) == 1 {
		c.Index = v[0]
	}
	phyRefs, err := n.Refs("phys", "#phy-cells")
	if err != nil {
		return c, fmt.Errorf("usbc-dp: %s phys: %w", n.Path, err)
	}
	phyNames := n.Strings("phy-names")
	muxRefs, err := n.Refs("mux-controls", "#mux-control-cells")
	if err != nil {
		return c, fmt.Errorf("usbc-dp: %s mux-controls: %w", n.Path, err)
	}
	muxNames := n.Strings("mux-control-names")
	atcIDs := n.U32s("apple,typec-dptx-phys")
	muxIdx := n.U32s("apple,typec-mux-indices")

	muxByName := map[string]*fdt.Node{}
	for i, name := range muxNames {
		if i < len(muxRefs) {
			muxByName[name] = muxRefs[i].Node
		}
	}
	for i, name := range phyNames {
		if !strings.HasPrefix(name, "typec") || i >= len(phyRefs) {
			continue
		}
		p := USBCDPPort{Name: name}
		if i < len(atcIDs) {
			p.ATC = atcIDs[i]
		} else {
			p.ATC = uint32(i)
		}
		if i < len(muxIdx) {
			p.Pipe = uint(muxIdx[i])
		}
		if p.Pipe > 8 {
			return c, fmt.Errorf("usbc-dp: %s crossbar pipe %d out of range", name, p.Pipe)
		}
		if p.PHY, err = dwc3.DPConfigFromFDT(phyRefs[i].Node); err != nil {
			return c, fmt.Errorf("usbc-dp: %s: %w", name, err)
		}
		xb := muxByName[name]
		if xb == nil || len(xb.Reg()) == 0 {
			return c, fmt.Errorf("usbc-dp: %s has no crossbar mux", name)
		}
		p.Crossbar = xb.Reg()[0].Base
		if p.XBPower, err = pmgr.FromFDT(xb); err != nil {
			return c, fmt.Errorf("usbc-dp: %s crossbar pmgr: %w", name, err)
		}
		c.Ports = append(c.Ports, p)
	}
	if len(c.Ports) == 0 {
		return c, fmt.Errorf("usbc-dp: %s has no typec ports", n.Path)
	}
	if c.Sound, err = soundFromFDT(n); err != nil {
		return c, err
	}
	return c, nil
}

// PortByATC returns the Type-C DP port matching ATC index.
func (c USBCDPConfig) PortByATC(atc uint32) (USBCDPPort, bool) {
	for _, p := range c.Ports {
		if p.ATC == atc {
			return p, true
		}
	}
	return USBCDPPort{}, false
}

// USBCDP manages dcpext1 lazily: it registers ready at boot without powering
// the coprocessor, bringing it up only when dwc3 calls Attach for a DP Alt-Mode
// cable.
type USBCDP struct {
	cfg  USBCDPConfig
	dev  *dev.Device
	regs func(uint64) mmio.Regs64

	mu      sync.Mutex
	state   string
	active  bool
	atc     uint32
	lanes   int
	flipped bool
	mode    iomfb.Mode
	err     error
	disp    *display
	port    *dptxPort
	eps     []*epicEndpoint
	svc     epicService
	release func()
}

// USBCDPDriver returns the lazy driver for apple,t6000-dcpext on Type-C ports.
func USBCDPDriver(regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: CompatibleUSBCDP, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(USBCDPConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("usbc-dp: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("usbc-dp: no DMA allocator")
		}
		u := &USBCDP{cfg: c, dev: d, regs: regs, state: "idle (waiting for a USB-C DP cable)"}
		d.Ready(u)
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		u.mu.Lock()
		atc, active := u.atc, u.active
		u.mu.Unlock()
		if active {
			_ = u.Detach(sctx, atc)
		}
		return nil
	}}
}

// Attach powers crossbar, PHY, and dcpext1 for the given Type-C ATC port and
// begins DisplayPort link training.
func (u *USBCDP) Attach(ctx context.Context, atc uint32, lanes int, flipped bool) error {
	portCfg, ok := u.cfg.PortByATC(atc)
	if !ok {
		return fmt.Errorf("usbc-dp: unknown ATC port %d", atc)
	}
	u.mu.Lock()
	if u.active {
		cur := u.atc
		u.mu.Unlock()
		if cur == atc {
			return nil
		}
		return fmt.Errorf("usbc-dp: already driving Type-C port %d", cur)
	}
	u.active, u.atc, u.lanes, u.flipped = true, atc, lanes, flipped
	u.state, u.err = fmt.Sprintf("bringing up %s (%d lanes)", portCfg.Name, lanes), nil
	u.mu.Unlock()

	cleanup := func(err error) error {
		u.mu.Lock()
		u.active, u.err = false, err
		u.state = fmt.Sprintf("idle (%s failed: %v)", portCfg.Name, err)
		u.mu.Unlock()
		return err
	}

	for _, p := range append(append([]pmgr.Domain(nil), portCfg.PHY.Power...), portCfg.XBPower...) {
		if _, err := pmgr.On(ctx, u.regs(p.Addr)); err != nil {
			return cleanup(fmt.Errorf("usbc-dp: power domain %s: %w", p.Name, err))
		}
	}
	phy := dwc3.NewDPPHY(portCfg.PHY, func(b uint64) mmio.Regs { return u.regs(b) })
	crossbarSelect(u.regs(portCfg.Crossbar), portCfg.Pipe)
	if err := phy.On(); err != nil {
		return cleanup(fmt.Errorf("usbc-dp: %w", err))
	}
	disp, release, err := boot(ctx, u.dev, u.cfg.FDTConfig, u.regs, "dcpext1")
	if err != nil {
		return cleanup(err)
	}
	dp := newDPTXPort(disp.logf, phy.SetRate)
	var eps []*epicEndpoint
	for _, id := range []uint8{EPSystem, EPDPAVServ, EPDisp0, EPAV, EPDPTX} {
		var answer func(epicService, uint16, uint32, []byte) []byte
		if id == EPDPTX {
			answer = func(s epicService, group uint16, call uint32, req []byte) []byte {
				return dp.answer(group, call, req)
			}
		}
		e, err := startEPIC(ctx, u.dev.Proc, disp.rk, disp.alloc, id, disp.logf, answer)
		if err != nil {
			release()
			return cleanup(fmt.Errorf("usbc-dp: %w", err))
		}
		eps = append(eps, e)
	}
	sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	svc, err := eps[len(eps)-1].Service(sctx, dptxClass, 0)
	cancel()
	if err != nil {
		release()
		return cleanup(fmt.Errorf("usbc-dp: %w", err))
	}
	if err := disp.Up(ctx); err != nil {
		release()
		return cleanup(fmt.Errorf("usbc-dp: %w", err))
	}
	if err := disp.conn.Do(ctx, func(context.Context) error { return disp.attachDisplayDART(u.cfg.Console.region()...) }); err != nil {
		release()
		return cleanup(fmt.Errorf("usbc-dp: %w", err))
	}
	if err := dptxConnect(ctx, eps[len(eps)-1], svc, atc, 0); err != nil {
		release()
		return cleanup(fmt.Errorf("usbc-dp: connect: %w", err))
	}
	var activeMode iomfb.Mode
	state := fmt.Sprintf("connected on %s (%d lanes, flipped=%v)", portCfg.Name, lanes, flipped)
	actx, acancel := context.WithTimeout(ctx, 5*time.Second)
	if werr := disp.waitDisplay(actx); werr != nil {
		disp.logf("usbc-dp: %s display not reported yet: %v (%s)", portCfg.Name, werr, dp)
	} else {
		disp.modesetting(true)
		if perr := disp.powerOn(actx); perr != nil {
			disp.logf("usbc-dp: %s power on: %v", portCfg.Name, perr)
		} else if m, merr := disp.SetMode(actx, 0); merr != nil {
			disp.logf("usbc-dp: %s set mode 0: %v", portCfg.Name, merr)
		} else {
			activeMode = m
			state = fmt.Sprintf("showing %s on %s (%d lanes, flipped=%v)", m, portCfg.Name, lanes, flipped)
		}
		disp.modesetting(false)
	}
	acancel()
	u.mu.Lock()
	u.disp, u.port, u.eps, u.svc, u.release, u.mode = disp, dp, eps, svc, release, activeMode
	u.state = state
	u.mu.Unlock()
	return nil
}

// Detach releases the active DisplayPort display and shuts down dcpext1.
func (u *USBCDP) Detach(ctx context.Context, atc uint32) error {
	u.mu.Lock()
	if !u.active || u.atc != atc {
		u.mu.Unlock()
		return nil
	}
	disp, eps, svc, release := u.disp, u.eps, u.svc, u.release
	u.disp, u.port, u.eps, u.svc, u.release = nil, nil, nil, epicService{}, nil
	u.active, u.mode = false, iomfb.Mode{}
	u.state = "idle (waiting for a USB-C DP cable)"
	u.mu.Unlock()
	var err error
	if len(eps) > 0 && disp != nil {
		_, err = eps[len(eps)-1].Call(ctx, svc, 0, 7, nil, 16)
		sctx, cancel := context.WithTimeout(ctx, time.Second)
		if serr := disp.rk.Shutdown(sctx); serr == nil {
			asc.StopCPU(u.regs(u.cfg.CPU))
			if release != nil {
				release()
			}
		}
		cancel()
	}
	return err
}

// Devices reports dcpext1 state for lsdev.
func (u *USBCDP) Devices() []string {
	u.mu.Lock()
	out := []string{fmt.Sprintf("USB-C DP (dcpext%d): %s (%d ports wired)", u.cfg.Index, u.state, len(u.cfg.Ports))}
	if u.err != nil {
		out = append(out, "  error: "+u.err.Error())
	}
	disp := u.disp
	u.mu.Unlock()
	if disp != nil {
		out = append(out, disp.lines()...)
		if f := dart.Fault(disp.dcpDART); f != "" {
			out = append(out, "  DART fault: "+f)
		}
	}
	return out
}
