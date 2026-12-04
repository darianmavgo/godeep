// Package bluetooth is godeep's Bluetooth Low Energy host: HCI, LE
// connections and encryption, L2CAP's fixed LE channels, an ATT/GATT
// client, SMP pairing (LE Secure Connections and legacy Just Works) and HID
// over GATT, which turns a Bluetooth mouse's reports into input events.
//
// The controller is reached through a Transport: the BCM4387's PCIe rings
// on the Mac (drivers/broadcom/btbcm) or Linux's HCI user channel in the
// hosted build (board/hosted). Everything above the transport is the same.
package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Transport carries HCI packets, each with its H4 type byte first
// (PktCommand, PktACL from the host; PktEvent, PktACL from the controller).
type Transport interface {
	Send(ctx context.Context, pkt []byte) error
	Recv(ctx context.Context) ([]byte, error)
}

// H4 packet types.
const (
	PktCommand = 0x01
	PktACL     = 0x02
	PktSCO     = 0x03
	PktEvent   = 0x04
)

// HCI events.
const (
	evDisconnComplete   = 0x05
	evEncryptionChange  = 0x08
	evRemoteVersion     = 0x0c
	evCommandComplete   = 0x0e
	evCommandStatus     = 0x0f
	evHardwareError     = 0x10
	evNumCompleted      = 0x13
	evEncryptionRefresh = 0x30
	evLEMeta            = 0x3e
)

// LE meta subevents.
const (
	leConnComplete       = 0x01
	leAdvReport          = 0x02
	leConnUpdateComplete = 0x03
	leRemoteFeatures     = 0x04
	leLTKRequest         = 0x05
	leEnhConnComplete    = 0x0a
)

// HCI commands (OGF<<10 | OCF).
const (
	OpReset              = 0x0c03
	OpSetEventMask       = 0x0c01
	OpWriteLEHostSupport = 0x0c6d
	OpReadLocalVersion   = 0x1001
	OpReadBufferSize     = 0x1005
	OpReadBDAddr         = 0x1009
	OpDisconnect         = 0x0406
	OpLESetEventMask     = 0x2001
	OpLEReadBufferSize   = 0x2002
	OpLESetScanParams    = 0x200b
	OpLESetScanEnable    = 0x200c
	OpLECreateConn       = 0x200d
	OpLECreateConnCancel = 0x200e
	OpLEClearAcceptList  = 0x2010
	OpLEAddAcceptList    = 0x2011
	OpLEConnUpdate       = 0x2013
	OpLEStartEncryption  = 0x2019
	OpLEAddResolving     = 0x2027
	OpLEClearResolving   = 0x2029
	OpLESetResolution    = 0x202d
)

// HCI error codes the host acts on.
const (
	errUnknownConn   = 0x02
	errKeyMissing    = 0x06
	errConnTimeout   = 0x08
	errRemoteUser    = 0x13
	errLocalHost     = 0x16
	errConnFailedEst = 0x3e
)

// StatusError is a non-zero HCI status.
type StatusError struct {
	Op     uint16 // the command, or 0 for an event
	Status byte
}

func (e *StatusError) Error() string {
	if e.Op != 0 {
		return fmt.Sprintf("hci: command %#04x: status %#02x (%s)", e.Op, e.Status, statusText(e.Status))
	}
	return fmt.Sprintf("hci: status %#02x (%s)", e.Status, statusText(e.Status))
}

func statusText(s byte) string {
	switch s {
	case 0x01:
		return "unknown command"
	case errUnknownConn:
		return "unknown connection"
	case errKeyMissing:
		return "key missing"
	case errConnTimeout:
		return "connection timeout"
	case 0x0c:
		return "command disallowed"
	case 0x12:
		return "invalid parameters"
	case errRemoteUser:
		return "remote user ended the connection"
	case errLocalHost:
		return "this host ended the connection"
	case 0x22:
		return "LL response timeout"
	case errConnFailedEst:
		return "connection failed to be established"
	}
	return "error"
}

// Addr is a Bluetooth device address with its LE type.
type Addr struct {
	B      [6]byte // least significant byte first, as on the air
	Random bool    // random (static or private) rather than public
}

// String is the usual most-significant-first form, "D9:DB:FC:07:93:16".
func (a Addr) String() string {
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", a.B[5], a.B[4], a.B[3], a.B[2], a.B[1], a.B[0])
}

// TypeName is "public" or "random".
func (a Addr) TypeName() string {
	if a.Random {
		return "random"
	}
	return "public"
}

func (a Addr) typeByte() byte {
	if a.Random {
		return 1
	}
	return 0
}

// ParseAddr reads "D9:DB:FC:07:93:16". Its type is random when the top two
// bits say static random (11), as Logitech's and Apple's peripherals use;
// callers that know better set Random themselves.
func ParseAddr(s string) (Addr, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return Addr{}, fmt.Errorf("bluetooth: bad address %q", s)
	}
	var a Addr
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil || len(p) != 2 {
			return Addr{}, fmt.Errorf("bluetooth: bad address %q", s)
		}
		a.B[5-i] = byte(v)
	}
	a.Random = a.B[5]&0xc0 == 0xc0
	return a, nil
}

// command encodes an HCI command packet.
func command(op uint16, params []byte) []byte {
	p := make([]byte, 4+len(params))
	p[0] = PktCommand
	binary.LittleEndian.PutUint16(p[1:], op)
	p[3] = byte(len(params))
	copy(p[4:], params)
	return p
}

// event is a parsed HCI event packet.
type event struct {
	code   byte
	params []byte
}

func parseEvent(pkt []byte) (event, error) {
	if len(pkt) < 3 || pkt[0] != PktEvent {
		return event{}, errors.New("hci: short event")
	}
	n := int(pkt[2])
	if len(pkt) < 3+n {
		return event{}, fmt.Errorf("hci: event %#02x: %d of %d bytes", pkt[1], len(pkt)-3, n)
	}
	return event{code: pkt[1], params: pkt[3 : 3+n]}, nil
}

// commandReply is what a Command Complete or Command Status event says
// about the command op.
func (e event) commandReply() (op uint16, ret []byte, ok bool) {
	switch e.code {
	case evCommandComplete:
		if len(e.params) < 3 {
			return 0, nil, false
		}
		return binary.LittleEndian.Uint16(e.params[1:]), e.params[3:], true
	case evCommandStatus:
		if len(e.params) < 4 {
			return 0, nil, false
		}
		return binary.LittleEndian.Uint16(e.params[2:]), e.params[:1], true
	}
	return 0, nil, false
}
