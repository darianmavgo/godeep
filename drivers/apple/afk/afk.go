// Package afk is the ring-buffer transport (Apple Firmware Kit) that some
// RTKit endpoints of the AOP and the DCP speak. What the entries hold (EPIC
// messages) differs per coprocessor and stays with its driver.
package afk

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// AFK: the ring-buffer transport under an endpoint. A mailbox message
// is an Opcode (63:48) and its argument. The firmware asks for one buffer
// and places a ring for each direction in it; a ring is three header blocks
// (size, read pointer, write pointer) and then the data.
const (
	OpInit        = 0x80 // either way: start the endpoint
	OpRecv        = 0x85 // the firmware wrote to the receive ring
	OpStartAck    = 0x86
	OpGetBuf      = 0x89
	OpInitTX      = 0x8a
	OpInitRX      = 0x8b
	OpInitUnknown = 0x8c
	OpInitAck     = 0xa0
	OpGetBufAck   = 0xa1
	OpSend        = 0xa2
	OpStart       = 0xa3
	OpShutdown    = 0xc0
	OpShutdownAck = 0xc1

	afkBlock = 0x40 // units of sizes and offsets in messages
)

func Opcode(v uint64) uint64      { return v >> 48 }
func Message(op, v uint64) uint64 { return op<<48 | v&(1<<48-1) }

// BufSize is the size a GetBuf message asks for.
func BufSize(v uint64) int { return int(v>>16&0xffff) * afkBlock }

// RingPlace is where an InitTX or InitRX message puts a ring.
func RingPlace(v uint64) (off, size int) {
	return int(v>>32&0xffff) * afkBlock, int(v>>16&0xffff) * afkBlock
}

// Ring is one direction's geometry in the endpoint's buffer.
type Ring struct {
	Off, Block, Size int // Size: of the data area
}

// NewRing: the ring at off spans total bytes, of which its first word says
// how many are data; the rest is the three header blocks.
func NewRing(off, total, size, bufLen int) (Ring, error) {
	r := Ring{Off: off, Size: size, Block: (total - size) / 3}
	if off < 0 || total <= 0 || off+total > bufLen || size <= 0 || size >= total ||
		r.Block < 4 || r.Block%4 != 0 || size%r.Block != 0 || r.Block < queueHeader {
		return Ring{}, fmt.Errorf("afk: implausible ring: offset %#x, %#x bytes, %#x data, buffer %#x", off, total, size, bufLen)
	}
	return r, nil
}

func (r Ring) RPtr() int { return r.Off + r.Block }
func (r Ring) WPtr() int { return r.Off + 2*r.Block }
func (r Ring) Data() int { return r.Off + 3*r.Block }

const (
	queueHeader = 16

	magicIOP = 0x20504f49 // "IOP "
	magicAOP = 0x20504f41 // "AOP "
)

// Frame is one queue entry: an EPIC message on a service's channel.
type Frame struct {
	Channel, Kind uint32
	Body          []byte
}

var le = binary.LittleEndian

// Next reads the entry at rptr of the data area d, and where the one after
// it starts. An entry that doesn't fit before the end is at the start.
func (r Ring) Next(d []byte, rptr int) (Frame, int, error) {
	if len(d) != r.Size || rptr < 0 || rptr+queueHeader > r.Size {
		return Frame{}, 0, fmt.Errorf("afk: ring read pointer %#x outside %#x", rptr, r.Size)
	}
	for {
		h := d[rptr:]
		if m := le.Uint32(h); m != magicIOP && m != magicAOP {
			return Frame{}, 0, fmt.Errorf("afk: queue entry at %#x has magic %#x", rptr, m)
		}
		n := int(le.Uint32(h[4:]))
		if n <= r.Size-rptr-queueHeader {
			f := Frame{Channel: le.Uint32(h[8:]), Kind: le.Uint32(h[12:]), Body: bytes.Clone(h[queueHeader : queueHeader+n])}
			return f, r.advance(rptr, n), nil
		}
		if rptr == 0 {
			return Frame{}, 0, fmt.Errorf("afk: queue entry of %#x bytes in a ring of %#x", n, r.Size)
		}
		rptr = 0
	}
}

func (r Ring) advance(p, n int) int {
	return (p + queueHeader + n + r.Block - 1) / r.Block * r.Block % r.Size
}

var ErrRingFull = errors.New("afk: transmit ring full")

// Put writes f at wptr and returns the new write pointer. rptr is how far
// the firmware has read; the pointers are equal only when the ring is empty.
func (r Ring) Put(d []byte, rptr, wptr int, f Frame) (int, error) {
	if len(d) != r.Size || wptr < 0 || wptr+queueHeader > r.Size || rptr < 0 || rptr >= r.Size {
		return 0, fmt.Errorf("afk: ring pointers %#x, %#x outside %#x", rptr, wptr, r.Size)
	}
	need := r.need(len(f.Body))
	at := wptr
	if wptr >= rptr { // free: to the end, then from the start up to rptr
		if need > r.Size-wptr || (need == r.Size-wptr && rptr == 0) {
			if need >= rptr {
				return 0, ErrRingFull
			}
			at = 0
		}
	} else if need >= rptr-wptr {
		return 0, ErrRingFull
	}
	header := func(p int) {
		le.PutUint32(d[p:], magicIOP)
		le.PutUint32(d[p+4:], uint32(len(f.Body)))
		le.PutUint32(d[p+8:], f.Channel)
		le.PutUint32(d[p+12:], f.Kind)
	}
	if at != wptr {
		header(wptr) // a length that doesn't fit: the reader wraps too
	}
	header(at)
	copy(d[at+queueHeader:], f.Body)
	return r.advance(at, len(f.Body)), nil
}

func (r Ring) need(n int) int { return (queueHeader + n + r.Block - 1) / r.Block * r.Block }
