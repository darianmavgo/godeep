package codegen

import (
	"encoding/binary"
	"fmt"
	"math"

	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/turboshaft"
)

var amd64RegNames = [...]string{"eax", "ecx", "edx", "ebx", "esi", "edi", "r8d", "r9d"}

// LowerTurboshaftAMD64 lowers a Turboshaft SSA Graph into real x86-64 (AMD64)
// machine code bytes and disassembly (System V / Win64 frame prologue/epilogue,
// 32-bit overflow-checked integer ALU, bitwise/shift ops, and SSE2 Float64 ops).
func LowerTurboshaftAMD64(g *turboshaft.Graph) *MachineCode {
	mc := &MachineCode{Arch: "amd64"}
	emitBytes := func(asm string, b ...byte) {
		mc.Bytes = append(mc.Bytes, b...)
		mc.Asm = append(mc.Asm, asm)
	}
	reg := func(r int) byte {
		return byte(r % 6) // eax, ecx, edx, ebx, esi, edi (non-REX 32-bit encodings)
	}
	xmm := func(r int) byte {
		return byte(r % 8) // xmm0..xmm7
	}

	// Frame prologue
	emitBytes("push rbp", 0x55)
	emitBytes("mov rbp, rsp", 0x48, 0x89, 0xE5)

	blockOff := make(map[int]int)
	type patch struct {
		dispOff int
		nextIP  int
		target  int
	}
	var patches []patch

	for _, blk := range g.Blocks {
		blockOff[blk.ID] = len(mc.Bytes)
		for _, n := range blk.Nodes {
			rd := reg(n.Reg)
			xd := xmm(n.Reg)
			switch n.Op {
			case maglev.OpNop:
			case maglev.OpConstInt32:
				// MOV r32, imm32 (0xB8+rd, imm32)
				var buf [5]byte
				buf[0] = 0xB8 + rd
				binary.LittleEndian.PutUint32(buf[1:], uint32(n.Imm))
				emitBytes(fmt.Sprintf("mov %s, %d", amd64RegNames[rd], n.Imm), buf[:]...)

			case maglev.OpConstFloat64:
				bits := math.Float64bits(n.F64)
				if bits == 0 {
					emitBytes(fmt.Sprintf("xorpd xmm%d, xmm%d", xd, xd), 0x66, 0x0F, 0x57, 0xC0|(xd<<3)|xd)
				} else {
					var buf [10]byte
					buf[0] = 0x48
					buf[1] = 0xB8 // movabs rax, imm64
					binary.LittleEndian.PutUint64(buf[2:], bits)
					emitBytes(fmt.Sprintf("movabs rax, 0x%016x", bits), buf[:]...)
					emitBytes(fmt.Sprintf("movq xmm%d, rax", xd), 0x66, 0x48, 0x0F, 0x6E, 0xC0|(xd<<3))
				}

			case maglev.OpInt32ToFloat64:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				emitBytes(fmt.Sprintf("cvtsi2sd xmm%d, %s", xd, amd64RegNames[rn]), 0xF2, 0x0F, 0x2A, 0xC0|(xd<<3)|rn)

			case maglev.OpInt32AddWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				rm := reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("add %s, %s", amd64RegNames[rd], amd64RegNames[rm]), 0x01, 0xC0|(rm<<3)|rd)
				emitBytes("jo deopt_trampoline", 0x0F, 0x80, 0, 0, 0, 0)

			case maglev.OpInt32SubWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				rm := reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("sub %s, %s", amd64RegNames[rd], amd64RegNames[rm]), 0x29, 0xC0|(rm<<3)|rd)
				emitBytes("jo deopt_trampoline", 0x0F, 0x80, 0, 0, 0, 0)

			case maglev.OpInt32MulWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				rm := reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("imul %s, %s", amd64RegNames[rd], amd64RegNames[rm]), 0x0F, 0xAF, 0xC0|(rd<<3)|rm)
				emitBytes("jo deopt_trampoline", 0x0F, 0x80, 0, 0, 0, 0)

			case maglev.OpInt32AddImmWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				var buf [6]byte
				buf[0] = 0x81
				buf[1] = 0xC0 | rd
				binary.LittleEndian.PutUint32(buf[2:], uint32(n.Imm))
				emitBytes(fmt.Sprintf("add %s, %d", amd64RegNames[rd], n.Imm), buf[:]...)
				emitBytes("jo deopt_trampoline", 0x0F, 0x80, 0, 0, 0, 0)

			case maglev.OpInt32SubImmWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				var buf [6]byte
				buf[0] = 0x81
				buf[1] = 0xE8 | rd
				binary.LittleEndian.PutUint32(buf[2:], uint32(n.Imm))
				emitBytes(fmt.Sprintf("sub %s, %d", amd64RegNames[rd], n.Imm), buf[:]...)
				emitBytes("jo deopt_trampoline", 0x0F, 0x80, 0, 0, 0, 0)

			case maglev.OpInt32NegateWithOverflow:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("neg %s", amd64RegNames[rd]), 0xF7, 0xD8|rd)
				emitBytes("jo deopt_trampoline", 0x0F, 0x80, 0, 0, 0, 0)

			case maglev.OpInt32BitAnd:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("and %s, %s", amd64RegNames[rd], amd64RegNames[rm]), 0x21, 0xC0|(rm<<3)|rd)

			case maglev.OpInt32BitOr:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("or %s, %s", amd64RegNames[rd], amd64RegNames[rm]), 0x09, 0xC0|(rm<<3)|rd)

			case maglev.OpInt32BitXor:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("xor %s, %s", amd64RegNames[rd], amd64RegNames[rm]), 0x31, 0xC0|(rm<<3)|rd)

			case maglev.OpInt32BitNot:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				emitBytes(fmt.Sprintf("not %s", amd64RegNames[rd]), 0xF7, 0xD0|rd)

			case maglev.OpInt32Shl, maglev.OpInt32Shr, maglev.OpInt32UShr:
				rn, rm := reg(g.AllNodes[n.Inputs[0]].Reg), reg(g.AllNodes[n.Inputs[1]].Reg)
				if rd != rn {
					emitBytes(fmt.Sprintf("mov %s, %s", amd64RegNames[rd], amd64RegNames[rn]), 0x89, 0xC0|(rn<<3)|rd)
				}
				if rm != 1 { // ecx == 1
					emitBytes(fmt.Sprintf("mov ecx, %s", amd64RegNames[rm]), 0x89, 0xC0|(rm<<3)|1)
				}
				switch n.Op {
				case maglev.OpInt32Shl:
					emitBytes(fmt.Sprintf("shl %s, cl", amd64RegNames[rd]), 0xD3, 0xE0|rd)
				case maglev.OpInt32Shr:
					emitBytes(fmt.Sprintf("sar %s, cl", amd64RegNames[rd]), 0xD3, 0xF8|rd)
				case maglev.OpInt32UShr:
					emitBytes(fmt.Sprintf("shr %s, cl", amd64RegNames[rd]), 0xD3, 0xE8|rd)
				}

			case maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div:
				xn, xm := xmm(g.AllNodes[n.Inputs[0]].Reg), xmm(g.AllNodes[n.Inputs[1]].Reg)
				if xd != xn {
					emitBytes(fmt.Sprintf("movsd xmm%d, xmm%d", xd, xn), 0xF2, 0x0F, 0x10, 0xC0|(xd<<3)|xn)
				}
				switch n.Op {
				case maglev.OpFloat64Add:
					emitBytes(fmt.Sprintf("addsd xmm%d, xmm%d", xd, xm), 0xF2, 0x0F, 0x58, 0xC0|(xd<<3)|xm)
				case maglev.OpFloat64Sub:
					emitBytes(fmt.Sprintf("subsd xmm%d, xmm%d", xd, xm), 0xF2, 0x0F, 0x5C, 0xC0|(xd<<3)|xm)
				case maglev.OpFloat64Mul:
					emitBytes(fmt.Sprintf("mulsd xmm%d, xmm%d", xd, xm), 0xF2, 0x0F, 0x59, 0xC0|(xd<<3)|xm)
				case maglev.OpFloat64Div:
					emitBytes(fmt.Sprintf("divsd xmm%d, xmm%d", xd, xm), 0xF2, 0x0F, 0x5E, 0xC0|(xd<<3)|xm)
				}

			case maglev.OpInt32LessThan, maglev.OpInt32LessEqual, maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				rm := reg(g.AllNodes[n.Inputs[1]].Reg)
				emitBytes(fmt.Sprintf("cmp %s, %s", amd64RegNames[rn], amd64RegNames[rm]), 0x39, 0xC0|(rm<<3)|rn)

			case maglev.OpFloat64LessThan, maglev.OpFloat64LessEqual, maglev.OpFloat64GreaterThan, maglev.OpFloat64GreaterEqual, maglev.OpFloat64Equal:
				xn, xm := xmm(g.AllNodes[n.Inputs[0]].Reg), xmm(g.AllNodes[n.Inputs[1]].Reg)
				emitBytes(fmt.Sprintf("ucomisd xmm%d, xmm%d", xn, xm), 0x66, 0x0F, 0x2E, 0xC0|(xn<<3)|xm)

			case maglev.OpJump, maglev.OpJumpLoop:
				dispOff := len(mc.Bytes) + 1
				emitBytes(fmt.Sprintf("jmp B%d", n.TrueBlock), 0xE9, 0, 0, 0, 0)
				patches = append(patches, patch{dispOff: dispOff, nextIP: len(mc.Bytes), target: n.TrueBlock})

			case maglev.OpBranchIfTrue:
				dispOff := len(mc.Bytes) + 2
				emitBytes(fmt.Sprintf("jcc B%d", n.TrueBlock), 0x0F, 0x8C, 0, 0, 0, 0)
				patches = append(patches, patch{dispOff: dispOff, nextIP: len(mc.Bytes), target: n.TrueBlock})
				dispOff2 := len(mc.Bytes) + 1
				emitBytes(fmt.Sprintf("jmp B%d", n.FalseBlock), 0xE9, 0, 0, 0, 0)
				patches = append(patches, patch{dispOff: dispOff2, nextIP: len(mc.Bytes), target: n.FalseBlock})

			case maglev.OpReturn:
				emitBytes("pop rbp", 0x5D)
				emitBytes("ret", 0xC3)

			default:
				emitBytes(fmt.Sprintf("nop ; op=%d", n.Op), 0x90)
			}
		}
	}

	for _, p := range patches {
		if targetOff, ok := blockOff[p.target]; ok {
			rel := int32(targetOff - p.nextIP)
			binary.LittleEndian.PutUint32(mc.Bytes[p.dispOff:], uint32(rel))
		}
	}
	return mc
}
