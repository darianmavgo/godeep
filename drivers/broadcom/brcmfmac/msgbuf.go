package brcmfmac

import (
	"encoding/binary"
	"errors"
	"fmt"

	"godeep/kernel/dma"
)

// PCIe MsgBuf message types (Linux brcmfmac/msgbuf.c).
const (
	MsgGenStatus      uint8 = 0x01
	MsgRingStatus     uint8 = 0x02
	MsgIoctlReq       uint8 = 0x09
	MsgIoctlResp      uint8 = 0x0b
	MsgRxBufPost      uint8 = 0x0d
	MsgRxComplete     uint8 = 0x10
	MsgEvent          uint8 = 0x0c
	MsgTxPost         uint8 = 0x12
	MsgTxStatus       uint8 = 0x14
	MsgFlowRingCreate uint8 = 0x17
	MsgFlowRingResp   uint8 = 0x18

	// Default common ring item sizes (bytes).
	H2DCtrlItemSize = 40
	H2DRxPostSize   = 32
	D2HCtrlItemSize = 24
	D2HTxCplSize    = 16
	D2HRxCplSize    = 32
)

// SharedInfo holds the key fields from the firmware's shared RAM header.
type SharedInfo struct {
	Flags        uint32
	TrapAddr     uint32
	AssertExp    uint32
	ConsoleAddr  uint32
	MsgTraceAddr uint32
	FWID         uint32
	RingInfoPtr  uint32
}

// ParseSharedInfo decodes the 28-byte prefix of the firmware's shared RAM struct.
func ParseSharedInfo(b []byte) (SharedInfo, error) {
	if len(b) < 28 {
		return SharedInfo{}, errors.New("brcmfmac: shared info too short")
	}
	return SharedInfo{
		Flags:        binary.LittleEndian.Uint32(b[0:]),
		TrapAddr:     binary.LittleEndian.Uint32(b[4:]),
		AssertExp:    binary.LittleEndian.Uint32(b[8:]),
		ConsoleAddr:  binary.LittleEndian.Uint32(b[12:]),
		MsgTraceAddr: binary.LittleEndian.Uint32(b[16:]),
		FWID:         binary.LittleEndian.Uint32(b[20:]),
		RingInfoPtr:  binary.LittleEndian.Uint32(b[24:]),
	}, nil
}

// Ring is a single circular DMA MsgBuf ring shared with BCM4387 firmware.
type Ring struct {
	Buf      *dma.Buffer
	ItemSize int
	MaxItems int
	RIdx     uint16
	WIdx     uint16
}

// NewRing allocates a DMA-backed circular ring of maxItems * itemSize bytes.
func NewRing(alloc *dma.Allocator, itemSize, maxItems int) (*Ring, error) {
	if alloc == nil {
		return nil, errors.New("brcmfmac: nil DMA allocator")
	}
	if itemSize <= 0 || maxItems < 2 {
		return nil, fmt.Errorf("brcmfmac: invalid ring geometry %dx%d", maxItems, itemSize)
	}
	buf, err := alloc.Alloc(itemSize*maxItems, 4096)
	if err != nil {
		return nil, err
	}
	return &Ring{Buf: buf, ItemSize: itemSize, MaxItems: maxItems}, nil
}

// Free releases the ring's DMA buffer.
func (r *Ring) Free() {
	if r.Buf != nil {
		r.Buf.Free()
		r.Buf = nil
	}
}

// Push writes one item into the next free slot and advances WIdx.
func (r *Ring) Push(item []byte) error {
	if len(item) > r.ItemSize {
		return fmt.Errorf("brcmfmac: item %d exceeds ring slot %d", len(item), r.ItemSize)
	}
	next := (r.WIdx + 1) % uint16(r.MaxItems)
	if next == r.RIdx {
		return errors.New("brcmfmac: ring full")
	}
	off := int(r.WIdx) * r.ItemSize
	clear(r.Buf.Bytes[off : off+r.ItemSize])
	copy(r.Buf.Bytes[off:], item)
	r.WIdx = next
	return nil
}

// Peek returns the next item without advancing RIdx.
func (r *Ring) Peek() ([]byte, bool) {
	if r == nil || r.RIdx == r.WIdx || r.Buf == nil {
		return nil, false
	}
	off := int(r.RIdx) * r.ItemSize
	return append([]byte(nil), r.Buf.Bytes[off:off+r.ItemSize]...), true
}

// Pop reads the next available item from RIdx and advances RIdx.
func (r *Ring) Pop() ([]byte, bool) {
	if r.RIdx == r.WIdx {
		return nil, false
	}
	off := int(r.RIdx) * r.ItemSize
	out := append([]byte(nil), r.Buf.Bytes[off:off+r.ItemSize]...)
	r.RIdx = (r.RIdx + 1) % uint16(r.MaxItems)
	return out, true
}

// IoctlReq encodes an H2D control submit IOCTL request (40 bytes).
type IoctlReq struct {
	IfIdx      uint8
	Cmd        uint32
	TransID    uint16
	InputLen   uint16
	OutputLen  uint16
	ReqBufAddr uint64
}

// Marshal encodes IoctlReq into a 40-byte MsgBuf H2D control item.
func (q IoctlReq) Marshal() []byte {
	b := make([]byte, H2DCtrlItemSize)
	b[0] = MsgIoctlReq
	b[1] = q.IfIdx
	binary.LittleEndian.PutUint32(b[16:], q.Cmd)
	binary.LittleEndian.PutUint16(b[20:], q.TransID)
	binary.LittleEndian.PutUint16(b[22:], q.InputLen)
	binary.LittleEndian.PutUint16(b[24:], q.OutputLen)
	binary.LittleEndian.PutUint64(b[32:], q.ReqBufAddr)
	return b
}

// IoctlResp decodes a D2H control completion IOCTL response (24 bytes).
type IoctlResp struct {
	IfIdx   uint8
	Status  int16
	RespLen uint16
	TransID uint16
	Cmd     uint32
}

// ParseIoctlResp decodes a 24-byte D2H control completion item.
func ParseIoctlResp(b []byte) (IoctlResp, error) {
	if len(b) < D2HCtrlItemSize {
		return IoctlResp{}, errors.New("brcmfmac: short ioctl response")
	}
	if b[0] != MsgIoctlResp {
		return IoctlResp{}, fmt.Errorf("brcmfmac: unexpected msg type %#x", b[0])
	}
	return IoctlResp{
		IfIdx:   b[1],
		Status:  int16(binary.LittleEndian.Uint16(b[12:])),
		RespLen: binary.LittleEndian.Uint16(b[14:]),
		TransID: binary.LittleEndian.Uint16(b[16:]),
		Cmd:     binary.LittleEndian.Uint32(b[20:]),
	}, nil
}
