package brcmfmac

import (
	"encoding/binary"
	"errors"
	"fmt"

	"godeep/kernel/dma"
)

// PCIe MsgBuf message types (Linux v6.12 brcmfmac/msgbuf.c).
const (
	MsgGenStatus     uint8 = 0x01
	MsgRingStatus    uint8 = 0x02
	MsgFlowCreate    uint8 = 0x03
	MsgFlowCreateCpl uint8 = 0x04
	MsgIoctlReq      uint8 = 0x09
	MsgIoctlRespPost uint8 = 0x0b
	MsgIoctlCmplt    uint8 = 0x0c
	MsgEventPost     uint8 = 0x0d
	MsgEvent         uint8 = 0x0e
	MsgTxPost        uint8 = 0x0f
	MsgTxStatus      uint8 = 0x10
	MsgRxBufPost     uint8 = 0x11
	MsgRxComplete    uint8 = 0x12

	IoctlReqPktID uint32 = 0xFFFE // request_id on every IOCTLPTR_REQ

	H2DCtrlItemSize = 40
	H2DRxPostSize   = 32
	D2HCtrlItemSize = 24
	TxFlowItemSize  = 48
	CtrlBufLen      = 8192

	SharedMinVersion = 5
	SharedMaxVersion = 7

	SharedDMAIndex   uint32 = 0x10000
	SharedDMA2BIdx   uint32 = 0x100000
	SharedHostReady1 uint32 = 0x10000000

	nCommonRings = 5
	nH2DCommon   = 2
	nD2HCommon   = 3
	maxFlowRings = 512
)

// Common ring item sizes. TX complete and RX complete grow at shared version 7.
func commonRingGeom(version uint8) (items, sizes [nCommonRings]int) {
	items = [nCommonRings]int{64, 1024, 64, 1024, 1024}
	sizes = [nCommonRings]int{H2DCtrlItemSize, H2DRxPostSize, D2HCtrlItemSize, 16, 32}
	if version >= 7 {
		sizes[3] = 24
		sizes[4] = 40
	}
	return
}

// SharedInfo is the firmware's shared-RAM header (Linux brcmf_pcie_init_share_ram_info).
type SharedInfo struct {
	Flags        uint32
	Version      uint8
	ConsoleAddr  uint32
	MaxRxPost    uint16
	RxDataOffset uint32
	RingInfoPtr  uint32
}

// ParseSharedInfo decodes the firmware shared-RAM header. RingInfoPtr is at
// byte 48. Versions outside 5..7 are rejected, as Linux rejects them.
func ParseSharedInfo(b []byte) (SharedInfo, error) {
	if len(b) < 72 {
		return SharedInfo{}, errors.New("brcmfmac: shared info too short")
	}
	flags := binary.LittleEndian.Uint32(b[0:])
	ver := uint8(flags & 0xff)
	if ver < SharedMinVersion || ver > SharedMaxVersion {
		return SharedInfo{}, fmt.Errorf("brcmfmac: unsupported shared version %d", ver)
	}
	maxRx := binary.LittleEndian.Uint16(b[34:])
	if maxRx == 0 {
		maxRx = 255
	}
	return SharedInfo{
		Flags:        flags,
		Version:      ver,
		ConsoleAddr:  binary.LittleEndian.Uint32(b[20:]),
		MaxRxPost:    maxRx,
		RxDataOffset: binary.LittleEndian.Uint32(b[36:]),
		RingInfoPtr:  binary.LittleEndian.Uint32(b[48:]),
	}, nil
}

// idxSize is the host index width: 0 means indices live in TCM as u16
// with stride 4, 2 or 4 means a host DMA index buffer.
func (s SharedInfo) idxSize() int {
	if s.Flags&SharedDMAIndex == 0 {
		return 0
	}
	if s.Flags&SharedDMA2BIdx != 0 {
		return 2
	}
	return 4
}

// RingSpec is one common ring's place in TCM and its index slot.
type RingSpec struct {
	Items    int
	ItemSize int
	Mem      uint32 // TCM address of the 16-byte ringmem
	W, R     uint32 // index address: TCM, or an offset into the host index buffer
	H2D      bool
}

// RingPlan is where the five common rings and the flow-ring index block go.
// Pure arithmetic over the firmware's ringinfo; nothing here touches a device.
type RingPlan struct {
	Common           []RingSpec
	FlowW, FlowR     uint32
	Stride           uint32
	MaxFlow          int
	Submit, Complete int
	DMAIdx           bool
	IdxSize          int // host index buffer bytes; 0 when indices stay in TCM
}

// PlanRings reads a brcmf_pcie_dhi_ringinfo (58 bytes) and returns the ring
// layout Linux's brcmf_pcie_init_ringbuffers would use.
func PlanRings(version uint8, dmaIdx int, info []byte) (RingPlan, error) {
	if version < SharedMinVersion || version > SharedMaxVersion {
		return RingPlan{}, fmt.Errorf("brcmfmac: unsupported shared version %d", version)
	}
	if len(info) < 58 {
		return RingPlan{}, errors.New("brcmfmac: ring info too short")
	}
	u32 := func(off int) uint32 { return binary.LittleEndian.Uint32(info[off:]) }
	u16 := func(off int) uint16 { return binary.LittleEndian.Uint16(info[off:]) }
	var submit, flow, complete int
	if version >= 6 {
		flow = int(u16(52))
		submit = int(u16(54))
		complete = int(u16(56))
	} else {
		submit = int(u16(52))
		flow = submit - nH2DCommon
		complete = nD2HCommon
	}
	if flow < 0 || flow > maxFlowRings || submit < nH2DCommon || complete < nD2HCommon {
		return RingPlan{}, fmt.Errorf("brcmfmac: bad ring counts submit %d flow %d complete %d", submit, flow, complete)
	}
	if flow > submit-nH2DCommon {
		flow = submit - nH2DCommon
	}
	items, sizes := commonRingGeom(version)
	plan := RingPlan{MaxFlow: flow, Submit: submit, Complete: complete}
	var wBase, rBase, dW, dR, stride uint32
	if dmaIdx == 0 {
		stride = 4
		wBase, rBase = u32(4), u32(8)
		dW, dR = u32(12), u32(16)
	} else {
		if dmaIdx != 2 && dmaIdx != 4 {
			return RingPlan{}, fmt.Errorf("brcmfmac: bad index size %d", dmaIdx)
		}
		stride = uint32(dmaIdx)
		plan.DMAIdx = true
		plan.IdxSize = (submit + complete) * dmaIdx * 2
		wBase, rBase = 0, uint32(submit*dmaIdx)
		dW = rBase + uint32(submit*dmaIdx)
		dR = dW + uint32(complete*dmaIdx)
	}
	ringmem := u32(0)
	if ringmem == 0 {
		return RingPlan{}, errors.New("brcmfmac: ringmem pointer is zero")
	}
	plan.Stride = stride
	plan.Common = make([]RingSpec, nCommonRings)
	for i := 0; i < nCommonRings; i++ {
		spec := RingSpec{Items: items[i], ItemSize: sizes[i], Mem: ringmem + uint32(i*16)}
		if i < nH2DCommon {
			spec.H2D = true
			spec.W = wBase + uint32(i)*stride
			spec.R = rBase + uint32(i)*stride
		} else {
			j := i - nH2DCommon
			spec.W = dW + uint32(j)*stride
			spec.R = dR + uint32(j)*stride
		}
		plan.Common[i] = spec
	}
	plan.FlowW = wBase + uint32(nH2DCommon)*stride
	plan.FlowR = rBase + uint32(nH2DCommon)*stride
	return plan, nil
}

// Ring is one circular DMA MsgBuf ring. RIdx and WIdx are the host's copy.
// The firmware's copy lives at wOff/rOff (TCM, or an offset into the index buffer).
type Ring struct {
	Buf      *dma.Buffer
	ItemSize int
	MaxItems int
	RIdx     uint16
	WIdx     uint16
	WOff     uint32
	ROff     uint32
	H2D      bool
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
	if r != nil && r.Buf != nil {
		r.Buf.Free()
		r.Buf = nil
	}
}

// Push writes one item into the next free slot and advances WIdx.
func (r *Ring) Push(item []byte) error {
	if r == nil || r.Buf == nil {
		return errors.New("brcmfmac: no ring")
	}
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

// Pop reads the next item from RIdx and advances RIdx.
func (r *Ring) Pop() ([]byte, bool) {
	if r == nil || r.Buf == nil || r.RIdx == r.WIdx {
		return nil, false
	}
	off := int(r.RIdx) * r.ItemSize
	out := append([]byte(nil), r.Buf.Bytes[off:off+r.ItemSize]...)
	r.RIdx = (r.RIdx + 1) % uint16(r.MaxItems)
	return out, true
}

// IoctlReq is one H2D control submit IOCTL request (40 bytes).
type IoctlReq struct {
	IfIdx     uint8
	Cmd       uint32
	TransID   uint16
	InputLen  uint16
	OutputLen uint16
	BufAddr   uint64
}

// Marshal encodes IoctlReq as Linux's msgbuf_ioctl_req_hdr.
// request_id is 0xFFFE. The cmd is at byte 8 and the buffer address at byte 24.
func (q IoctlReq) Marshal() []byte {
	b := make([]byte, H2DCtrlItemSize)
	b[0] = MsgIoctlReq
	b[1] = q.IfIdx
	binary.LittleEndian.PutUint32(b[4:], IoctlReqPktID)
	binary.LittleEndian.PutUint32(b[8:], q.Cmd)
	binary.LittleEndian.PutUint16(b[12:], q.TransID)
	binary.LittleEndian.PutUint16(b[14:], q.InputLen)
	binary.LittleEndian.PutUint16(b[16:], q.OutputLen)
	binary.LittleEndian.PutUint64(b[24:], q.BufAddr)
	return b
}

// IoctlResp is one D2H IOCTL_CMPLT item. The response bytes are not in the
// item: RequestID names the posted buffer that holds them.
type IoctlResp struct {
	RequestID uint32
	Status    int16
	RespLen   uint16
	TransID   uint16
	Cmd       uint32
}

// ParseIoctlResp decodes a D2H control completion of type IOCTL_CMPLT (0x0c).
func ParseIoctlResp(b []byte) (IoctlResp, error) {
	if len(b) < D2HCtrlItemSize {
		return IoctlResp{}, errors.New("brcmfmac: short ioctl response")
	}
	if b[0] != MsgIoctlCmplt {
		return IoctlResp{}, fmt.Errorf("brcmfmac: unexpected msg type %#x", b[0])
	}
	return IoctlResp{
		RequestID: binary.LittleEndian.Uint32(b[4:]),
		Status:    int16(binary.LittleEndian.Uint16(b[8:])),
		RespLen:   binary.LittleEndian.Uint16(b[12:]),
		TransID:   binary.LittleEndian.Uint16(b[14:]),
		Cmd:       binary.LittleEndian.Uint32(b[16:]),
	}, nil
}

// ctrlPostItem is an IOCTLRESP_BUF_POST or EVENT_BUF_POST (40 bytes).
func ctrlPostItem(kind uint8, pktid uint32, addr uint64, n uint16) []byte {
	b := make([]byte, H2DCtrlItemSize)
	b[0] = kind
	binary.LittleEndian.PutUint32(b[4:], pktid)
	binary.LittleEndian.PutUint16(b[8:], n)
	binary.LittleEndian.PutUint64(b[16:], addr)
	return b
}

// rxPostItem is an RXBUF_POST (32 bytes). The buffer address is at byte 24.
func rxPostItem(pktid uint32, addr uint64, n uint16) []byte {
	b := make([]byte, H2DRxPostSize)
	b[0] = MsgRxBufPost
	binary.LittleEndian.PutUint32(b[4:], pktid)
	binary.LittleEndian.PutUint16(b[10:], n)
	binary.LittleEndian.PutUint64(b[24:], addr)
	return b
}

// txPostItem is a TX_POST (48 bytes). request_id is pktid+1, as Linux sends it.
// data is the frame after the 14-byte Ethernet header; the header is copied
// into the item and is not part of the DMA buffer.
func txPostItem(pktid uint32, ifidx uint8, frame []byte, dataAddr uint64) ([]byte, error) {
	if len(frame) < 14 {
		return nil, errors.New("brcmfmac: short ethernet frame")
	}
	b := make([]byte, TxFlowItemSize)
	b[0] = MsgTxPost
	b[1] = ifidx
	binary.LittleEndian.PutUint32(b[4:], pktid+1)
	copy(b[8:22], frame[:14])
	b[22] = 0x01 // 802.3
	b[23] = 1    // one segment
	binary.LittleEndian.PutUint64(b[32:], dataAddr)
	binary.LittleEndian.PutUint16(b[42:], uint16(len(frame)-14))
	return b, nil
}

// flowCreateItem asks the firmware to open one TX flow ring.
func flowCreateItem(flowid uint16, sa, da [6]byte, items, itemLen uint16, addr uint64) []byte {
	b := make([]byte, H2DCtrlItemSize)
	b[0] = MsgFlowCreate
	copy(b[8:14], da[:])
	copy(b[14:20], sa[:])
	binary.LittleEndian.PutUint16(b[22:], flowid+2) // ring id starts at 2
	binary.LittleEndian.PutUint16(b[28:], items)
	binary.LittleEndian.PutUint16(b[30:], itemLen)
	binary.LittleEndian.PutUint64(b[32:], addr)
	return b
}
