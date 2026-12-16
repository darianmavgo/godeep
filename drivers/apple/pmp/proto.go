package pmp

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// The firmware's requests on endpoint 0x20: an operation in bits 55:48,
// its argument below. The answer is the operation plus one.
const (
	opIOVATable     = 0x10 // where are the device registers?
	opMalloc        = 0x12 // a buffer of N bytes
	opFree          = 0x14
	opSetBuf        = 0x30 // tunables go in the buffer this buffer points to
	opRegisterIOReg = 0x32 // a tunable by name, or a value of a given size
	opSetIOReg      = 0x34
	opUpdateIOReg   = 0x36

	argMask    = 1<<48 - 1
	mallocMask = 1<<24 - 1
	indexMask  = 1<<16 - 1

	pioBase   = 0xc000_0000 // bus address of the first register range
	pioStride = 0x100_0000
	maxPIO    = 64
	pioTable  = 170 // entries the firmware reads
	pioEntry  = 24
)

var le = binary.LittleEndian

func opcode(msg uint64) uint64 { return msg >> 48 & 0xff }

func answer(op, arg uint64) uint64 { return (op|1)<<48 | arg&argMask }

// pioBus is where range i is mapped for the firmware.
func pioBus(i int) uint64 { return pioBase + uint64(i)*pioStride }

// putPIO writes the firmware's table of ranges: physical, bus, size.
func putPIO(b []byte, rs []Range) {
	for i, r := range rs {
		e := b[i*pioEntry:]
		le.PutUint64(e, r.Base)
		le.PutUint64(e[8:], pioBus(i))
		le.PutUint64(e[16:], r.Size)
	}
}

// ioreg decodes a registration: a name of up to 48 bytes, and the value's
// size at 0x40 (0: the caller's tunable of that name is wanted).
func ioreg(b []byte) (name string, size uint32, err error) {
	if len(b) < 0x44 {
		return "", 0, fmt.Errorf("pmp: registration of %d bytes", len(b))
	}
	s, _, _ := bytes.Cut(b[:0x30], []byte{0})
	return string(s), le.Uint32(b[0x40:]), nil
}
