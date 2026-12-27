package usb4

import (
	"errors"
	"fmt"
)

// Router (switch) configuration space, dwords (tb_regs.h).
const (
	RouterCS1 = 0x01 // header dword 1: first cap, upstream port, max port, depth, revision
	RouterCS4 = 0x04 // plug events delay, CM USB4 version, thunderbolt version
	RouterCS5 = 0x05
	RouterCS6 = 0x06

	CMUVv1 = 0x10 // ROUTER_CS_4_CMUV_V1
	CMUVv2 = 0x20

	// Switch capability IDs.
	CapTMU = 0x03
	CapVSE = 0x05

	// Vendor-specific extended capabilities.
	VSEPlugEvents     = 0x01
	VSELinkController = 0x06

	// capOffsetMax ends a capability list (cap.c VSE_CAP_OFFSET_MAX).
	capOffsetMax = 0xffff
)

// Adapter (port) configuration space.
const (
	AdpCS0        = 0x00
	AdpCS1        = 0x01
	AdpCS3        = 0x03
	AdpCS4        = 0x04
	AdpCS4Lck     = 1 << 31 // the adapter is locked (after reset)
	AdpCS4Plugged = 1 << 30 // partner detected on lane adapter
	AdpCS4NFC     = 1 << 29
	AdpCS5        = 0x05

	// Protocol adapter enable bits in adapter CS0.
	AdpPCIeCS0       = 0x00
	AdpPCIeEnable    = 1 << 31
	AdpUSB3CS0       = 0x00
	AdpUSB3Enable    = 1 << 31
	AdpUSB3Valid     = 1 << 30
	AdpDPCS0         = 0x00
	AdpDPVideoEnable = 1 << 31
	AdpDPAudioEnable = 1 << 30
	AdpDPAuxEnable   = 1 << 29

	// FirstHopID is the first non-reserved hop ID for tunneled paths (0..7 are reserved).
	FirstHopID = 8
	// MaxDepth is the maximum USB4 router topology depth (USB4 spec).
	MaxDepth = 6
)

// PathEntry is one 2-dword hop entry in SpaceHops (at dword offset hopID*2).
type PathEntry struct {
	OutPort                uint8
	NextHop                uint16
	Valid                  bool
	Priority               uint8
	Weight                 uint8
	IngressSharedBuffering bool
	EgressFlowControl      bool
	EgressSharedBuffering  bool
	Credits                uint8
}

// Encode serializes e into its two USB4 Path CS dwords.
func (e PathEntry) Encode() [2]uint32 {
	w0 := uint32(e.NextHop&0x7ff) |
		uint32(e.OutPort&0x3f)<<11 |
		uint32(e.Credits&0x7f)<<24
	if e.Valid {
		w0 |= 1 << 31
	}
	w1 := uint32(e.Weight&0x3f) | uint32(e.Priority&0x7)<<8
	if e.IngressSharedBuffering {
		w1 |= 1 << 24
	}
	if e.EgressFlowControl {
		w1 |= 1 << 25
	}
	if e.EgressSharedBuffering {
		w1 |= 1 << 26
	}
	return [2]uint32{w0, w1}
}

// DecodePathEntry decodes two USB4 Path CS dwords.
func DecodePathEntry(w0, w1 uint32) PathEntry {
	return PathEntry{
		NextHop:                uint16(w0 & 0x7ff),
		OutPort:                uint8((w0 >> 11) & 0x3f),
		Credits:                uint8((w0 >> 24) & 0x7f),
		Valid:                  w0&(1<<31) != 0,
		Weight:                 uint8(w1 & 0x3f),
		Priority:               uint8((w1 >> 8) & 0x7),
		IngressSharedBuffering: w1&(1<<24) != 0,
		EgressFlowControl:      w1&(1<<25) != 0,
		EgressSharedBuffering:  w1&(1<<26) != 0,
	}
}

// Depth returns the topology depth of route r (0 for the host router).
func (r Route) Depth() int {
	d := 0
	for v := uint64(r); v != 0; v >>= 8 {
		d++
	}
	return d
}

// Child returns the downstream router route reached through port.
func (r Route) Child(port uint8) Route {
	d := r.Depth()
	return Route(uint64(r) | uint64(port&0x3f)<<(d*8))
}

// Parent returns the upstream router route and the parent port leading to r.
func (r Route) Parent() (Route, uint8) {
	d := r.Depth()
	if d == 0 {
		return 0, 0
	}
	shift := (d - 1) * 8
	port := uint8((uint64(r) >> shift) & 0x3f)
	parent := Route(uint64(r) & ^(uint64(0xff) << shift))
	return parent, port
}

// String formats route r as a hex path string.
func (r Route) String() string {
	if r == 0 {
		return "0"
	}
	return fmt.Sprintf("%x", uint64(r))
}

// SwitchHeader is the first five dwords of a router's configuration space
// (struct tb_regs_switch_header).
type SwitchHeader struct {
	Vendor, Device  uint16
	FirstCap        uint8
	UpstreamPort    uint8
	MaxPort         uint8
	Depth           uint8
	Revision        uint8
	Route           Route
	Enabled         bool
	PlugEventsDelay uint8
	CMUV            uint8
	ThunderboltVer  uint8
	unknown4        uint8
}

// HeaderDwords is how many dwords ParseSwitchHeader wants.
const HeaderDwords = 5

// ParseSwitchHeader decodes dwords 0-4 of the switch space.
func ParseSwitchHeader(w []uint32) (SwitchHeader, error) {
	if len(w) < HeaderDwords {
		return SwitchHeader{}, fmt.Errorf("usb4: switch header needs %d dwords, have %d", HeaderDwords, len(w))
	}
	return SwitchHeader{
		Vendor: uint16(w[0]), Device: uint16(w[0] >> 16),
		FirstCap: uint8(w[1]), UpstreamPort: uint8(w[1] >> 8 & 0x3f), MaxPort: uint8(w[1] >> 14 & 0x3f),
		Depth: uint8(w[1] >> 20 & 7), Revision: uint8(w[1] >> 24),
		Route:           Route(uint64(w[3]&0x7fffffff)<<32 | uint64(w[2])),
		Enabled:         w[3]>>31 != 0,
		PlugEventsDelay: uint8(w[4]), CMUV: uint8(w[4] >> 8), unknown4: uint8(w[4] >> 16),
		ThunderboltVer: uint8(w[4] >> 24),
	}, nil
}

// USB4Version is the router's USB4 major version (0: Thunderbolt 3).
func (h SwitchHeader) USB4Version() int { return int(h.ThunderboltVer >> 5) }

// Words encodes dwords 1-4 (what tb_switch_configure writes back at
// RouterCS1).
func (h SwitchHeader) Words() [4]uint32 {
	var w [4]uint32
	w[0] = uint32(h.FirstCap) | uint32(h.UpstreamPort&0x3f)<<8 | uint32(h.MaxPort&0x3f)<<14 |
		uint32(h.Depth&7)<<20 | uint32(h.Revision)<<24
	w[1] = uint32(h.Route)
	w[2] = uint32(uint64(h.Route)>>32) & 0x7fffffff
	if h.Enabled {
		w[2] |= 1 << 31
	}
	w[3] = uint32(h.PlugEventsDelay) | uint32(h.CMUV)<<8 | uint32(h.unknown4)<<16 | uint32(h.ThunderboltVer)<<24
	return w
}

// Configure returns the header tb_switch_configure writes: enabled, the
// notification timeout at 255 ms, and for a USB4 router the connection
// manager's USB4 version.
func (h SwitchHeader) Configure() SwitchHeader {
	h.Enabled = true
	h.PlugEventsDelay = 0xff
	switch v := h.USB4Version(); {
	case v == 1:
		h.CMUV = CMUVv1
	case v >= 2:
		h.CMUV = CMUVv2
	}
	return h
}

// PortType is an adapter's type (enum tb_port_type).
type PortType uint32

const (
	PortInactive PortType = 0x000000
	PortLane     PortType = 0x000001 // "null" port: a USB4/TB lane adapter
	PortNHI      PortType = 0x000002
	PortDPIn     PortType = 0x0e0101
	PortDPOut    PortType = 0x0e0102
	PortPCIeDown PortType = 0x100101
	PortPCIeUp   PortType = 0x100102
	PortUSB3Down PortType = 0x200101
	PortUSB3Up   PortType = 0x200102
)

func (t PortType) String() string {
	switch t {
	case PortInactive:
		return "inactive"
	case PortLane:
		return "lane"
	case PortNHI:
		return "NHI"
	case PortDPIn:
		return "DP in"
	case PortDPOut:
		return "DP out"
	case PortPCIeDown:
		return "PCIe down"
	case PortPCIeUp:
		return "PCIe up"
	case PortUSB3Down:
		return "USB3 down"
	case PortUSB3Up:
		return "USB3 up"
	}
	return fmt.Sprintf("type %#06x", uint32(t))
}

// PortHeader is the first dwords of an adapter's port space.
type PortHeader struct {
	Vendor, Device uint16
	FirstCap       uint8
	Type           PortType
	ThunderboltVer uint8
	Number         uint8
	MaxInHop       uint16
	MaxOutHop      uint16
}

// PortHeaderDwords is how many dwords ParsePortHeader wants.
const PortHeaderDwords = 6

// ParsePortHeader decodes dwords 0-5 of a port space (struct
// tb_regs_port_header).
func ParsePortHeader(w []uint32) (PortHeader, error) {
	if len(w) < PortHeaderDwords {
		return PortHeader{}, fmt.Errorf("usb4: port header needs %d dwords, have %d", PortHeaderDwords, len(w))
	}
	return PortHeader{
		Vendor: uint16(w[0]), Device: uint16(w[0] >> 16), FirstCap: uint8(w[1]),
		Type: PortType(w[2] & 0xffffff), ThunderboltVer: uint8(w[2] >> 24),
		Number:   uint8(w[3] >> 20 & 0x3f),
		MaxInHop: uint16(w[5] & 0x7ff), MaxOutHop: uint16(w[5] >> 11 & 0x7ff),
	}, nil
}

// Cap is one entry of a router's capability list.
type Cap struct {
	ID   uint8 // CapTMU, CapVSE, ...
	VSEC uint8 // for CapVSE: the vendor-specific ID
	Next uint16
}

// ParseCap decodes the capability whose first two dwords are w0 and w1
// (w1 matters only for a long VSE capability): tb_switch_next_cap.
func ParseCap(w0, w1 uint32) (Cap, error) {
	c := Cap{ID: uint8(w0 >> 8), VSEC: uint8(w0 >> 16)}
	switch c.ID {
	case CapTMU:
		c.Next = uint16(w0 & 0xff)
	case CapVSE:
		if w0>>24 == 0 { // length 0: long capability
			c.Next = uint16(w1)
		} else {
			c.Next = uint16(w0 & 0xff)
		}
	default:
		return c, fmt.Errorf("usb4: unknown capability %#x", c.ID)
	}
	if c.Next >= capOffsetMax {
		c.Next = 0
	}
	return c, nil
}

// ErrNoCap is returned by FindVSE when the list has no such capability.
var ErrNoCap = errors.New("usb4: no such capability")

// FindVSE walks a router's capability list from first (the header's
// FirstCap) with read (two dwords at a switch-space offset) and returns
// the offset of the vendor-specific capability vsec
// (tb_switch_find_vse_cap).
func FindVSE(first uint8, vsec uint8, read func(off uint16) (w0, w1 uint32, err error)) (uint16, error) {
	off := uint16(first)
	for n := 0; off != 0 && n < 64; n++ {
		w0, w1, err := read(off)
		if err != nil {
			return 0, err
		}
		c, err := ParseCap(w0, w1)
		if err != nil {
			return 0, err
		}
		if c.ID == CapVSE && c.VSEC == vsec {
			return off, nil
		}
		off = c.Next
	}
	return 0, ErrNoCap
}
