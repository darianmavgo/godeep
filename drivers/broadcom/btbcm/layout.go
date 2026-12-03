package btbcm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Ring layout, after Linux's bcm4377_prepare_rings. The firmware hard-codes
// most of it (ring ids, doorbells, which completion ring serves which
// transfer ring), so these are not choices.

// Transfer rings.
const (
	xferControl = 0
	xferHCIH2D  = 1
	xferHCID2H  = 2
	xferSCOH2D  = 3
	xferSCOD2H  = 4
	xferACLH2D  = 5
	xferACLD2H  = 6
	nXferRings  = 9
)

// Completion rings.
const (
	complControlAck = 0
	complHCIACLAck  = 1
	complHCIACLEvt  = 2
	complSCOAck     = 3
	complSCOEvt     = 4
	nComplRings     = 6
)

const (
	entrySize       = 0x10 // transfer and completion ring entries, before their footer
	controlMsgSize  = 0x34
	ringEntries     = 128
	maxEventPayload = 264  // HCI_MAX_EVENT_SIZE + header, 4-aligned
	maxSCOPayload   = 260  // HCI_MAX_SCO_SIZE + header, 4-aligned
	maxACLPayload   = 1500 // HCI_MAX_FRAME_SIZE + ACL header
	contextSize     = 0x68
	ringStateSize   = 2 * (2*nComplRings + 2*nXferRings)

	flagMapped   = 1 << 0 // payload in a separate buffer
	flagInFooter = 1 << 1 // payload right after the entry

	ringFlagVirtual = 1 << 7
	ringFlagSync    = 1 << 8

	msgCreateXfer  = 1
	msgCreateCompl = 2
)

// Ring state: four arrays of 16-bit indexes the host and the controller
// share. The controller writes completion heads and transfer tails; the
// host writes completion tails and transfer heads.
func complHead(i int) int { return 2 * i }
func complTail(i int) int { return 2*nComplRings + 2*i }
func xferHead(i int) int  { return 4*nComplRings + 2*i }
func xferTail(i int) int  { return 4*nComplRings + 2*nXferRings + 2*i }

type xferSpec struct {
	id, doorbell, completion int
	payload, mapped          int // footer and separate-buffer payload sizes
	virtual, sync, d2hOnly   bool
}

type complSpec struct {
	id, entries, payload, delay int
	xfers                       uint32 // bit per transfer ring it serves
}

var xferSpecs = [...]xferSpec{
	xferControl: {id: xferControl, doorbell: 0, completion: complControlAck, payload: controlMsgSize},
	xferHCIH2D:  {id: xferHCIH2D, doorbell: 1, completion: complHCIACLAck, payload: maxEventPayload},
	xferHCID2H:  {id: xferHCID2H, doorbell: 2, completion: complHCIACLEvt, virtual: true},
	xferSCOH2D:  {id: xferSCOH2D, doorbell: 6, completion: complSCOAck, payload: maxSCOPayload, sync: true},
	xferSCOD2H:  {id: xferSCOD2H, doorbell: 6, completion: complSCOEvt, virtual: true, sync: true},
	xferACLH2D:  {id: xferACLH2D, doorbell: 3, completion: complHCIACLAck, mapped: maxACLPayload},
	xferACLD2H:  {id: xferACLD2H, doorbell: 4, completion: complHCIACLEvt, mapped: maxACLPayload, d2hOnly: true},
}

var complSpecs = [...]complSpec{
	complControlAck: {id: complControlAck, entries: 32, xfers: 1 << xferControl},
	complHCIACLAck:  {id: complHCIACLAck, entries: 2 * ringEntries, delay: 1000, xfers: 1<<xferHCIH2D | 1<<xferACLH2D},
	complHCIACLEvt:  {id: complHCIACLEvt, entries: 2 * ringEntries, payload: maxEventPayload, delay: 1000, xfers: 1<<xferHCID2H | 1<<xferACLD2H},
	complSCOAck:     {id: complSCOAck, entries: ringEntries, xfers: 1 << xferSCOH2D},
	complSCOEvt:     {id: complSCOEvt, entries: ringEntries, payload: maxSCOPayload, xfers: 1 << xferSCOD2H},
}

// contextAddrs are the bus addresses the "converged IPC" context points at.
type contextAddrs struct {
	peripheralInfo, ringState, controlCompl, controlXfer uint64
}

// encodeContext fills the 0x68-byte context (bcm4377_context).
func encodeContext(b []byte, a contextAddrs) {
	le := binary.LittleEndian
	clear(b[:contextSize])
	le.PutUint16(b[0:], 1) // version
	le.PutUint16(b[2:], contextSize)
	le.PutUint32(b[4:], 2) // enabled caps
	le.PutUint64(b[8:], a.peripheralInfo)
	le.PutUint64(b[16:], a.ringState+uint64(complHead(0)))
	le.PutUint64(b[24:], a.ringState+uint64(xferTail(0)))
	le.PutUint64(b[32:], a.ringState+uint64(complTail(0)))
	le.PutUint64(b[40:], a.ringState+uint64(xferHead(0)))
	le.PutUint16(b[48:], nComplRings)
	le.PutUint16(b[50:], nXferRings)
	le.PutUint64(b[52:], a.controlCompl)
	le.PutUint64(b[60:], a.controlXfer)
	le.PutUint16(b[68:], ringEntries)                   // control transfer ring entries
	le.PutUint16(b[70:], uint16(complSpecs[0].entries)) // control completion ring entries
	le.PutUint16(b[72:], uint16(xferSpecs[0].doorbell)) // control transfer doorbell
	le.PutUint16(b[74:], 0xffff)                        // control completion doorbell
	b[81] = byte(xferSpecs[0].payload / 4)              // control transfer footer, in words
}

// createXferMsg is the control message creating transfer ring s.
func createXferMsg(s xferSpec, ringBus uint64) []byte {
	le := binary.LittleEndian
	m := make([]byte, controlMsgSize)
	m[0] = msgCreateXfer
	m[2] = byte(s.payload / 4)
	le.PutUint16(m[4:], uint16(s.id))
	le.PutUint16(m[6:], uint16(s.id))
	le.PutUint64(m[8:], ringBus)
	le.PutUint16(m[24:], ringEntries)
	le.PutUint16(m[26:], uint16(s.completion))
	le.PutUint16(m[28:], uint16(s.doorbell))
	var flags uint16
	if s.virtual {
		flags |= ringFlagVirtual
	}
	if s.sync {
		flags |= ringFlagSync
	}
	le.PutUint16(m[30:], flags)
	return m
}

// createComplMsg is the control message creating completion ring s.
func createComplMsg(s complSpec, ringBus uint64) []byte {
	le := binary.LittleEndian
	m := make([]byte, controlMsgSize)
	m[0] = msgCreateCompl
	m[2] = byte(s.payload / 4)
	le.PutUint16(m[4:], uint16(s.id))
	le.PutUint16(m[6:], uint16(s.id))
	le.PutUint64(m[8:], ringBus)
	le.PutUint16(m[16:], uint16(s.entries))
	le.PutUint32(m[18:], 0xffffffff)
	le.PutUint16(m[30:], uint16(s.delay)) // interrupt moderation delay
	le.PutUint32(m[32:], 0xffffffff)      // interrupt moderation bytes
	return m
}

// putXferEntry writes a transfer ring entry.
func putXferEntry(b []byte, flags byte, n int, payload uint64, msgid uint16) {
	le := binary.LittleEndian
	clear(b[:entrySize])
	b[0] = flags
	le.PutUint16(b[1:], uint16(n))
	le.PutUint64(b[4:], payload)
	le.PutUint16(b[12:], msgid)
}

// complEntry is a completion ring entry.
type complEntry struct {
	flags  byte
	xfer   int
	msgid  uint16
	length int
}

func parseComplEntry(b []byte) complEntry {
	le := binary.LittleEndian
	return complEntry{flags: b[0], xfer: int(le.Uint16(b[2:])), msgid: le.Uint16(b[4:]), length: int(le.Uint32(b[6:]))}
}

const otpSysVendor = 0x15

// parseOTP finds the chip stepping ("c2") and module vendor ("u") in the
// OTP's SYS_VENDOR record, which select the firmware file.
func parseOTP(otp []byte) (stepping, vendor string, err error) {
	err = errors.New("btbcm: OTP has no SYS_VENDOR record")
	for i := 0; i+1 < len(otp); {
		typ, n := otp[i], int(otp[i+1])
		if typ == 0 || i+2+n > len(otp) {
			break
		}
		if typ == otpSysVendor {
			stepping, vendor, err = parseSysVendor(otp[i+2 : i+2+n])
		}
		i += 2 + n
	}
	return
}

func parseSysVendor(r []byte) (stepping, vendor string, err error) {
	if len(r) < 6 || binary.LittleEndian.Uint32(r) != 8 {
		return "", "", errors.New("btbcm: bad OTP SYS_VENDOR header")
	}
	rest := r[4:]
	chip, rest, ok := cutNUL(rest)
	if !ok {
		return "", "", errors.New("btbcm: OTP chip parameters unterminated")
	}
	board, _, ok := cutNUL(rest)
	if !ok {
		return "", "", errors.New("btbcm: OTP board parameters unterminated")
	}
	for _, kv := range strings.Fields(chip) {
		if v, ok := strings.CutPrefix(kv, "s="); ok {
			stepping = strings.ToLower(v)
		}
	}
	for _, kv := range strings.Fields(board) {
		if v, ok := strings.CutPrefix(kv, "V="); ok {
			vendor = v
		}
	}
	if stepping == "" || vendor == "" || len(stepping) > 15 || len(vendor) > 15 {
		return "", "", fmt.Errorf("btbcm: OTP stepping %q vendor %q", stepping, vendor)
	}
	return stepping, vendor, nil
}

func cutNUL(b []byte) (s string, rest []byte, ok bool) {
	for i, c := range b {
		if c == 0 {
			return string(b[:i]), b[i+1:], true
		}
	}
	return "", nil, false
}

// firmwareNames are the files Linux tries, most specific first:
// brcmbt4387c2-apple,madagascar-u.bin, then without the vendor.
func firmwareNames(stepping, board, vendor, suffix string) []string {
	return []string{
		fmt.Sprintf("brcmbt4387%s-%s-%s.%s", stepping, board, vendor, suffix),
		fmt.Sprintf("brcmbt4387%s-%s.%s", stepping, board, suffix),
	}
}

// Vendor commands for the BCM4387's setup (bcm4378_send_calibration, _ptb).
const (
	opSendCalibration = 0xfd97
	opSendPTB         = 0xfe0d
	opSetAddress      = 0xfc01
	calChunk          = 0xe6
	ptbChunk          = 0xcf
)

// calibrationCommands splits a calibration blob into the command
// parameters Linux sends, each a full-size chunk counting down.
func calibrationCommands(blob []byte) [][]byte {
	n := (len(blob) + calChunk - 1) / calChunk
	var out [][]byte
	for i := 0; i < n; i++ {
		p := make([]byte, 3+calChunk)
		p[0] = 0x03
		binary.LittleEndian.PutUint16(p[1:], uint16(n-i-1))
		copy(p[3:], blob[i*calChunk:min(len(blob), (i+1)*calChunk)])
		out = append(out, p)
	}
	return out
}

// ptbCommands splits the PTB (regulatory) file the same way.
func ptbCommands(ptb []byte) [][]byte {
	n := (len(ptb) + ptbChunk - 1) / ptbChunk
	var out [][]byte
	for i := 0; i < n; i++ {
		p := make([]byte, 2+ptbChunk)
		binary.LittleEndian.PutUint16(p, uint16(n-i-1))
		copy(p[2:], ptb[i*ptbChunk:min(len(ptb), (i+1)*ptbChunk)])
		out = append(out, p)
	}
	return out
}

// defaultAddress reports whether a is the firmware's placeholder address
// (93:76:00:xx:87:43 sent as 93 76 00 xx 87 43), which means the real one
// must come from the device tree.
func defaultAddress(a []byte) bool {
	return len(a) == 6 && a[0] == 0x93 && a[1] == 0x76 && a[2] == 0x00 && a[4] == 0x87 && a[5] == 0x43
}
