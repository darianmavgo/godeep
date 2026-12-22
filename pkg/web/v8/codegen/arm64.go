// Package codegen implements pure-Go, zero-unsafe ARM64 (Apple Silicon) and
// AMD64 machine code emitters and disassemblers for lowering Turboshaft SSA
// graphs to native machine instructions.
package codegen

import (
	"encoding/binary"
	"fmt"
	"strings"

	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/turboshaft"
)

// MachineCode holds encoded native machine instructions and disassembly.
type MachineCode struct {
	Arch  string // "arm64" or "amd64"
	Bytes []byte
	Words []uint32 // populated for fixed-width ARM64
	Asm   []string // human-readable instruction listing
}

// Disassemble returns the formatted native assembly listing.
func (mc *MachineCode) Disassemble() string {
	var b strings.Builder
	fmt.Fprintf(&b, "; %s machine code (%d bytes)\n", mc.Arch, len(mc.Bytes))
	for i, line := range mc.Asm {
		fmt.Fprintf(&b, "  %04x: %s\n", i*4, line)
	}
	return b.String()
}

// ARM64 instruction encoders (AArch64 little-endian 32-bit words).
const (
	arm64RET = uint32(0xD65F03C0)
	arm64NOP = uint32(0xD503201F)
)

func encARM64MovzW(rd uint32, imm16 uint16) uint32 {
	// MOVZ Wd, #imm16: 010100101 00 imm16[15:0] rd[4:0]
	return 0x52800000 | (uint32(imm16) << 5) | (rd & 31)
}

func encARM64AddsW(rd, rn, rm uint32) uint32 {
	// ADDS Wd, Wn, Wm (32-bit add setting overflow V flag)
	return 0x2B000000 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64SubsW(rd, rn, rm uint32) uint32 {
	// SUBS Wd, Wn, Wm (32-bit sub setting overflow V flag)
	return 0x6B000000 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64MulW(rd, rn, rm uint32) uint32 {
	// MUL Wd, Wn, Wm (MADD Wd, Wn, Wm, WZR)
	return 0x1B007C00 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64AddsImmW(rd, rn uint32, imm12 uint16) uint32 {
	// ADDS Wd, Wn, #imm12
	return 0x31000000 | ((uint32(imm12) & 0xFFF) << 10) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64CmpW(rn, rm uint32) uint32 {
	// CMP Wn, Wm (SUBS WZR, Wn, Wm)
	return encARM64SubsW(31, rn, rm)
}

func encARM64B(imm26 int32) uint32 {
	// B #offset
	return 0x14000000 | (uint32(imm26) & 0x03FFFFFF)
}

func encARM64BCond(cond uint32, imm19 int32) uint32 {
	// B.<cond> #offset (cond: 0x6=VS overflow, 0xB=LT, 0xD=LE, 0x0=EQ)
	return 0x54000000 | ((uint32(imm19) & 0x7FFFF) << 5) | (cond & 0xF)
}

// LowerTurboshaftARM64 lowers a Turboshaft SSA Graph into real AArch64 machine
// instructions targeting Apple Silicon (M1 Pro / board/applem1).
func LowerTurboshaftARM64(g *turboshaft.Graph) *MachineCode {
	mc := &MachineCode{Arch: "arm64"}
	emit := func(w uint32, text string) {
		mc.Words = append(mc.Words, w)
		mc.Asm = append(mc.Asm, text)
	}

	reg := func(r int) uint32 {
		// Map virtual regs into caller-saved ARM64 registers W0..W15.
		return uint32(r % 16)
	}

	blockOffset := make(map[int]int)
	type patch struct {
		wordIdx int
		target  int
		cond    int // -1 for unconditional B
	}
	var patches []patch

	for _, blk := range g.Blocks {
		blockOffset[blk.ID] = len(mc.Words)
		for _, n := range blk.Nodes {
			rd := reg(n.Reg)
			switch n.Op {
			case maglev.OpNop:
			case maglev.OpConstInt32:
				emit(encARM64MovzW(rd, uint16(n.Imm)), fmt.Sprintf("movz w%d, #%d", rd, uint16(n.Imm)))
			case maglev.OpInt32AddWithOverflow:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64AddsW(rd, rn, rm), fmt.Sprintf("adds w%d, w%d, w%d", rd, rn, rm))
				emit(encARM64BCond(0x6, 0), "b.vs deopt_trampoline")
			case maglev.OpInt32SubWithOverflow:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64SubsW(rd, rn, rm), fmt.Sprintf("subs w%d, w%d, w%d", rd, rn, rm))
				emit(encARM64BCond(0x6, 0), "b.vs deopt_trampoline")
			case maglev.OpInt32MulWithOverflow:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64MulW(rd, rn, rm), fmt.Sprintf("mul w%d, w%d, w%d", rd, rn, rm))
			case maglev.OpInt32AddImmWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				emit(encARM64AddsImmW(rd, rn, uint16(n.Imm)), fmt.Sprintf("adds w%d, w%d, #%d", rd, rn, uint16(n.Imm)))
				emit(encARM64BCond(0x6, 0), "b.vs deopt_trampoline")
			case maglev.OpInt32LessThan, maglev.OpInt32LessEqual, maglev.OpInt32Equal:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64CmpW(rn, rm), fmt.Sprintf("cmp w%d, w%d", rn, rm))
			case maglev.OpJump, maglev.OpJumpLoop:
				idx := len(mc.Words)
				emit(encARM64B(0), fmt.Sprintf("b B%d", n.TrueBlock))
				patches = append(patches, patch{wordIdx: idx, target: n.TrueBlock, cond: -1})
			case maglev.OpBranchIfTrue:
				idx := len(mc.Words)
				emit(encARM64BCond(0xB, 0), fmt.Sprintf("b.lt B%d", n.TrueBlock))
				patches = append(patches, patch{wordIdx: idx, target: n.TrueBlock, cond: 0xB})
				idx2 := len(mc.Words)
				emit(encARM64B(0), fmt.Sprintf("b B%d", n.FalseBlock))
				patches = append(patches, patch{wordIdx: idx2, target: n.FalseBlock, cond: -1})
			case maglev.OpReturn:
				emit(arm64RET, "ret")
			default:
				emit(arm64NOP, fmt.Sprintf("nop ; op=%d", n.Op))
			}
		}
	}

	for _, p := range patches {
		if targetOff, ok := blockOffset[p.target]; ok {
			rel := int32(targetOff - p.wordIdx)
			if p.cond < 0 {
				mc.Words[p.wordIdx] = encARM64B(rel)
			} else {
				mc.Words[p.wordIdx] = encARM64BCond(uint32(p.cond), rel)
			}
		}
	}

	mc.Bytes = make([]byte, len(mc.Words)*4)
	for i, w := range mc.Words {
		binary.LittleEndian.PutUint32(mc.Bytes[i*4:], w)
	}
	return mc
}
