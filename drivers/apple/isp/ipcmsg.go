package isp

import (
	"fmt"

	"godeep/kernel/dma"
)

// Msg is one 64-byte ISP IPC slot (eight little-endian u64s).
type Msg struct {
	Arg [8]uint64
}

const (
	flagTerminalAck = 0x3
	flagRender      = 0x10000000
	flagCommand     = 0x30000000
	flagBufAck      = 0x80000000
	bufStatSize     = 0x280
	surfLog         = 0x4c4f47   // "LOG"
	surfMisc        = 0x4d495343 // "MISC"
	btSurfSize      = 0xc000
)

func (m Msg) idle() bool {
	for _, a := range m.Arg {
		if a != 0 {
			return false
		}
	}
	return true
}

func (m Msg) acked() bool {
	f := m.Arg[0] & 0xf
	return f == flagAck || f == flagTerminalAck
}

func readMsg(mem []byte, index int) (Msg, error) {
	var m Msg
	base := index * messageSize
	if base < 0 || base+messageSize > len(mem) {
		return m, fmt.Errorf("isp: message %d is outside a %d-byte ring", index, len(mem))
	}
	for i := 0; i < 8; i++ {
		m.Arg[i] = dma.Load64(mem, base+8*i)
	}
	return m, nil
}

// writeMsg stores arg1..arg7, then arg0. The coprocessor treats a non-zero
// arg0 as the moment the slot becomes valid, so that word is the release store.
func writeMsg(mem []byte, index int, m Msg) error {
	base := index * messageSize
	if base < 0 || base+messageSize > len(mem) {
		return fmt.Errorf("isp: message %d is outside a %d-byte ring", index, len(mem))
	}
	for i := 1; i < 8; i++ {
		dma.Store64(mem, base+8*i, m.Arg[i])
	}
	dma.Store64(mem, base, m.Arg[0])
	return nil
}

func txDone(mem []byte, index int, sent Msg) bool {
	got, err := readMsg(mem, index)
	if err != nil {
		return false
	}
	return got.Arg[0] == sent.Arg[0]|flagAck
}

// bufItem is one buffer the firmware returned or that we are submitting.
type bufItem struct {
	IOVAs     [4]uint64
	Flags     [4]uint32
	NumPlanes uint32
	Pool      uint32
}

// parseBufList decodes struct isp_buflist. n is the byte length the
// firmware claimed; the buffer must hold the header and every entry.
func parseBufList(b []byte) ([]bufItem, error) {
	if len(b) < 16 {
		return nil, fmt.Errorf("isp: buffer list is %d bytes", len(b))
	}
	num := dma.Load64(b, 8)
	if num > 64 {
		return nil, fmt.Errorf("isp: buffer list has %d entries", num)
	}
	need := 16 + int(num)*0x40
	if len(b) < need {
		return nil, fmt.Errorf("isp: buffer list needs %d bytes, has %d", need, len(b))
	}
	out := make([]bufItem, num)
	for i := range out {
		off := 16 + i*0x40
		for p := 0; p < 4; p++ {
			out[i].IOVAs[p] = dma.Load64(b, off+8*p)
			out[i].Flags[p] = dma.LoadWord(b, off+32+4*p)
		}
		out[i].NumPlanes = dma.LoadWord(b, off+48)
		out[i].Pool = dma.LoadWord(b, off+52)
	}
	return out, nil
}

// encodeSubmit writes a BUF_H2T list: type 1, then meta surfaces (pool 0)
// and rendered frames (pool 1, two NV12 planes). It returns the byte length.
func encodeSubmit(dst []byte, meta []uint64, frames []submitFrame) (int, error) {
	n := len(meta) + len(frames)
	need := 16 + n*0x40
	if len(dst) < need {
		return 0, fmt.Errorf("isp: submit list needs %d bytes, buffer is %d", need, len(dst))
	}
	for i := range dst[:need] {
		dst[i] = 0
	}
	dma.Store64(dst, 0, 1)
	dma.Store64(dst, 8, uint64(n))
	off := 16
	for _, iova := range meta {
		putSubmit(dst[off:], []uint64{iova}, poolMeta)
		off += 0x40
	}
	for _, f := range frames {
		putSubmit(dst[off:], []uint64{f.IOVA, f.IOVA + uint64(f.YSize)}, poolRendered)
		off += 0x40
	}
	return need, nil
}

type submitFrame struct {
	IOVA  uint64
	YSize int
}

func putSubmit(b []byte, iovas []uint64, pool uint32) {
	for i := range b[:0x40] {
		b[i] = 0
	}
	for i, a := range iovas {
		dma.Store64(b, 8*i, a)
		dma.StoreWord(b, 32+4*i, planeFlag)
	}
	dma.StoreWord(b, 48, uint32(len(iovas)))
	dma.StoreWord(b, 52, pool)
}
