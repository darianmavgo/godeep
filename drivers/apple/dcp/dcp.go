// Package dcp drives the Apple Silicon Display Coprocessor (DCP).
//
// DCP runs Apple's RTKit firmware behind a DART. What the driver does so
// far: power it, put its DART on godeep's tables (keeping the firmware's
// own regions and the boot framebuffer mapped), boot RTKit with the shared
// buffers the firmware asks for, and print the firmware's syslog. The boot
// framebuffer stays the display.
//
// Not written yet: the display protocol. Linux (Asahi drivers/gpu/drm/apple)
// drives it on endpoint 0x37 (IOMFB): a SET_SHMEM message with a shared
// buffer, then calls and callbacks named by 4-character tags in that
// buffer, with acks on the mailbox; the system endpoint 0x20 (AFK/EPIC) is
// set up first. Linux's traffic on this Mac is in
// testdata/linuxref/20261202-215842-boot/rtkit/dcp.boot.trace.
package dcp

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

const (
	// Compatible is the FDT compatible string for M1 Pro/Max DCP.
	Compatible = "apple,t6000-dcp"

	// Endpoints the DCP firmware on this Mac advertises (Linux's trace).
	EPSystem = 0x20 // AFK/EPIC system services
	EPIOMFB  = 0x37 // the display protocol (Linux's IOMFB endpoint)
)

// Status is what dcp0 offers once RTKit is up: diagnostics for lsdev.
type Status struct {
	rk   *rtkit.RTKit
	dart mmio.Regs
	disp *display
	// pending: IOMFB is coming up at boot, so dcp0 will be a display soon
	// (gpu.Pending).
	pending atomic.Bool
}

// DisplayPending says IOMFB is still starting (gpu.Pending).
func (s *Status) DisplayPending() bool { return s.pending.Load() }

// Display is dcp0's service once IOMFB is up: the Status (lsdev, the
// shell's dcp command) and the panel as a gpu.Display with its notch
// (gpu.Notch) and swap-complete times (gpu.Vsync).
type Display struct {
	*Status
	*screen
}

// Devices adds the display's line to the Status's.
func (d *Display) Devices() []string { return append(d.Status.Devices(), d.screen.status()) }

// Devices reports the firmware's state for lsdev.
func (s *Status) Devices() []string {
	in := s.rk.Info()
	eps := make([]string, len(in.Endpoints))
	for i, e := range in.Endpoints {
		eps[i] = fmt.Sprintf("%#x", e)
	}
	out := []string{
		fmt.Sprintf("Apple DCP: RTKit v%d, IOP %#x, AP %#x, endpoints %s", in.Version, in.IOP, in.AP, strings.Join(eps, " ")),
	}
	if s.disp != nil {
		c := s.disp.cfg
		out = append(out, fmt.Sprintf("firmware %s (compat %s), notch %d rows, panel %dx%d mm", c.Firmware, c.Compat, c.NotchHeight, c.Panel.WidthMM, c.Panel.HeightMM))
		out = append(out, s.disp.lines()...)
	}
	if s.dart != nil {
		if f := dart.Fault(s.dart); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// The shell's dcp command drives these (apps/sh/dcpcmd.go).

// IOMFBUp brings the display protocol up (once).
func (s *Status) IOMFBUp(ctx context.Context) error { return s.disp.Up(ctx) }

// IOMFBSwapBoot swaps iBoot's whole-panel framebuffer in as surface 0.
func (s *Status) IOMFBSwapBoot(ctx context.Context) (time.Duration, error) {
	return s.disp.SwapBoot(ctx, 0)
}

// IOMFBModes lists the panel's timing modes, best first.
// SetBrightness sets the panel's backlight in nits (shell dcp brightness).
func (s *Status) SetBrightness(ctx context.Context, nits int) (int, error) {
	return s.disp.SetBrightness(ctx, nits)
}

// Brightness is the panel's brightness in nits (0: unknown).
func (s *Status) Brightness() int { return s.disp.Brightness() }

// SetVRR toggles ProMotion adaptive sync (VRR) on the display.
func (s *Status) SetVRR(ctx context.Context, on bool) error { return s.disp.SetVRR(ctx, on) }

// VRR reports adaptive sync state and its Hz range.
func (s *Status) VRR() (enabled bool, lowHz, highHz float64) { return s.disp.VRR() }

// SetEDR requests an EDR headroom x1000 (1000 = SDR white).
func (s *Status) SetEDR(ctx context.Context, headroom uint32) error {
	return s.disp.SetEDR(ctx, headroom)
}

// EDRCeiling reports the panel's EDR headroom ceiling x1000 (0: SDR only).
func (s *Status) EDRCeiling() uint32 { return s.disp.EDRCeiling() }

// SetPowerState powers the internal display panel off (false) or back on (true)
// via IOMFB's set_power_state.
func (s *Status) SetPowerState(ctx context.Context, on bool) error {
	return s.disp.SetPowerState(ctx, on)
}

func (s *Status) IOMFBModes() []string {
	var out []string
	for i, m := range s.disp.Modes() {
		out = append(out, fmt.Sprintf("%d: %s", i, m))
	}
	return out
}

// IOMFBSetMode sets mode i of IOMFBModes.
func (s *Status) IOMFBSetMode(ctx context.Context, i int) (string, error) {
	m, err := s.disp.SetMode(ctx, i)
	return m.String(), err
}

// Notch paints the rows beside the notch straight into iBoot's
// framebuffer (spec: bar, off, ruler or RRGGBB).
func (s *Status) Notch(spec string) error {
	return paintNotch(s.disp.cfg.Boot, s.disp.cfg.NotchHeight, spec)
}
