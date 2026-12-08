// Package iomfb speaks IOMFB, the display protocol of Apple's DCP firmware
// on RTKit endpoint 0x37, for DCP firmware 13.5 (the stub this Mac's m1n1
// boots). It is ported by reading Asahi Linux's drivers/gpu/drm/apple
// (iomfb.c, iomfb_template.c, iomfb_v13_3.c, iomfb.h, parser.c); no code was
// copied.
//
// The transport: the AP gives the firmware one shared buffer (SET_SHMEM).
// Each side writes a packet (a 12-byte header: a 4-character tag stored
// reversed, the input length and the output length, then the input, then
// room for the output) into its area of the buffer and sends a mailbox word
// naming the context, offset and length. The other side answers with an
// ack word on the same context once the output is written. Calls go from
// the AP to the firmware ("A401"), callbacks from the firmware to the AP
// ("D120"). A callback may arrive while a call is outstanding, and its
// handler may make calls of its own: the contexts form a stack.
//
// This file and the encoders are pure logic (host-tested). Conn, the
// engine, runs only against the real firmware.
package iomfb

import (
	"encoding/binary"
	"fmt"
)

// ShmemSize is the shared buffer's size (Linux DCP_SHMEM_SIZE).
const ShmemSize = 0x100000

// Context is a message context (the mailbox word's bits 11:8).
type Context uint8

const (
	CtxCB       Context = 0 // callbacks (and calls made while answering one)
	CtxCmd      Context = 2 // calls
	CtxAsync    Context = 3 // asynchronous callbacks
	CtxOOBCB    Context = 4
	CtxOOBCmd   Context = 6
	CtxOOBAsync Context = 7
)

func (c Context) String() string {
	switch c {
	case CtxCB:
		return "cb"
	case CtxCmd:
		return "cmd"
	case CtxAsync:
		return "async"
	case CtxOOBCB:
		return "oobcb"
	case CtxOOBCmd:
		return "oobcmd"
	case CtxOOBAsync:
		return "oobasync"
	}
	return fmt.Sprintf("ctx%d", uint8(c))
}

// Mailbox message types (bits 3:0).
const (
	TypeSetShmem    = 0
	TypeInitialized = 1
	TypeMsg         = 2
)

const (
	headerSize  = 12
	packetAlign = 0x40
	ackBit      = 1 << 6
	shmemFlag   = 4 // SET_SHMEM bits 7:4
)

// TxOffset is where the AP writes packets for context c (calls, and the
// calls made while a callback is being answered).
func TxOffset(c Context) (int, bool) {
	switch c {
	case CtxCB, CtxCmd:
		return 0, true
	case CtxOOBCB, CtxOOBCmd:
		return 0x8000, true
	}
	return 0, false
}

// RxOffset is the area a message on context c points into: where the
// firmware writes callbacks (and, for the call contexts, where our own
// packets are).
func RxOffset(c Context) (int, bool) {
	switch c {
	case CtxAsync:
		return 0x40000, true
	case CtxOOBAsync:
		return 0x48000, true
	case CtxCB:
		return 0x60000, true
	case CtxOOBCB:
		return 0x68000, true
	}
	return TxOffset(c)
}

// SetShmem is the SET_SHMEM word for a shared buffer at device address dva.
func SetShmem(dva uint64) uint64 {
	return TypeSetShmem | shmemFlag<<4 | (dva&(1<<48-1))<<16
}

// Msg is a TYPE_MSG word.
func Msg(c Context, length uint32, offset uint16) uint64 {
	return TypeMsg | uint64(c&0xf)<<8 | uint64(offset)<<16 | uint64(length)<<32
}

// Ack is the word acknowledging the packet on context c.
func Ack(c Context) uint64 { return Msg(c, 0, 0) | ackBit }

// Word is a decoded mailbox word.
type Word struct {
	Type   uint8
	Ctx    Context
	Ack    bool
	Offset uint16
	Length uint32
}

// Decode splits a mailbox word on endpoint 0x37.
func Decode(v uint64) Word {
	return Word{
		Type:   uint8(v & 0xf),
		Ctx:    Context(v >> 8 & 0xf),
		Ack:    v&ackBit != 0,
		Offset: uint16(v >> 16),
		Length: uint32(v >> 32),
	}
}

func (w Word) String() string {
	switch w.Type {
	case TypeSetShmem:
		return "set_shmem"
	case TypeInitialized:
		return "initialized"
	case TypeMsg:
		if w.Ack {
			return fmt.Sprintf("ack %s", w.Ctx)
		}
		return fmt.Sprintf("msg %s off %#x len %#x", w.Ctx, w.Offset, w.Length)
	}
	return fmt.Sprintf("type %d", w.Type)
}

// align rounds n up to the packet alignment.
func align(n int) int { return (n + packetAlign - 1) &^ (packetAlign - 1) }

// PutHeader writes a packet header: tag ("A401") stored reversed.
func PutHeader(b []byte, tag string, in, out int) {
	b[0], b[1], b[2], b[3] = tag[3], tag[2], tag[1], tag[0]
	binary.LittleEndian.PutUint32(b[4:], uint32(in))
	binary.LittleEndian.PutUint32(b[8:], uint32(out))
}

// Header reads a packet header back: the tag in reading order.
func Header(b []byte) (tag string, in, out int) {
	t := []byte{b[3], b[2], b[1], b[0]}
	return string(t), int(binary.LittleEndian.Uint32(b[4:])), int(binary.LittleEndian.Uint32(b[8:]))
}

// CallbackID turns a callback tag ("D120") into its number, or -1.
func CallbackID(tag string) int {
	if len(tag) != 4 || tag[0] != 'D' {
		return -1
	}
	n := 0
	for _, c := range tag[1:] {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}
