package usb4

import "encoding/binary"

// NHI ring descriptors and option flags (nhi_regs.h, thunderbolt.h).
const (
	DescSize = 16

	DescCompleted = 0x2 // set by the NHI
	DescPosted    = 0x4 // always set when posting
	DescInterrupt = 0x8 // interrupt on completion
	DescCRCError  = 0x1 // RX: CRC check failed (frame mode)
	DescOverrun   = 0x4 // RX: buffer overrun

	RingEnable    = 1 << 31
	RingRaw       = 1 << 30 // ignore EOF/SOF mask, include checksum
	RingE2E       = 1 << 28
	RingIsochTX   = 1 << 27
	RingNoSnoop   = 1 << 29
	CtlRingFrames = 10 // TB_CTL_RX_PKG_COUNT; ring 0 is the control channel
)

// Desc is a ring entry: struct ring_desc.
type Desc struct {
	Phys     uint64
	Length   uint16 // 12 bits
	EOF, SOF uint8  // 4 bits each: the packet type on the control ring
	Flags    uint16 // 12 bits
}

// Put writes d into b (16 bytes); time is written as zero.
func (d Desc) Put(b []byte) {
	binary.LittleEndian.PutUint64(b, d.Phys)
	binary.LittleEndian.PutUint32(b[8:], uint32(d.Length)&0xfff|uint32(d.EOF)&0xf<<12|
		uint32(d.SOF)&0xf<<16|uint32(d.Flags)&0xfff<<20)
	binary.LittleEndian.PutUint32(b[12:], 0)
}

// ParseDescWord decodes the third dword (length, EOF, SOF, flags), the
// one the NHI writes back.
func ParseDescWord(w uint32) Desc {
	return Desc{Length: uint16(w & 0xfff), EOF: uint8(w >> 12 & 0xf), SOF: uint8(w >> 16 & 0xf), Flags: uint16(w >> 20 & 0xfff)}
}
