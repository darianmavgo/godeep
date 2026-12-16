package aop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// AFK: the ring-buffer transport under each AOP endpoint. A mailbox message
// is an opcode (63:48) and its argument. The firmware asks for one buffer
// and places a ring for each direction in it; a ring is three header blocks
// (size, read pointer, write pointer) and then the data.
const (
	opInit        = 0x80 // either way: start the endpoint
	opRecv        = 0x85 // the firmware wrote to the receive ring
	opStartAck    = 0x86
	opGetBuf      = 0x89
	opInitTX      = 0x8a
	opInitRX      = 0x8b
	opInitUnknown = 0x8c
	opInitAck     = 0xa0
	opGetBufAck   = 0xa1
	opSend        = 0xa2
	opStart       = 0xa3
	opShutdown    = 0xc0
	opShutdownAck = 0xc1

	afkBlock = 0x40 // units of sizes and offsets in messages
)

func opcode(v uint64) uint64      { return v >> 48 }
func message(op, v uint64) uint64 { return op<<48 | v&(1<<48-1) }

// bufSize is the size a GetBuf message asks for.
func bufSize(v uint64) int { return int(v>>16&0xffff) * afkBlock }

// ringPlace is where an InitTX or InitRX message puts a ring.
func ringPlace(v uint64) (off, size int) {
	return int(v>>32&0xffff) * afkBlock, int(v>>16&0xffff) * afkBlock
}

// ring is one direction's geometry in the endpoint's buffer.
type ring struct {
	off, block, size int // size: of the data area
}

// newRing: the ring at off spans total bytes, of which its first word says
// how many are data; the rest is the three header blocks.
func newRing(off, total, size, bufLen int) (ring, error) {
	r := ring{off: off, size: size, block: (total - size) / 3}
	if off < 0 || total <= 0 || off+total > bufLen || size <= 0 || size >= total ||
		r.block < 4 || r.block%4 != 0 || size%r.block != 0 || r.block < queueHeader {
		return ring{}, fmt.Errorf("aop: implausible ring: offset %#x, %#x bytes, %#x data, buffer %#x", off, total, size, bufLen)
	}
	return r, nil
}

func (r ring) rptr() int { return r.off + r.block }
func (r ring) wptr() int { return r.off + 2*r.block }
func (r ring) data() int { return r.off + 3*r.block }

const (
	queueHeader = 16
	epicHeader  = 40

	magicIOP = 0x20504f49 // "IOP "
	magicAOP = 0x20504f41 // "AOP "
)

// frame is one queue entry: an EPIC message on a service's channel.
type frame struct {
	channel, kind uint32
	body          []byte
}

var le = binary.LittleEndian

// next reads the entry at rptr of the data area d, and where the one after
// it starts. An entry that doesn't fit before the end is at the start.
func (r ring) next(d []byte, rptr int) (frame, int, error) {
	if len(d) != r.size || rptr < 0 || rptr+queueHeader > r.size {
		return frame{}, 0, fmt.Errorf("aop: ring read pointer %#x outside %#x", rptr, r.size)
	}
	for {
		h := d[rptr:]
		if m := le.Uint32(h); m != magicIOP && m != magicAOP {
			return frame{}, 0, fmt.Errorf("aop: queue entry at %#x has magic %#x", rptr, m)
		}
		n := int(le.Uint32(h[4:]))
		if n <= r.size-rptr-queueHeader {
			f := frame{channel: le.Uint32(h[8:]), kind: le.Uint32(h[12:]), body: bytes.Clone(h[queueHeader : queueHeader+n])}
			return f, r.advance(rptr, n), nil
		}
		if rptr == 0 {
			return frame{}, 0, fmt.Errorf("aop: queue entry of %#x bytes in a ring of %#x", n, r.size)
		}
		rptr = 0
	}
}

func (r ring) advance(p, n int) int {
	return (p + queueHeader + n + r.block - 1) / r.block * r.block % r.size
}

var errRingFull = errors.New("aop: transmit ring full")

// put writes f at wptr and returns the new write pointer. rptr is how far
// the firmware has read; the pointers are equal only when the ring is empty.
func (r ring) put(d []byte, rptr, wptr int, f frame) (int, error) {
	if len(d) != r.size || wptr < 0 || wptr+queueHeader > r.size || rptr < 0 || rptr >= r.size {
		return 0, fmt.Errorf("aop: ring pointers %#x, %#x outside %#x", rptr, wptr, r.size)
	}
	need := r.need(len(f.body))
	at := wptr
	if wptr >= rptr { // free: to the end, then from the start up to rptr
		if need > r.size-wptr || (need == r.size-wptr && rptr == 0) {
			if need >= rptr {
				return 0, errRingFull
			}
			at = 0
		}
	} else if need >= rptr-wptr {
		return 0, errRingFull
	}
	header := func(p int) {
		le.PutUint32(d[p:], magicIOP)
		le.PutUint32(d[p+4:], uint32(len(f.body)))
		le.PutUint32(d[p+8:], f.channel)
		le.PutUint32(d[p+12:], f.kind)
	}
	if at != wptr {
		header(wptr) // a length that doesn't fit: the reader wraps too
	}
	header(at)
	copy(d[at+queueHeader:], f.body)
	return r.advance(at, len(f.body)), nil
}

func (r ring) need(n int) int { return (queueHeader + n + r.block - 1) / r.block * r.block }

// EPIC: the messages in the rings.
const (
	catReport = 0x00
	catNotify = 0x10
	catReply  = 0x20

	subGetProperty = 0x0a
	subSetProperty = 0x04
	subAnnounce    = 0xc0 // report: a service, on its channel
	subHIDReport   = 0xc4 // report: a sensor's data
	subGyroReport  = 0xc1
	subAccelReport = 0xc2
	subRetcode     = 0x84
	subString      = 0x8a
	subRetPayload  = 0xa0
)

type epic struct {
	seq, subtype, tag uint16
	category          uint8
	data              []byte
}

// encode is the message as godeep sends it (EPIC version 2).
func (e epic) encode() []byte {
	b := make([]byte, epicHeader+len(e.data))
	b[0] = 2
	le.PutUint16(b[1:], e.seq)
	le.PutUint32(b[16:], uint32(len(e.data)))
	b[20], b[21] = 2, e.category
	le.PutUint16(b[22:], e.subtype)
	le.PutUint16(b[24:], e.tag)
	copy(b[epicHeader:], e.data)
	return b
}

func decodeEPIC(b []byte) (epic, error) {
	if len(b) < epicHeader {
		return epic{}, fmt.Errorf("aop: EPIC message of %d bytes", len(b))
	}
	return epic{seq: le.Uint16(b[1:]), category: b[21], subtype: le.Uint16(b[22:]), tag: le.Uint16(b[24:]), data: b[epicHeader:]}, nil
}

// decodeAnnounce is a service's name and channel.
func decodeAnnounce(d []byte) (name string, channel uint32, err error) {
	if len(d) < 36 {
		return "", 0, fmt.Errorf("aop: service announcement of %d bytes", len(d))
	}
	n, _, _ := bytes.Cut(d[:20], []byte{0})
	return string(n), le.Uint32(d[32:]), nil
}

func fourcc(s string) uint32 { return binary.BigEndian.Uint32([]byte(s)) }

// patchArgs sets values in the firmware's boot arguments: key, length,
// value, one after another. It reports the keys it found.
func patchArgs(b []byte, values map[uint32]uint64) (found []uint32, err error) {
	for i := 0; i < len(b); {
		if i+8 > len(b) {
			return found, fmt.Errorf("aop: boot arguments end inside a header at %#x", i)
		}
		key, n := le.Uint32(b[i:]), int(le.Uint32(b[i+4:]))
		i += 8
		if n < 0 || n > len(b)-i {
			return found, fmt.Errorf("aop: boot argument %#x is %#x bytes long at %#x of %#x", key, n, i, len(b))
		}
		if v, ok := values[key]; ok {
			var x [8]byte
			le.PutUint64(x[:], v)
			clear(b[i : i+n])
			copy(b[i:i+n], x[:])
			found = append(found, key)
		}
		i += n
	}
	return found, nil
}
