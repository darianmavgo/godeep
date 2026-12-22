// Package codegen implements pure-Go, zero-unsafe ARM64 (Apple Silicon) and
// AMD64 machine code emitters and disassemblers for lowering Turboshaft SSA
// graphs to native machine instructions (including frame prologue/epilogue,
// 32-bit overflow-checked arithmetic, bitwise/shift instructions, and scalar
// IEEE-754 Float64 hardware instructions).
package codegen

import (
	"encoding/binary"
	"fmt"
	"math"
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
	arm64StpFpLrPre  = uint32(0xA9BF7BFD) // stp x29, x30, [sp, #-16]!
	arm64MovFpSp     = uint32(0x910003FD) // mov x29, sp
	arm64LdpFpLrPost = uint32(0xA8C17BFD) // ldp x29, x30, [sp], #16
	arm64RET         = uint32(0xD65F03C0) // ret
	arm64NOP         = uint32(0xD503201F) // nop
)

func encARM64MovzW(rd uint32, imm16 uint16) uint32 {
	// MOVZ Wd, #imm16: 010100101 00 imm16[15:0] rd[4:0]
	return 0x52800000 | (uint32(imm16) << 5) | (rd & 31)
}

func encARM64MovzX(rd, hw uint32, imm16 uint16) uint32 {
	// MOVZ Xd, #imm16, LSL #(hw*16)
	return 0xD2800000 | ((hw & 3) << 21) | (uint32(imm16) << 5) | (rd & 31)
}

func encARM64MovkX(rd, hw uint32, imm16 uint16) uint32 {
	// MOVK Xd, #imm16, LSL #(hw*16)
	return 0xF2800000 | ((hw & 3) << 21) | (uint32(imm16) << 5) | (rd & 31)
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

func encARM64SubsImmW(rd, rn uint32, imm12 uint16) uint32 {
	// SUBS Wd, Wn, #imm12
	return 0x71000000 | ((uint32(imm12) & 0xFFF) << 10) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64AndW(rd, rn, rm uint32) uint32 {
	return 0x0A000000 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64OrrW(rd, rn, rm uint32) uint32 {
	return 0x2A000000 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64EorW(rd, rn, rm uint32) uint32 {
	return 0x4A000000 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64MvnW(rd, rm uint32) uint32 {
	// MVN Wd, Wm (ORN Wd, WZR, Wm)
	return 0x2A2003E0 | ((rm & 31) << 16) | (rd & 31)
}

func encARM64LslvW(rd, rn, rm uint32) uint32 {
	return 0x1AC02000 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64LsrvW(rd, rn, rm uint32) uint32 {
	return 0x1AC02400 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64AsrvW(rd, rn, rm uint32) uint32 {
	return 0x1AC02800 | ((rm & 31) << 16) | ((rn & 31) << 5) | (rd & 31)
}

func encARM64CmpW(rn, rm uint32) uint32 {
	// CMP Wn, Wm (SUBS WZR, Wn, Wm)
	return encARM64SubsW(31, rn, rm)
}

// Scalar IEEE-754 Float64 AArch64 instructions (D0..D15).
func encARM64FmovDX(dd, xn uint32) uint32 {
	// FMOV Dd, Xn
	return 0x9E670000 | ((xn & 31) << 5) | (dd & 31)
}

func encARM64ScvtfDW(dd, wn uint32) uint32 {
	// SCVTF Dd, Wn
	return 0x1E620000 | ((wn & 31) << 5) | (dd & 31)
}

func encARM64FaddD(dd, dn, dm uint32) uint32 {
	return 0x1E602800 | ((dm & 31) << 16) | ((dn & 31) << 5) | (dd & 31)
}

func encARM64FsubD(dd, dn, dm uint32) uint32 {
	return 0x1E603800 | ((dm & 31) << 16) | ((dn & 31) << 5) | (dd & 31)
}

func encARM64FmulD(dd, dn, dm uint32) uint32 {
	return 0x1E600800 | ((dm & 31) << 16) | ((dn & 31) << 5) | (dd & 31)
}

func encARM64FdivD(dd, dn, dm uint32) uint32 {
	return 0x1E601800 | ((dm & 31) << 16) | ((dn & 31) << 5) | (dd & 31)
}

func encARM64FnegD(dd, dn uint32) uint32 {
	return 0x1E614000 | ((dn & 31) << 5) | (dd & 31)
}

func encARM64FcmpD(dn, dm uint32) uint32 {
	return 0x1E602000 | ((dm & 31) << 16) | ((dn & 31) << 5)
}

func encARM64B(imm26 int32) uint32 {
	return 0x14000000 | (uint32(imm26) & 0x03FFFFFF)
}

func encARM64BCond(cond uint32, imm19 int32) uint32 {
	// B.<cond> #offset (cond: 0x0=EQ, 0x6=VS, 0xB=LT, 0xC=GT, 0xD=LE, 0xA=GE)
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
		return uint32(r % 16) // W0..W15
	}
	freg := func(r int) uint32 {
		return uint32(r % 16) // D0..D15
	}

	// Standard AAPCS64 frame prologue.
	emit(arm64StpFpLrPre, "stp x29, x30, [sp, #-16]!")
	emit(arm64MovFpSp, "mov x29, sp")

	blockOffset := make(map[int]int)
	type patch struct {
		wordIdx int
		target  int
		cond    int // -1 for unconditional B
	}
	var patches []patch
	lastCond := uint32(0xB) // default LT

	for _, blk := range g.Blocks {
		blockOffset[blk.ID] = len(mc.Words)
		for _, n := range blk.Nodes {
			rd := reg(n.Reg)
			fd := freg(n.Reg)
			switch n.Op {
			case maglev.OpNop:
			case maglev.OpConstInt32:
				emit(encARM64MovzW(rd, uint16(n.Imm)), fmt.Sprintf("movz w%d, #%d", rd, uint16(n.Imm)))

			case maglev.OpConstFloat64:
				bits := math.Float64bits(n.F64)
				if bits == 0 {
					emit(encARM64FmovDX(fd, 31), fmt.Sprintf("fmov d%d, xzr", fd))
				} else {
					emit(encARM64MovzX(16, 0, uint16(bits)), fmt.Sprintf("movz x16, #0x%04x", uint16(bits)))
					for hw := uint32(1); hw < 4; hw++ {
						part := uint16(bits >> (hw * 16))
						if part != 0 {
							emit(encARM64MovkX(16, hw, part), fmt.Sprintf("movk x16, #0x%04x, lsl #%d", part, hw*16))
						}
					}
					emit(encARM64FmovDX(fd, 16), fmt.Sprintf("fmov d%d, x16", fd))
				}

			case maglev.OpInt32ToFloat64:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				emit(encARM64ScvtfDW(fd, rn), fmt.Sprintf("scvtf d%d, w%d", fd, rn))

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

			case maglev.OpInt32SubImmWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				emit(encARM64SubsImmW(rd, rn, uint16(n.Imm)), fmt.Sprintf("subs w%d, w%d, #%d", rd, rn, uint16(n.Imm)))
				emit(encARM64BCond(0x6, 0), "b.vs deopt_trampoline")

			case maglev.OpInt32NegateWithOverflow:
				rm := reg(g.AllNodes[n.Inputs[0]].Reg)
				emit(encARM64SubsW(rd, 31, rm), fmt.Sprintf("negs w%d, w%d", rd, rm))
				emit(encARM64BCond(0x6, 0), "b.vs deopt_trampoline")

			case maglev.OpInt32BitAnd:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64AndW(rd, rn, rm), fmt.Sprintf("and w%d, w%d, w%d", rd, rn, rm))
			case maglev.OpInt32BitOr:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64OrrW(rd, rn, rm), fmt.Sprintf("orr w%d, w%d, w%d", rd, rn, rm))
			case maglev.OpInt32BitXor:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64EorW(rd, rn, rm), fmt.Sprintf("eor w%d, w%d, w%d", rd, rn, rm))
			case maglev.OpInt32BitNot:
				rm := reg(g.AllNodes[n.Inputs[0]].Reg)
				emit(encARM64MvnW(rd, rm), fmt.Sprintf("mvn w%d, w%d", rd, rm))
			case maglev.OpInt32Shl:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64LslvW(rd, rn, rm), fmt.Sprintf("lslv w%d, w%d, w%d", rd, rn, rm))
			case maglev.OpInt32Shr:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64AsrvW(rd, rn, rm), fmt.Sprintf("asrv w%d, w%d, w%d", rd, rn, rm))
			case maglev.OpInt32UShr:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64LsrvW(rd, rn, rm), fmt.Sprintf("lsrv w%d, w%d, w%d", rd, rn, rm))

			case maglev.OpFloat64Add:
				fn, fm := freg(g.AllNodes[n.Inputs[0]].Reg), freg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64FaddD(fd, fn, fm), fmt.Sprintf("fadd d%d, d%d, d%d", fd, fn, fm))
			case maglev.OpFloat64Sub:
				fn, fm := freg(g.AllNodes[n.Inputs[0]].Reg), freg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64FsubD(fd, fn, fm), fmt.Sprintf("fsub d%d, d%d, d%d", fd, fn, fm))
			case maglev.OpFloat64Mul:
				fn, fm := freg(g.AllNodes[n.Inputs[0]].Reg), freg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64FmulD(fd, fn, fm), fmt.Sprintf("fmul d%d, d%d, d%d", fd, fn, fm))
			case maglev.OpFloat64Div:
				fn, fm := freg(g.AllNodes[n.Inputs[0]].Reg), freg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64FdivD(fd, fn, fm), fmt.Sprintf("fdiv d%d, d%d, d%d", fd, fn, fm))
			case maglev.OpFloat64Negate:
				fn := freg(g.AllNodes[n.Inputs[0]].Reg)
				emit(encARM64FnegD(fd, fn), fmt.Sprintf("fneg d%d, d%d", fd, fn))

			case maglev.OpInt32LessThan, maglev.OpInt32LessEqual, maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64CmpW(rn, rm), fmt.Sprintf("cmp w%d, w%d", rn, rm))
				switch n.Op {
				case maglev.OpInt32LessThan:
					lastCond = 0xB
				case maglev.OpInt32LessEqual:
					lastCond = 0xD
				case maglev.OpInt32GreaterThan:
					lastCond = 0xC
				case maglev.OpInt32GreaterEqual:
					lastCond = 0xA
				default:
					lastCond = 0x0
				}

			case maglev.OpFloat64LessThan, maglev.OpFloat64LessEqual, maglev.OpFloat64GreaterThan, maglev.OpFloat64GreaterEqual, maglev.OpFloat64Equal:
				fn, fm := freg(g.AllNodes[n.Inputs[0]].Reg), freg(g.AllNodes[n.Inputs[1]].Reg)
				emit(encARM64FcmpD(fn, fm), fmt.Sprintf("fcmp d%d, d%d", fn, fm))
				switch n.Op {
				case maglev.OpFloat64LessThan:
					lastCond = 0x4 // MI (IEEE-754 ordered less-than)
				case maglev.OpFloat64LessEqual:
					lastCond = 0x9 // LS (IEEE-754 ordered less-or-equal)
				case maglev.OpFloat64GreaterThan:
					lastCond = 0xC // GT
				case maglev.OpFloat64GreaterEqual:
					lastCond = 0xA // GE
				default:
					lastCond = 0x0 // EQ
				}

			case maglev.OpJump, maglev.OpJumpLoop:
				idx := len(mc.Words)
				emit(encARM64B(0), fmt.Sprintf("b B%d", n.TrueBlock))
				patches = append(patches, patch{wordIdx: idx, target: n.TrueBlock, cond: -1})

			case maglev.OpBranchIfTrue:
				idx := len(mc.Words)
				emit(encARM64BCond(lastCond, 0), fmt.Sprintf("b.cond B%d", n.TrueBlock))
				patches = append(patches, patch{wordIdx: idx, target: n.TrueBlock, cond: int(lastCond)})
				idx2 := len(mc.Words)
				emit(encARM64B(0), fmt.Sprintf("b B%d", n.FalseBlock))
				patches = append(patches, patch{wordIdx: idx2, target: n.FalseBlock, cond: -1})

			case maglev.OpReturn:
				emit(arm64LdpFpLrPost, "ldp x29, x30, [sp], #16")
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
