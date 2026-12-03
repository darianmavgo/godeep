// Package usb4 is the USB4/Thunderbolt protocol a host router speaks, apart
// from any controller: control-channel packets (configuration reads and
// writes, errors, hot-plug events), router and adapter registers, the
// host's DROM, the cable information the Type-C port controller reports,
// and NHI ring descriptors. After Linux's drivers/thunderbolt (ctl.c,
// tb_msgs.h, tb_regs.h, cap.c, eeprom.c, nhi_regs.h). Pure logic: the
// controller drivers (drivers/apple/acio) move the bytes.
package usb4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
)

// PacketType is a control packet's type; the NHI carries it in the frame's
// SOF and EOF fields, not in the packet.
type PacketType uint8

const (
	PktRead        PacketType = 1
	PktWrite       PacketType = 2
	PktError       PacketType = 3
	PktNotifyAck   PacketType = 4
	PktEvent       PacketType = 5
	PktXDomainReq  PacketType = 6
	PktXDomainResp PacketType = 7
	PktOverride    PacketType = 8
	PktReset       PacketType = 9
)

// Space is a configuration space.
type Space uint8

const (
	SpaceHops     Space = 0
	SpacePort     Space = 1
	SpaceSwitch   Space = 2
	SpaceCounters Space = 3
)

// ErrorCode is a TB_CFG_PKG_ERROR's error field.
type ErrorCode uint8

const (
	ErrPortNotConnected ErrorCode = 0
	ErrLinkError        ErrorCode = 1
	ErrInvalidSpace     ErrorCode = 2
	ErrNoSuchPort       ErrorCode = 4
	ErrAckPlugEvent     ErrorCode = 7 // sent as the reply to a hot-plug event
	ErrLoop             ErrorCode = 8
	ErrHEC              ErrorCode = 12
	ErrFlowControl      ErrorCode = 13
	ErrLock             ErrorCode = 15
	ErrDPBandwidth      ErrorCode = 32
	ErrRouterOpDone     ErrorCode = 33
	ErrPortOpDone       ErrorCode = 34
	ErrPCIeWake         ErrorCode = 35
	ErrDPConnChange     ErrorCode = 36
	ErrDPTXDiscovery    ErrorCode = 37
	ErrLinkRecovery     ErrorCode = 38
	ErrAsymLink         ErrorCode = 39
)

// Async reports whether the error is a notification (to be acknowledged
// with a NotifyAck) rather than the answer to a request: Linux's
// tb_async_error.
func (e ErrorCode) Async() bool {
	switch e {
	case ErrLinkError, ErrHEC, ErrFlowControl, ErrDPBandwidth, ErrRouterOpDone, ErrPortOpDone,
		ErrPCIeWake, ErrDPConnChange, ErrDPTXDiscovery, ErrLinkRecovery, ErrAsymLink:
		return true
	}
	return false
}

func (e ErrorCode) String() string {
	switch e {
	case ErrPortNotConnected:
		return "port not connected"
	case ErrLinkError:
		return "link error"
	case ErrInvalidSpace:
		return "invalid config space or offset"
	case ErrNoSuchPort:
		return "no such port"
	case ErrLoop:
		return "route contains a loop"
	case ErrLock:
		return "downstream port is locked"
	}
	return fmt.Sprintf("error %d", uint8(e))
}

// Hot plug/unplug codes in an error packet's pg field.
const (
	pgHotPlug   = 2
	pgHotUnplug = 3
)

// MaxFrame is the largest NHI frame (TB_FRAME_SIZE): packet plus CRC.
const MaxFrame = 256

// MaxRouteHi: a route's upper 32 bits have 22 bits in the header.
const routeHiMask = 1<<22 - 1

// Route is a router's route string: the downstream port at each hop, one
// byte per hop from the host router (route 0).
type Route uint64

// Address is a read or write packet's address dword.
type Address struct {
	Offset uint16 // dwords, 13 bits
	Length uint8  // dwords, 6 bits
	Port   uint8  // 6 bits; in a reply, the responder's upstream port
	Space  Space
	Seq    uint8 // 2 bits
}

func (a Address) word() uint32 {
	return uint32(a.Offset)&0x1fff | uint32(a.Length)&0x3f<<13 | uint32(a.Port)&0x3f<<19 |
		uint32(a.Space)&3<<25 | uint32(a.Seq)&3<<27
}

func parseAddress(w uint32) (Address, error) {
	if w>>29 != 0 {
		return Address{}, fmt.Errorf("usb4: address %#x: reserved bits set", w)
	}
	return Address{Offset: uint16(w & 0x1fff), Length: uint8(w >> 13 & 0x3f), Port: uint8(w >> 19 & 0x3f),
		Space: Space(w >> 25 & 3), Seq: uint8(w >> 27 & 3)}, nil
}

func header(r Route) [2]uint32 { return [2]uint32{uint32(r>>32) & routeHiMask, uint32(r)} }

// ReadRequest is a configuration read of a.Length dwords.
func ReadRequest(r Route, a Address) ([]uint32, error) {
	if err := checkAddr(r, a); err != nil {
		return nil, err
	}
	h := header(r)
	return []uint32{h[0], h[1], a.word()}, nil
}

// WriteRequest writes data at a (a.Length is set from data).
func WriteRequest(r Route, a Address, data []uint32) ([]uint32, error) {
	a.Length = uint8(len(data))
	if len(data) == 0 || len(data) > 60 { // 12 + 4*60 + 4 CRC ≤ MaxFrame
		return nil, fmt.Errorf("usb4: write of %d dwords", len(data))
	}
	if err := checkAddr(r, a); err != nil {
		return nil, err
	}
	h := header(r)
	return append([]uint32{h[0], h[1], a.word()}, data...), nil
}

func checkAddr(r Route, a Address) error {
	if uint64(r)>>32 > routeHiMask {
		return fmt.Errorf("usb4: route %#x too long", uint64(r))
	}
	if a.Offset > 0x1fff || a.Length == 0 || a.Length > 60 || a.Port > 0x3f || a.Space > 3 || a.Seq > 3 {
		return fmt.Errorf("usb4: bad address %+v", a)
	}
	return nil
}

// AckPlug acknowledges a hot plug or unplug event from router r's port.
func AckPlug(r Route, port uint8, unplug bool) []uint32 {
	pg := uint32(pgHotPlug)
	if unplug {
		pg = pgHotUnplug
	}
	h := header(r)
	return []uint32{h[0], h[1], uint32(ErrAckPlugEvent) | uint32(port)&0x3f<<8 | pg<<30}
}

// NotifyAck acknowledges an asynchronous error notification from r.
func NotifyAck(r Route) []uint32 {
	h := header(r)
	return []uint32{h[0], h[1]}
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// Frame turns a packet's dwords into the bytes the NHI sends: each dword
// big-endian, then the CRC32C of those bytes, big-endian (Linux's
// tb_ctl_tx). The frame's SOF and EOF are the packet type.
func Frame(words []uint32) ([]byte, error) {
	if 4*len(words)+4 > MaxFrame {
		return nil, fmt.Errorf("usb4: packet of %d dwords is too large", len(words))
	}
	b := make([]byte, 4*len(words)+4)
	for i, w := range words {
		binary.BigEndian.PutUint32(b[4*i:], w)
	}
	binary.BigEndian.PutUint32(b[4*len(words):], crc32.Checksum(b[:4*len(words)], castagnoli))
	return b, nil
}

// ErrCRC is a received frame whose checksum doesn't match.
var ErrCRC = errors.New("usb4: checksum mismatch")

// Unframe checks a received frame's CRC and returns its dwords.
func Unframe(b []byte) ([]uint32, error) {
	if len(b) < 4 || len(b)%4 != 0 || len(b) > MaxFrame {
		return nil, fmt.Errorf("usb4: frame of %d bytes", len(b))
	}
	n := len(b) - 4
	if binary.BigEndian.Uint32(b[n:]) != crc32.Checksum(b[:n], castagnoli) {
		return nil, ErrCRC
	}
	w := make([]uint32, n/4)
	for i := range w {
		w[i] = binary.BigEndian.Uint32(b[4*i:])
	}
	return w, nil
}

// Packet is a received control packet.
type Packet struct {
	Type  PacketType
	Route Route
	Reply bool // the header's reply bit

	Addr Address  // Read, Write
	Data []uint32 // Read: the dwords read

	Err  ErrorCode // Error
	Port uint8     // Error: the port that sent it; Event: the port
	Plug int       // Error with ErrAckPlugEvent's pg: +1 plug, -1 unplug; Event: same

	Words []uint32 // the whole packet, for anything else
}

// Parse decodes a received packet of type t (the frame's EOF).
func Parse(t PacketType, w []uint32) (Packet, error) {
	if len(w) < 2 {
		return Packet{}, fmt.Errorf("usb4: %d-dword packet", len(w))
	}
	p := Packet{Type: t, Route: Route(uint64(w[0]&routeHiMask)<<32 | uint64(w[1])), Reply: w[0]>>31 != 0, Words: w}
	switch t {
	case PktRead, PktWrite:
		if len(w) < 3 {
			return p, fmt.Errorf("usb4: %d-dword read/write reply", len(w))
		}
		a, err := parseAddress(w[2])
		if err != nil {
			return p, err
		}
		p.Addr = a
		if t == PktRead {
			if len(w) != 3+int(a.Length) {
				return p, fmt.Errorf("usb4: read reply of %d dwords for %d", len(w)-3, a.Length)
			}
			p.Data = w[3:]
		}
	case PktError:
		if len(w) < 3 {
			return p, fmt.Errorf("usb4: %d-dword error packet", len(w))
		}
		p.Err, p.Port = ErrorCode(w[2]&0xff), uint8(w[2]>>8&0x3f)
		switch w[2] >> 30 {
		case pgHotPlug:
			p.Plug = 1
		case pgHotUnplug:
			p.Plug = -1
		}
	case PktEvent:
		if len(w) < 3 {
			return p, fmt.Errorf("usb4: %d-dword event", len(w))
		}
		p.Port = uint8(w[2] & 0x3f)
		p.Plug = 1
		if w[2]>>31 != 0 {
			p.Plug = -1
		}
	}
	return p, nil
}

// Matches reports whether p answers the read or write req (same type,
// route and sequence number, and for a read the same address), as Linux's
// tb_cfg_match and check_config_address do. An error packet matches any
// request (Linux: it may come from a router on the way).
func (p Packet) Matches(t PacketType, r Route, a Address) bool {
	if p.Type == PktError {
		return true
	}
	if p.Route != r || p.Type != t || p.Addr.Seq != a.Seq || p.Addr.Space != a.Space || p.Addr.Offset != a.Offset {
		return false
	}
	return t != PktRead || p.Addr.Length == a.Length
}
