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
	"fmt"
	"strings"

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
}

// Devices reports the firmware's state for lsdev.
func (s *Status) Devices() []string {
	in := s.rk.Info()
	eps := make([]string, len(in.Endpoints))
	for i, e := range in.Endpoints {
		eps[i] = fmt.Sprintf("%#x", e)
	}
	out := []string{
		fmt.Sprintf("Apple DCP: RTKit v%d, IOP %#x, AP %#x, endpoints %s", in.Version, in.IOP, in.AP, strings.Join(eps, " ")),
		"display protocol (IOMFB, endpoint 0x37) not written yet: the boot framebuffer is the display",
	}
	if s.dart != nil {
		if f := dart.Fault(s.dart); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}
