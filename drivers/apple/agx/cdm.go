package agx

import (
	"encoding/binary"
	"fmt"
)

// AGX G13 Compute Data Master (CDM), Unified Shader Core (USC) pipeline words,
// and minimal G13 ISA compute shader encoders.
//
// Encodings ported from Mesa's src/asahi/genxml/cmdbuf.xml,
// src/asahi/genxml/agx_pack_header.h, src/asahi/libagx/libagx_dgc.h,
// src/asahi/compiler/agx_opcodes.py, and src/asahi/compiler/agx_pack.c (MIT).

// toGroups implements Mesa's __gen_to_groups (agx_pack_header.h:66-83):
// 0 is unclamped to 1, values round up to multiples of groupSize, and the max
// count (1<<bits) encodes as 0.
func toGroups(value, groupSize, bits uint32) uint32 {
	if value == 0 {
		return 1
	}
	groups := (value + groupSize - 1) / groupSize
	if groups == 1<<bits {
		return 0
	}
	return groups
}

// USC control tags (Mesa: cmdbuf.xml enum "USC Control").
const (
	uscTagShader      = 0x0d
	uscTagUniform     = 0x1d
	uscTagShared      = 0x4d
	uscTagNoPreshader = 0x88
	uscTagRegisters   = 0x8d

	uscSharedLayoutVertexCompute = 0x24
)

// BuildUSCPipeline encodes a USC control word stream for a compute shader
// (Mesa: agx_state.c agx_build_pipeline, agx_usc.h agx_usc_shared_none).
//
// codeOff is the 32-bit offset of the shader binary from VM.ShaderBase().
// uniformVA (if uniformHalfs > 0) must be 4-byte aligned and fit in 40 bits.
// uniformHalfs is the number of 16-bit uniform half-registers (0..64).
func BuildUSCPipeline(codeOff uint32, regs uint32, uniformVA uint64, uniformHalfs uint32) ([]byte, error) {
	if uniformHalfs > 64 {
		return nil, fmt.Errorf("agx: uniformHalfs %d > 64", uniformHalfs)
	}
	if uniformHalfs > 0 && (uniformVA&3 != 0 || uniformVA >= 1<<40) {
		return nil, fmt.Errorf("agx: bad uniform buffer VA %#x", uniformVA)
	}
	if regs == 0 {
		regs = 8
	}
	var out []byte
	// 1. USC Uniform (8 bytes) when uniforms are bound at u0_u1..
	if uniformHalfs > 0 {
		w := uint64(uscTagUniform) |
			(uint64(0) << 8) | // Start (halfs) = 0
			(uint64(toGroups(uniformHalfs, 1, 6)) << 20) |
			((uniformVA >> 2) << 26)
		out = binary.LittleEndian.AppendUint64(out, w)
	}
	// 2. USC Shared (4 bytes): agx_usc_shared_none
	//    layout = Vertex/compute (0x24), bytes_per_threadgroup = 65536 -> groups(256, 8) = 0.
	shared := uint32(uscTagShared) | (uscSharedLayoutVertexCompute << 10) | (toGroups(65536, 256, 8) << 24)
	out = binary.LittleEndian.AppendUint32(out, shared)

	// 3. USC Shader (6 bytes): unk_2 = 3 (agx_state.c:2972), code = 32-bit offset.
	out = binary.LittleEndian.AppendUint16(out, uint16(uscTagShader)|(3<<10))
	out = binary.LittleEndian.AppendUint32(out, codeOff)

	// 4. USC Registers (4 bytes): register_count in groups of 8.
	regWord := uint32(uscTagRegisters) | (toGroups(regs, 8, 5) << 8)
	out = binary.LittleEndian.AppendUint32(out, regWord)

	// 5. USC No Preshader (2 bytes).
	out = binary.LittleEndian.AppendUint16(out, uscTagNoPreshader)
	return out, nil
}

// CDM block types and modes (Mesa: cmdbuf.xml).
const (
	cdmBlockLaunch    = 0
	cdmBlockTerminate = 2
	cdmBlockBarrier   = 3

	cdmModeDirect = 0
)

// BuildCDMDirect builds a Compute Data Master (CDM) direct-dispatch control
// stream: Launch + Barrier + Stream Terminate (44 bytes, Mesa: libagx_dgc.h).
//
// pipelineOff is the 64-byte-aligned 32-bit offset of the USC pipeline from
// VM.ShaderBase(). global is the total thread count (X, Y, Z), local is the
// threads per threadgroup (X, Y, Z).
func BuildCDMDirect(pipelineOff uint32, uniformHalfs uint32, global, local [3]uint32) ([]byte, error) {
	if pipelineOff&0x3f != 0 {
		return nil, fmt.Errorf("agx: USC pipeline offset %#x not 64-byte aligned", pipelineOff)
	}
	if global[0] == 0 || global[1] == 0 || global[2] == 0 {
		return nil, fmt.Errorf("agx: invalid CDM global size %v", global)
	}
	if local[0] == 0 || local[1] == 0 || local[2] == 0 {
		return nil, fmt.Errorf("agx: invalid CDM local size %v", local)
	}
	var out []byte
	// CDM Launch Word 0 (4 bytes):
	//   Uniform register count: bits 1..3, groups(64)
	//   Texture state register count: bits 4..8, groups(8) -> 0 clamps to 1
	//   Sampler state register count: bits 9..11 -> 0 (AGX_SAMPLER_STATES_0)
	//   Preshader register count: bits 12..15, groups(16) -> 0 clamps to 1
	//   Mode: bits 27..28 -> Direct (0)
	//   Block Type: bits 29..31 -> Launch (0)
	w0 := (toGroups(uniformHalfs, 64, 3) << 1) |
		(toGroups(0, 8, 5) << 4) |
		(0 << 9) |
		(toGroups(0, 16, 4) << 12) |
		(cdmModeDirect << 27) |
		(cdmBlockLaunch << 29)
	out = binary.LittleEndian.AppendUint32(out, w0)

	// CDM Launch Word 1 (4 bytes): pipeline offset (64-byte aligned; shr(6) at bit 6).
	out = binary.LittleEndian.AppendUint32(out, pipelineOff)

	// CDM Global size (12 bytes): total threads X, Y, Z.
	out = binary.LittleEndian.AppendUint32(out, global[0])
	out = binary.LittleEndian.AppendUint32(out, global[1])
	out = binary.LittleEndian.AppendUint32(out, global[2])

	// CDM Local size (12 bytes): threads per threadgroup X, Y, Z.
	out = binary.LittleEndian.AppendUint32(out, local[0])
	out = binary.LittleEndian.AppendUint32(out, local[1])
	out = binary.LittleEndian.AppendUint32(out, local[2])

	// CDM Barrier (4 bytes): flush caches cleanly before terminating (agx_cdm_barrier).
	out = binary.LittleEndian.AppendUint32(out, (cdmBlockBarrier<<29)|0x000fffff)

	// CDM Stream Terminate (8 bytes).
	out = binary.LittleEndian.AppendUint32(out, cdmBlockTerminate<<29)
	out = binary.LittleEndian.AppendUint32(out, 0)
	return out, nil
}

// --- AGX G13 ISA instruction encoders (Mesa: agx_opcodes.py, agx_pack.c) ---

const (
	agxSize16 = 0
	agxSize32 = 1
	agxSize64 = 2

	agxFormatI32 = 2

	// Special register numbers (Mesa: agx_opcodes.py SR).
	agxSRThreadPosInGridX = 80
)

// packALUDst encodes a 16/32/64-bit register destination (agx_pack.c:287).
// reg is the 16-bit half-register index (0=r0l, 2=r1l, 4=r2l...).
func packALUDst(reg uint32, size int) uint32 {
	var d uint32
	if size >= agxSize32 {
		d |= 1 << 1
	}
	if size == agxSize64 {
		d |= 1 << 2
	}
	return d | (reg << 2)
}

// packALUUniformSrc encodes a 16/32-bit uniform source (agx_pack.c:309).
// halfReg is the 16-bit uniform half-register index (0=u0l, 4=u2l...).
func packALUUniformSrc(halfReg uint32, size int) uint32 {
	v := (halfReg & 0x3f) | (1 << 8) | (((halfReg >> 6) & 3) << 10)
	if halfReg&(1<<8) != 0 {
		v |= 1 << 6
	}
	if size == agxSize32 {
		v |= 1 << 7
	}
	return v
}

// packALURegSrc encodes a 16/32/64-bit register source (agx_pack.c:318).
func packALURegSrc(halfReg uint32, size int) uint32 {
	var sizeFlag uint32
	switch size {
	case agxSize32:
		sizeFlag = 2
	case agxSize64:
		sizeFlag = 3
	}
	const hintNormal = 1
	return (halfReg & 0x3f) | (hintNormal << 6) | (sizeFlag << 8) | (((halfReg >> 6) & 3) << 10)
}

// EncodeGetSR32 encodes `get_sr r<dst/2>, sr<sr>` (4 bytes, agx_pack.c:425-504).
func EncodeGetSR32(dstHalfReg, sr uint32) []byte {
	d := packALUDst(dstHalfReg, agxSize32)
	raw := uint32(0x72) | ((d & 0xff) << 7) | ((sr & 0x3f) << 16) | ((sr >> 6) << 26)
	return binary.LittleEndian.AppendUint32(nil, raw)
}

// EncodeIAdd32UniformImm encodes `iadd r<dst/2>, u<uHalf/2>, imm8` (8 bytes).
func EncodeIAdd32UniformImm(dstHalfReg, uHalfReg, imm8 uint32) []byte {
	d := packALUDst(dstHalfReg, agxSize32)
	s0 := packALUUniformSrc(uHalfReg, agxSize32)
	s0Short := (s0 & 0x3ff) | (1 << 10) // 32-bit signed extend flag
	s0Ext := s0 >> 10
	s1Short := imm8 & 0x3f // immediate: unsigned (sxt=0)
	s1Ext := (imm8 >> 6) & 3
	ext := uint16(((d >> 8) << 12) | (s0Ext << 10) | (s1Ext << 8))
	raw := uint64(0x0e) |
		(uint64(d&0xff) << 7) |
		(uint64(s0Short) << 16) |
		(uint64(s1Short) << 28) |
		(uint64(ext) << 32) // IADD extend_offset = (8-2)*8 - 16 = 32
	return binary.LittleEndian.AppendUint64(nil, raw)
}

// EncodeIAdd32UniformReg encodes `iadd r<dst/2>, u<uHalf/2>, r<rHalf/2>` (8 bytes).
func EncodeIAdd32UniformReg(dstHalfReg, uHalfReg, rHalfReg uint32) []byte {
	d := packALUDst(dstHalfReg, agxSize32)
	s0 := packALUUniformSrc(uHalfReg, agxSize32)
	s0Short := (s0 & 0x3ff) | (1 << 10)
	s0Ext := s0 >> 10
	s1 := packALURegSrc(rHalfReg, agxSize32)
	s1Short := (s1 & 0x3ff) | (1 << 10)
	s1Ext := s1 >> 10
	ext := uint16(((d >> 8) << 12) | (s0Ext << 10) | (s1Ext << 8))
	raw := uint64(0x0e) |
		(uint64(d&0xff) << 7) |
		(uint64(s0Short) << 16) |
		(uint64(s1Short) << 28) |
		(uint64(ext) << 32)
	return binary.LittleEndian.AppendUint64(nil, raw)
}

// EncodeDeviceStore32 encodes `device_store r<val/2>, u<base/2>, r<idx/2>`
// storing a single 32-bit word (format=I32, mask=1, shift=0, coherent=true)
// at address `base + idx*4` (8 bytes, agx_pack.c:704-766).
func EncodeDeviceStore32(valHalfReg, baseUniformHalfReg, idxHalfReg uint32, scoreboard uint32) []byte {
	const (
		exact    = uint64(0x45) | (1 << 47)
		format   = uint64(agxFormatI32)
		rt       = uint64(1) // 32-bit reg
		at       = uint64(1) // uniform base
		ot       = uint64(0) // register index
		u1       = uint64(1)
		u4       = uint64(7) // coherent
		mask     = uint64(1) // 1 component (32 bits)
		longForm = uint64(1)
	)
	r := uint64(valHalfReg)
	a := uint64(baseUniformHalfReg)
	o := uint64(idxHalfReg)
	raw := exact |
		((format & 7) << 7) |
		((r & 0x3f) << 10) |
		((a & 0xf) << 16) |
		((o & 0xf) << 20) |
		(ot << 24) |
		(u1 << 26) |
		(at << 27) |
		(uint64(scoreboard&1) << 30) |
		(((o >> 4) & 0xf) << 32) |
		(((a >> 4) & 0xf) << 36) |
		(((r >> 6) & 3) << 40) |
		(u4 << 44) |
		(longForm << 47) |
		((format >> 3) << 48) |
		(rt << 49) |
		(mask << 52) |
		((o >> 8) << 56)
	return binary.LittleEndian.AppendUint64(nil, raw)
}

// EncodeWait encodes `wait <scoreboard>` (2 bytes, agx_pack.c:613-620).
func EncodeWait(scoreboard uint32) []byte {
	return binary.LittleEndian.AppendUint16(nil, uint16(0x38|((scoreboard&1)<<8)))
}

// EncodeStop encodes `stop` (2 bytes, agx_opcodes.py:381).
func EncodeStop() []byte {
	return binary.LittleEndian.AppendUint16(nil, 0x0088)
}

// appendTrapFooter appends the 8× `trap` (0x0008) footer Mesa emits after every
// shader (agx_pack.c:1230-1235).
func appendTrapFooter(code []byte) []byte {
	for range 8 {
		code = binary.LittleEndian.AppendUint16(code, 0x0008)
	}
	return code
}

func buildShaderNop() []byte {
	return appendTrapFooter(EncodeStop())
}

// buildShaderFill32: dst[tid] = value.
// Uniforms (12 bytes = 6 half-regs): u0_u1 = dstVA (uint64), u2 = value (uint32).
func buildShaderFill32() []byte {
	var code []byte
	code = append(code, EncodeGetSR32(0, agxSRThreadPosInGridX)...) // r0 = thread_position_in_grid.x
	code = append(code, EncodeIAdd32UniformImm(2, 4, 0)...)         // r1 = u2 + 0
	code = append(code, EncodeDeviceStore32(2, 0, 0, 0)...)         // *(uint32*)(u0_u1 + r0*4) = r1
	code = append(code, EncodeWait(0)...)                           // wait scoreboard 0
	code = append(code, EncodeStop()...)
	return appendTrapFooter(code)
}

// buildShaderSeq32: dst[tid] = baseVal + tid.
// Uniforms (12 bytes = 6 half-regs): u0_u1 = dstVA (uint64), u2 = baseVal (uint32).
func buildShaderSeq32() []byte {
	var code []byte
	code = append(code, EncodeGetSR32(0, agxSRThreadPosInGridX)...) // r0 = thread_position_in_grid.x
	code = append(code, EncodeIAdd32UniformReg(2, 4, 0)...)         // r1 = u2 + r0
	code = append(code, EncodeDeviceStore32(2, 0, 0, 0)...)         // *(uint32*)(u0_u1 + r0*4) = r1
	code = append(code, EncodeWait(0)...)                           // wait scoreboard 0
	code = append(code, EncodeStop()...)
	return appendTrapFooter(code)
}
