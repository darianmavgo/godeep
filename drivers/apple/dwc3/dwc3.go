// Package dwc3 runs the M1 Pro's USB-C ports in USB 2 host mode: Apple's
// glue around a Synopsys DWC3 core, after m1n1's usb.c and Linux's
// dwc3-apple.c and phy-apple-atc.c (only their USB 2 parts).
//
// Per port: a CD321x USB-C port controller on I2C (polled here for plug
// state), the Type-C PHY's USB 2 half and its "pipehandler" (the PIPE mux,
// left on its dummy backend: no SuperSpeed), the DWC3 core whose xHCI
// registers start at offset 0, and two DARTs in front of it.
//
// The eUSB2 repeater between the port and the PHY is reset by the port
// controller on every cable change, and the PHY then has to be reset too:
// so for every cable, the driver brings the PHY and the core up, runs a
// fresh xHCI instance (drivers/usb/xhci) until the cable goes, and takes
// everything down again. What a cable brings (keyboard, disk, Ethernet
// adapter) keeps its device name across replugs (xhci.Names).
package dwc3

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"godeep/drivers/usb4"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/i2c"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/usb/xhci"
	"godeep/kernel/dev"
	"godeep/kernel/input"
	"godeep/kernel/mmio"
)

// Compatible is the controller in the M1 Pro's device tree.
const Compatible = "apple,t6000-dwc3"

// DWC3 global registers (from the core's base) and Apple's.
const (
	GCTL         = 0xc110
	GSNPSID      = 0xc120
	GUSB2PHYCFG  = 0xc200
	GUSB3PIPECTL = 0xc2c0

	GCTL_PRTCAPDIR_MASK = 3 << 12
	GCTL_PRTCAP_HOST    = 1 << 12
	GCTL_CORESOFTRESET  = 1 << 11
	GCTL_SCALEDOWN_MASK = 3 << 4
	GCTL_DISSCRAMBLE    = 1 << 3
	USB2PHY_SUSPHY      = 1 << 6
	USB3PIPE_SUSPHY     = 1 << 17
	PHYSOFTRST          = 1 << 31
	snpsidMask          = 0xffff0000
	snpsidDWC3          = 0x33310000

	CIO_LFPS_OFFSET   = 0xcd38
	CIO_BW_NGT_OFFSET = 0xcd3c
	CIO_LINK_TIMER    = 0xcd40
)

// USB 2 PHY registers (the Type-C PHY's "usb2phy" window).
const (
	USB2PHY_USBCTL   = 0x00
	USB2PHY_CTL      = 0x04
	USB2PHY_SIG      = 0x08
	USB2PHY_MISCTUNE = 0x1c

	USBCTL_RUN       = 2
	USBCTL_ISOLATION = 4
	CTL_RESET        = 1 << 0
	CTL_PORT_RESET   = 1 << 1
	CTL_APB_RESET_N  = 1 << 2
	CTL_SIDDQ        = 1 << 3
	SIG_VBUS_FORCE   = 0xf // VBUSDET and VBUSVLDEXT forced valid
	SIG_HOST         = 7 << 12
	MISCTUNE_GATES   = 3 << 29 // APB and reference clock gates off
)

// Pipehandler registers.
const (
	PIPE_MUX_CTRL      = 0x0c
	PIPE_AON_GEN       = 0x1c
	PIPE_NONSEL_OVR    = 0x20
	PIPE_MUX_DUMMY     = 0x22 // clock and data from the dummy PHY: USB 2 only
	PIPE_DWC3_RESET_N  = 1 << 0
	PIPE_DWC3_CLAMP_EN = 1 << 4
	pipeNonselDummy    = 0x9332 // m1n1's value with the dummy PHY
)

// HPM (CD321x) STATUS register.
const (
	hpmStatus      = 0x1a
	hpmPlugPresent = 1 << 0
	hpmDataRoleDFP = 1 << 6 // we are the host
	hpmUpsideDown  = 1 << 4
	HPMPoll        = 250 * time.Millisecond
)

// IOVABase is where the board's DMA region appears to the controller.
const IOVABase = 0x1000_0000

// Stream is one DART and the stream ID the controller uses on it.
type Stream struct {
	Base   uint64
	Stream int
}

// Config is what the board resolves from the device tree.
type Config struct {
	Label       string // "USB-C Left Back"
	Core        uint64 // DWC3 registers (xHCI at +0)
	USB2PHY     uint64
	Pipehandler uint64
	DARTs       []Stream
	Power       []pmgr.Domain
	I2C         string // the port controller's bus (device name); "": none, assume a cable
	HPM         byte   // the port controller's I2C address
	HPMPath     string // the port controller's device-tree path
	// ACIO is the device name of this port's USB4/Thunderbolt host router
	// (drivers/apple/acio), "" if none: started for a USB4 or
	// Thunderbolt partner, after the PHY is in USB4 mode.
	ACIO string
	// DPExt is the device name of the external DisplayPort coprocessor
	// (drivers/apple/dcp's "dpext0"), "" if none, and ATCIndex is this port's
	// ATC PHY index (0..2).
	DPExt    string
	ATCIndex uint32
	Keys     chan<- byte
	Names *xhci.Names // shared by every port
	// USB 3: the Type-C PHY's "core" and "axi2af" windows and m1n1's
	// tunables. Without tunables the port runs USB 2 only.
	ATC, AXI2AF uint64
	Tunables    *Tunables
	// GadgetNCM selects USB CDC NCM (Windows 11 + macOS + Linux inbox) over
	// CDC ECM in device mode.
	GadgetNCM bool
}

// Driver returns the DWC3 driver; regs maps register windows.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		switch c := d.Config.(type) {
		case Config:
			return run(ctx, d, regs, c)
		case error:
			return c
		}
		return errors.New("dwc3: no configuration from the board")
	}}
}

// Service is the port's lsdev entry; it passes on what the current xHCI
// instance offers (devices, input sources, keyboard tuning).
type Service struct {
	mu     sync.Mutex
	label  string
	state  string
	hpm    string
	fault  string
	cables int
	hc     *xhci.Service
	tune   *input.Tuning
}

func (s *Service) set(f func(*Service)) { s.mu.Lock(); f(s); s.mu.Unlock() }

func (s *Service) Devices() []string {
	s.mu.Lock()
	hc := s.hc
	l := fmt.Sprintf("%s: %s", s.label, s.state)
	if s.hpm != "" {
		l += "; port controller " + s.hpm
	}
	if s.cables > 0 {
		l += fmt.Sprintf("; %d cables", s.cables)
	}
	if s.fault != "" {
		l += "; DART " + s.fault
	}
	s.mu.Unlock()
	out := []string{l}
	if hc != nil {
		out = append(out, hc.Devices()...)
	}
	return out
}

func (s *Service) InputSources() []input.Source {
	s.mu.Lock()
	hc := s.hc
	s.mu.Unlock()
	if hc == nil {
		return nil
	}
	return hc.InputSources()
}

func (s *Service) host() *xhci.Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hc
}

// Headsets, PlayHeadset and HeadsetTest are those of the controller that
// runs while a cable is in: the audio menu and the player look for them on
// every device's service.
func (s *Service) Headsets() []string {
	if hc := s.host(); hc != nil {
		return hc.Headsets()
	}
	return nil
}

func (s *Service) PlayHeadset(ctx context.Context, name string, next func() (float64, float64, bool)) error {
	if hc := s.host(); hc != nil {
		return hc.PlayHeadset(ctx, name, next)
	}
	return fmt.Errorf("usb audio: %s is not connected", name)
}

// Microphones, MicrophoneFormat and RecordHeadset are the controller's too.
func (s *Service) Microphones() []string {
	if hc := s.host(); hc != nil {
		return hc.Microphones()
	}
	return nil
}

func (s *Service) MicrophoneFormat(name string) (channels, rate int) {
	if hc := s.host(); hc != nil {
		return hc.MicrophoneFormat(name)
	}
	return 0, 0
}

func (s *Service) RecordHeadset(ctx context.Context, name string, f func([]float32) bool) error {
	if hc := s.host(); hc != nil {
		return hc.RecordHeadset(ctx, name, f)
	}
	return fmt.Errorf("usb audio: %s is not connected", name)
}

func (s *Service) HeadsetTest(ctx context.Context) (string, error) {
	if hc := s.host(); hc != nil {
		return hc.HeadsetTest(ctx)
	}
	return "", errors.New("dwc3: no cable")
}

func (s *Service) Tune(t *input.Tuning) {
	s.mu.Lock()
	s.tune = t
	hc := s.hc
	s.mu.Unlock()
	if hc != nil {
		hc.Tune(t)
	}
}

type port struct {
	core, phy, pipe mmio.Regs
}

func run(ctx context.Context, d *dev.Device, regs func(uint64) mmio.Regs, c Config) error {
	if d.DMA == nil {
		return errors.New("dwc3: the board has no DMA region")
	}
	for _, p := range c.Power {
		if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
			return fmt.Errorf("dwc3: power domain %s: %w", p.Name, err)
		}
	}
	svc := &Service{label: c.Label, state: "starting"}
	if svc.label == "" {
		svc.label = d.Name
	}

	// Map the whole DMA region for the controller, once.
	alloc := d.DMA
	var darts []mmio.Regs
	if len(c.DARTs) > 0 {
		base, size := d.DMA.Region()
		tables, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), IOVABase)
		if err != nil {
			return err
		}
		defer tables.Free()
		for _, s := range c.DARTs {
			r := regs(s.Base)
			if err := dart.Attach(r, s.Stream, tables); err != nil {
				return fmt.Errorf("dwc3: DART at %#x: %w", s.Base, err)
			}
			darts = append(darts, r)
		}
		alloc = d.DMA.Translated(IOVABase)
	}

	var bus *i2c.Bus
	if c.I2C != "" {
		v, err := d.Lookup(ctx, c.I2C)
		if err != nil {
			return fmt.Errorf("dwc3: port controller bus: %w", err)
		}
		if bus, _ = v.(*i2c.Bus); bus == nil {
			return fmt.Errorf("dwc3: %s is not an I2C bus", c.I2C)
		}
	}
	p := &port{core: regs(c.Core), phy: regs(c.USB2PHY), pipe: regs(c.Pipehandler)}
	var phy3 *atc
	if c.Tunables != nil && c.ATC != 0 && c.AXI2AF != 0 {
		phy3 = &atc{core: regs(c.ATC), axi2af: regs(c.AXI2AF), pipe: p.pipe, t: c.Tunables}
	}
	p.resetAssert()
	d.Ready(svc)
	// The gadget NIC is published the first time another computer is the
	// host, so netd doesn't pick an idle one over an Ethernet adapter.
	gadget := newGadget(d.Name)
	gadget.ncm = c.GadgetNCM
	published := false

	// plugged reports whether a cable is in with us as the host, or (device)
	// with another computer as the host; flipped says the plug is upside
	// down (the SuperSpeed lanes swap).
	flipped, device := false, false
	var status uint32 // CD321x STATUS at the last look
	plugged := func() (bool, error) {
		if bus == nil {
			return true, nil
		}
		b, err := bus.ReadReg(ctx, c.HPM, hpmStatus, 4)
		if err != nil || len(b) < 4 {
			svc.set(func(s *Service) { s.hpm = fmt.Sprintf("unreadable (%v)", err) })
			return false, err
		}
		st := binary.LittleEndian.Uint32(b)
		status = st
		desc := "no cable"
		switch {
		case st&hpmPlugPresent != 0 && st&hpmDataRoleDFP != 0:
			desc = "cable in, host"
		case st&hpmPlugPresent != 0:
			desc = "cable in, device (another computer is the host)"
		}
		flipped = st&hpmUpsideDown != 0
		device = st&hpmPlugPresent != 0 && st&hpmDataRoleDFP == 0
		svc.set(func(s *Service) { s.hpm = fmt.Sprintf("%s (status %#x)", desc, st) })
		return st&hpmPlugPresent != 0, nil
	}
	fault := func() {
		for _, r := range darts {
			if f := dart.Fault(r); f != "" {
				svc.set(func(s *Service) { s.fault = f })
			}
		}
	}

	for {
		svc.set(func(s *Service) { s.state, s.hc = "waiting for a cable", nil })
		for {
			if ok, _ := plugged(); ok {
				break
			}
			if err := sleep(ctx, HPMPoll); err != nil {
				return nil
			}
		}
		svc.set(func(s *Service) { s.state = "bringing up"; s.cables++ })
		cctx, cancel := context.WithCancel(ctx)
		d.Proc.Go(func(context.Context) { // watch the cable
			defer cancel()
			for sleep(cctx, HPMPoll) == nil {
				fault()
				if ok, err := plugged(); !ok && err == nil {
					return
				}
			}
		})
		if device {
			if !published { // one per port: usbgadget-usb@702280000
				d.Replace(dev.Node{Name: "usbgadget-" + d.Name, Compatible: GadgetCompatible, Config: gadget})
				published = true
			}
			err := p.up(cctx, false)
			if err == nil {
				label := "device: USB Ethernet (CDC ECM)"
				if gadget.ncm {
					label = "device: USB Ethernet (CDC NCM)"
				}
				svc.set(func(s *Service) { s.state, s.hc = label, nil })
				err = runGadget(cctx, p.core, alloc, gadget)
			}
			cancel()
			p.resetAssert()
			fault()
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				svc.set(func(s *Service) { s.state = "device mode failed: " + err.Error() })
				for sleep(ctx, HPMPoll) == nil {
					if ok, _ := plugged(); !ok {
						break
					}
				}
			}
			continue
		}
		mode := "host, USB 2"
		usb3 := false
		var router tbtRouter // non-nil while this port's host router runs
		var dpExt dpAltMode  // non-nil while DisplayPort Alt-Mode is attached
		tbt := usb4.ModeNone
		if bus != nil && c.ACIO != "" && phy3 != nil {
			var info uint32
			var err error
			if info, tbt, err = cableInfo(ctx, bus, c.HPM, status); err != nil {
				mode, tbt = "host, USB 2 (port controller: "+err.Error()+")", usb4.ModeNone
			}
			if tbt != usb4.ModeNone {
				if router, err = startRouter(ctx, d, c.ACIO, phy3, flipped, info); err != nil {
					mode = "host, USB 2 (" + tbt.String() + ": " + err.Error() + ")"
					tbt = usb4.ModeNone
				} else {
					mode = "host, " + tbt.String() + " via " + c.ACIO + " (devices behind it not enumerated yet)"
				}
			}
		}
		if tbt == usb4.ModeNone && bus != nil && c.DPExt != "" {
			if dsBytes, err := bus.ReadReg(ctx, c.HPM, usb4.CD321xDataStatus, 4); err == nil && len(dsBytes) >= 4 {
				ds := binary.LittleEndian.Uint32(dsBytes)
				if dpConn, _, pinAssign := usb4.DPStatus(ds); dpConn {
					lanes := 2
					if pinAssign == 1 || pinAssign == 3 { // Pin C/E: 4 DP lanes
						lanes = 4
					}
					if dp, derr := attachDPExt(ctx, d, c.DPExt, c.ATCIndex, lanes, flipped); derr != nil {
						d.Logf("DP Alt-Mode on %s: %v", c.DPExt, derr)
					} else {
						dpExt = dp
						mode = fmt.Sprintf("host, USB-C DP (%d lanes) via %s", lanes, c.DPExt)
					}
				}
			}
		}
		if tbt == usb4.ModeNone && phy3 != nil && router == nil {
			if err := phy3.powerOn(flipped); err != nil {
				mode = "host, USB 2 (" + err.Error() + ")"
				phy3.powerOff()
			} else {
				usb3 = true
			}
		}
		err := p.up(cctx, true)
		if err == nil && tbt == usb4.ModeUSB4 {
			phy3.pipeUSB4() // USB 3 tunnelled over the link
		}
		if err == nil && usb3 {
			if err3 := phy3.pipeUSB3Host(); err3 != nil {
				mode = "host, USB 2 (" + err3.Error() + ")"
				phy3.pipeDummy()
			} else {
				mode = "host, USB 3 (5 Gb/s)"
				if flipped {
					mode += ", plug flipped"
				}
			}
		}
		if err == nil {
			err = xhci.Run(cctx, d, xhci.Config{Regs: p.core, DMA: alloc, Keys: c.Keys, Names: c.Names,
				Ready: func(hc *xhci.Service) {
					svc.set(func(s *Service) {
						s.state, s.hc = mode, hc
						if s.tune != nil {
							hc.Tune(s.tune)
						}
					})
				}})
		}
		cancel()
		if dpExt != nil {
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			if derr := dpExt.Detach(sctx, c.ATCIndex); derr != nil {
				d.Logf("detaching %s: %v", c.DPExt, derr)
			}
			scancel()
		}
		if router != nil {
			// The router goes first: its blocks vanish from the bus
			// with the PHY (apple.c's ordering rule).
			// Not ctx: the router must go off even when this driver is
			// being stopped; bounded in case its driver is gone.
			sctx, scancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := router.SetCable(sctx, 0)
			scancel()
			if err != nil {
				d.Logf("stopping %s: %v", c.ACIO, err)
			}
		}
		if usb3 || tbt == usb4.ModeUSB4 {
			phy3.pipeDummy()
		}
		p.resetAssert()
		if usb3 || router != nil {
			phy3.powerOff()
		}
		fault()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			svc.set(func(s *Service) { s.state, s.hc = "failed: "+err.Error(), nil })
			sleep(ctx, time.Second) // then wait for the cable to go and come back
			for {
				if ok, _ := plugged(); !ok {
					break
				}
				if sleep(ctx, HPMPoll) != nil {
					return nil
				}
			}
		}
	}
}

// tbtRouter is the part of acio.Host the port uses.
type tbtRouter interface {
	SetCable(ctx context.Context, info uint32) error
}

// dpAltMode is the part of dcp.USBCDP the port uses for DisplayPort Alt-Mode.
type dpAltMode interface {
	Attach(ctx context.Context, atc uint32, lanes int, flipped bool) error
	Detach(ctx context.Context, atc uint32) error
}

func attachDPExt(ctx context.Context, d *dev.Device, name string, atc uint32, lanes int, flipped bool) (dpAltMode, error) {
	v, err := d.Lookup(ctx, name)
	if err != nil {
		return nil, err
	}
	dp, ok := v.(dpAltMode)
	if !ok {
		return nil, fmt.Errorf("%s is not a DisplayPort coprocessor (%T)", name, v)
	}
	if err := dp.Attach(ctx, atc, lanes, flipped); err != nil {
		return nil, err
	}
	return dp, nil
}

// cableInfo reads what the CD321x knows about a USB4 or Thunderbolt
// partner (cd321x_read_data_status) and builds the router's cable
// information. ModeNone for anything else.
func cableInfo(ctx context.Context, bus *i2c.Bus, addr byte, status uint32) (uint32, usb4.Mode, error) {
	b, err := bus.ReadReg(ctx, addr, usb4.CD321xDataStatus, 4)
	if err != nil || len(b) < 4 {
		return 0, usb4.ModeNone, fmt.Errorf("data status: %v", err)
	}
	ds := binary.LittleEndian.Uint32(b)
	var u4, vid []byte
	switch usb4.DataMode(ds) {
	case usb4.ModeUSB4:
		if u4, err = bus.ReadReg(ctx, addr, usb4.CD321xUSB4Status, usb4.USB4StatusLen); err != nil {
			return 0, usb4.ModeNone, fmt.Errorf("USB4 status: %w", err)
		}
	case usb4.ModeTBT:
		if vid, err = bus.ReadReg(ctx, addr, usb4.CD321xIntelVIDStat, usb4.IntelVIDStatusLen); err != nil {
			return 0, usb4.ModeNone, fmt.Errorf("Intel VID status: %w", err)
		}
	default:
		return 0, usb4.ModeNone, nil
	}
	return usb4.CableInfo(status, ds, u4, vid)
}

// startRouter puts the PHY in USB4 mode and then starts the host router
// (Linux: typec_mux_set, then typec_thunderbolt_switch_set). On failure
// the PHY is powered off again.
func startRouter(ctx context.Context, d *dev.Device, name string, phy *atc, flipped bool, info uint32) (tbtRouter, error) {
	v, err := d.Lookup(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w (enable acio?)", name, err)
	}
	r, ok := v.(tbtRouter)
	if !ok {
		return nil, fmt.Errorf("%s is not a USB4 host router", name)
	}
	if err := phy.powerUSB4(flipped); err != nil {
		phy.powerOff()
		return nil, err
	}
	// No timeout of our own: the router's start is bounded, and giving up
	// early would power the PHY off under a router still starting.
	if err := r.SetCable(ctx, info); err != nil {
		phy.powerOff()
		return nil, err
	}
	return r, nil
}

// newGadget makes the port's device-mode NIC, with a locally administered
// MAC derived from the port's name.
func newGadget(name string) *Gadget {
	g := &Gadget{rx: make(chan []byte, 128), tx: make(chan []byte, 64), down: make(chan struct{})}
	h := uint32(2166136261)
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(name[i])) * 16777619
	}
	g.mac = [6]byte{0x02, 0x60, 0x0d, byte(h >> 16), byte(h >> 8), byte(h)&^1 | 0}
	return g
}

// resetAssert holds the core in reset and powers the USB 2 PHY down
// (Linux's atcphy_dwc3_reset_assert).
func (p *port) resetAssert() {
	mmio.Modify(p.pipe, PIPE_AON_GEN, PIPE_DWC3_RESET_N, 0)
	mmio.Modify(p.pipe, PIPE_AON_GEN, 0, PIPE_DWC3_CLAMP_EN)
	p.pipe.Write32(PIPE_MUX_CTRL, PIPE_MUX_DUMMY)
	p.pipe.Write32(PIPE_NONSEL_OVR, pipeNonselDummy)

	mmio.Modify(p.phy, USB2PHY_USBCTL, 7, USBCTL_ISOLATION)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, 0, CTL_SIDDQ)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, 0, CTL_PORT_RESET)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, 0, CTL_RESET)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, CTL_APB_RESET_N, 0)
	udelay()
	mmio.Modify(p.phy, USB2PHY_MISCTUNE, 0, MISCTUNE_GATES)
}

// up powers the USB 2 PHY in host mode, releases the core and sets it up
// as a host (Linux: atcphy_usb2_power_on, phy_set_mode, reset deassert,
// dwc3_core_init, dwc3_apple_setup_cio, PRTCAP host, SUSPHY).
func (p *port) up(ctx context.Context, host bool) error {
	mmio.Modify(p.phy, USB2PHY_SIG, 0, SIG_VBUS_FORCE)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, CTL_SIDDQ, 0)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, CTL_RESET, 0)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, CTL_PORT_RESET, 0)
	udelay()
	mmio.Modify(p.phy, USB2PHY_CTL, 0, CTL_APB_RESET_N)
	udelay()
	mmio.Modify(p.phy, USB2PHY_MISCTUNE, MISCTUNE_GATES, 0)
	p.phy.Write32(USB2PHY_USBCTL, USBCTL_RUN)
	if host {
		mmio.Modify(p.phy, USB2PHY_SIG, 0, SIG_HOST)
	} else {
		mmio.Modify(p.phy, USB2PHY_SIG, SIG_HOST, 0)
	}

	mmio.Modify(p.pipe, PIPE_AON_GEN, PIPE_DWC3_CLAMP_EN, 0)
	mmio.Modify(p.pipe, PIPE_AON_GEN, 0, PIPE_DWC3_RESET_N)

	r := p.core
	if id := r.Read32(GSNPSID); id&snpsidMask != snpsidDWC3 {
		return fmt.Errorf("dwc3: no DWC3 core (GSNPSID %#x)", id)
	}
	// Soft reset of the core and its PHY interfaces (m1n1's sequence).
	mmio.Modify(r, GCTL, 0, GCTL_CORESOFTRESET)
	mmio.Modify(r, GUSB3PIPECTL, 0, PHYSOFTRST)
	mmio.Modify(r, GUSB2PHYCFG, 0, PHYSOFTRST)
	if err := sleep(ctx, 20*time.Millisecond); err != nil {
		return err
	}
	mmio.Modify(r, GUSB3PIPECTL, PHYSOFTRST, 0)
	mmio.Modify(r, GUSB2PHYCFG, PHYSOFTRST, 0)
	if err := sleep(ctx, 20*time.Millisecond); err != nil {
		return err
	}
	mmio.Modify(r, GCTL, GCTL_CORESOFTRESET, 0)
	if err := sleep(ctx, 20*time.Millisecond); err != nil {
		return err
	}
	prtcap := uint32(GCTL_PRTCAP_HOST)
	if !host {
		prtcap = GCTL_DEVICE
	}
	mmio.Modify(r, GCTL, GCTL_SCALEDOWN_MASK|GCTL_DISSCRAMBLE|GCTL_PRTCAPDIR_MASK, prtcap)

	r.Write32(CIO_LFPS_OFFSET, 0xf800f80)
	r.Write32(CIO_BW_NGT_OFFSET, 0xfc00fc0)
	mmio.Modify(r, CIO_LINK_TIMER, 0xffffff, 0x14<<16|0xa<<8|0x10)

	if host {
		mmio.Modify(r, GUSB2PHYCFG, 0, USB2PHY_SUSPHY)
		mmio.Modify(r, GUSB3PIPECTL, 0, USB3PIPE_SUSPHY)
	} else {
		// m1n1 keeps SUSPHY clear in device mode so the PHY stays awake for
		// interrupt/bulk transfers.
		mmio.Modify(r, GUSB2PHYCFG, USB2PHY_SUSPHY, 0)
		mmio.Modify(r, GUSB3PIPECTL, USB3PIPE_SUSPHY, 0)
	}
	return nil
}

func udelay() { time.Sleep(20 * time.Microsecond) }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Summary is a one-line description of a Config, for boot info.
func (c Config) Summary() string {
	var darts []string
	for _, s := range c.DARTs {
		darts = append(darts, fmt.Sprintf("%#x/%d", s.Base, s.Stream))
	}
	return fmt.Sprintf("%s: core %#x, usb2phy %#x, pipe %#x, DARTs %s, HPM %s@%#x",
		c.Label, c.Core, c.USB2PHY, c.Pipehandler, strings.Join(darts, " "), c.I2C, c.HPM)
}
