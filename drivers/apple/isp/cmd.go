package isp

import "encoding/binary"

// Opcodes and layouts are Asahi's isp-cmd.h. The opcode sits in the high
// half of the first little-endian u64. Structs are packed: a u8 pair is
// not followed by padding before the next u64 (see cmdPMP).

const (
	opStart          = 0x0000
	opPrintEnable    = 0x0004
	opSetPMU         = 0x0011
	opPMP            = 0x001c
	opFlicker        = 0x0024
	opSuspend        = 0x0021
	opChStart        = 0x0100
	opChStop         = 0x0101
	opChBufferReturn = 0x0104
	opChConfigSelect = 0x0107
	opChInfo         = 0x010d
	opChSetFile      = 0x0111
	opChRecycleMode  = 0x010e
	opChRecycleStart = 0x010f
	opChSIFFormat    = 0x0115
	opChPoolConfig   = 0x0117
	opChSBS          = 0x013b
	opChAEStable     = 0x021a
	opChAEToStable   = 0x0229
	opChAERateMax    = 0x0208
	opChAERateMin    = 0x020a
	opSetDSID        = 0x3205
	opChCrop         = 0x0801
	opChCNR          = 0x0a2f
	opChMBNR         = 0x0a3a
	opChOutput       = 0x0b01
	opChPreview      = 0x0b0d
	opAEScene        = 0x820e
	opAEMeter        = 0x8206
	opTemporalStart  = 0x0c100
	opMotionStart    = 0x0c102
	opTemporalEnable = 0x0c113

	poolMeta        = 0
	poolMetaCapture = 8
	poolRendered    = 1
	colorRec709     = 1
	fmtYUV2         = 0
	recycleEmpty    = 1
	mbnrEnable      = 1
	frameRateMax    = 7680 // ISP_FRAME_RATE_DEN
	frameRateMin    = 3840 // ISP_FRAME_RATE_DEN2
	maxPoolBuffers  = 16

	planeFlag = 0x40000000
)

func opcode(code uint32) uint64 { return uint64(code) << 32 }

func put64(b []byte, off int, v uint64) { binary.LittleEndian.PutUint64(b[off:], v) }
func put32(b []byte, off int, v uint32) { binary.LittleEndian.PutUint32(b[off:], v) }
func put16(b []byte, off int, v uint16) { binary.LittleEndian.PutUint16(b[off:], v) }

func cmdOp(op uint32) []byte {
	b := make([]byte, 8)
	put64(b, 0, opcode(op))
	return b
}

func cmdOpU32(op uint32, v uint32, n int) []byte {
	b := make([]byte, n)
	put64(b, 0, opcode(op))
	put32(b, 8, v)
	return b
}

func cmdOpChan(op, ch uint32, n int) []byte {
	b := make([]byte, n)
	put64(b, 0, opcode(op))
	put32(b, 8, ch)
	return b
}

func cmdOpChanU32(op, ch, v uint32, n int) []byte {
	b := make([]byte, n)
	put64(b, 0, opcode(op))
	put32(b, 8, ch)
	put32(b, 12, v)
	return b
}

// infoSize is CH_INFO_GET's size, asked and answered.
const infoSize = 0x118

func cmdInfo(ch uint32) []byte {
	b := make([]byte, infoSize)
	put64(b, 0, opcode(opChInfo))
	put32(b, 8, ch)
	return b
}

// cmdSetFile loads a calibration setfile, in the 64-bit form firmware 13.5
// and later take (this Mac's; Asahi's isp_cmd_ch_set_file_load).
func cmdSetFile(ch uint32, addr uint64, size uint32) []byte {
	b := make([]byte, 0x18)
	put64(b, 0, opcode(opChSetFile))
	put32(b, 8, ch)
	put64(b, 12, addr)
	put32(b, 20, size)
	return b
}

func cmdPMU(base uint64) []byte {
	b := make([]byte, 0x10)
	put64(b, 0, opcode(opSetPMU))
	put64(b, 8, base)
	return b
}

func cmdDSID(base uint64, span uint32) []byte {
	b := make([]byte, 0x14)
	put64(b, 0, opcode(opSetDSID))
	put64(b, 8, base)
	put32(b, 16, span)
	return b
}

// cmdPMP is struct cmd_pmp_ctrl_set (0x30, packed). bandwidth_scratch
// starts at byte 28, immediately after the clock bit fields.
func cmdPMP(c Chip) []byte {
	b := make([]byte, 0x30)
	put64(b, 0, opcode(opPMP))
	put64(b, 8, c.ClockScratch)
	put64(b, 16, c.ClockBase)
	b[24] = c.ClockBit
	b[25] = c.ClockSize
	put64(b, 28, c.BandwidthScratch)
	put64(b, 36, c.BandwidthBase)
	b[44] = c.BandwidthBit
	b[45] = c.BandwidthSize
	return b
}

func cmdCrop(ch uint32, p Preset) []byte {
	b := make([]byte, 0x1c)
	put64(b, 0, opcode(opChCrop))
	put32(b, 8, ch)
	put32(b, 12, p.CropX)
	put32(b, 16, p.CropY)
	put32(b, 20, p.CropW)
	put32(b, 24, p.CropH)
	return b
}

func cmdOutput(ch, width, height uint32, stride0, stride1 uint32) []byte {
	b := make([]byte, 0x38)
	put64(b, 0, opcode(opChOutput))
	put32(b, 8, ch)
	put32(b, 12, width)
	put32(b, 16, height)
	put32(b, 20, colorRec709)
	put32(b, 24, fmtYUV2)
	put32(b, 28, stride0)
	put32(b, 32, stride1)
	put32(b, 44, height)
	put32(b, 52, width)
	return b
}

func cmdMBNR(ch uint32) []byte {
	b := make([]byte, 0x18)
	put64(b, 0, opcode(opChMBNR))
	put32(b, 8, ch)
	put32(b, 16, mbnrEnable)
	put32(b, 20, 1)
	return b
}

func cmdSIF(ch uint32) []byte {
	b := make([]byte, 0x14)
	put64(b, 0, opcode(opChSIFFormat))
	put32(b, 8, ch)
	b[12] = 3
	b[13] = 1
	return b
}

func cmdTemporal(ch, filter uint32) []byte {
	b := make([]byte, 0x14)
	put64(b, 0, opcode(opTemporalStart))
	put32(b, 8, ch)
	put32(b, 12, 1)
	put32(b, 16, filter)
	return b
}

func cmdAEScene(ch uint32) []byte {
	b := make([]byte, 0x24)
	put64(b, 0, opcode(opAEScene))
	put32(b, 8, ch)
	put32(b, 12, 0xb8)
	put32(b, 16, 0x2000200)
	put32(b, 20, 0x280800)
	put32(b, 24, 0xe10028)
	put32(b, 28, 0xa0399)
	put32(b, 32, 0x3cc02cc)
	return b
}

func cmdPool(ch uint32, kind uint16, count uint16, meta int) []byte {
	b := make([]byte, 0x9c)
	put64(b, 0, opcode(opChPoolConfig))
	put32(b, 8, ch)
	put16(b, 12, kind)
	put16(b, 14, count)
	put32(b, 16, uint32(meta))
	put32(b, 20, uint32(meta))
	put32(b, 0x94, 1) // data_blocks
	return b
}
