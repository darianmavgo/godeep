package codegen

import (
	"encoding/binary"
	"fmt"

	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/turboshaft"
)

var amd64RegNames = [...]string{"eax", "ecx", "edx", "ebx", "esi", "edi", "r8d", "r9d"}

// LowerTurboshaftAMD64 lowers a Turboshaft SSA Graph into real x86-64 (AMD64)
// machine code bytes and disassembly.
func LowerTurboshaftAMD64(g *turboshaft.Graph) *MachineCode {
	mc := &MachineCode{Arch: "amd64"}
	emitBytes := func(asm string, b ...byte) {
		mc.Bytes = append(mc.Bytes, b...)
		mc.Asm = append(mc.Asm, asm)
	}
	reg := func(r int) byte {
		return byte(r % 6) // eax, ecx, edx, ebx, esi, edi (non-REX 32-bit encodings)
	}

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
			switch n.Op {
			case maglev.OpNop:
			case maglev.OpConstInt32:
				// MOV r32, imm32 (0xB8+rd, imm32)
				var buf [5]byte
				buf[0] = 0xB8 + rd
				binary.LittleEndian.PutUint32(buf[1:], uint32(n.Imm))
				emitBytes(fmt.Sprintf("mov %s, %d", amd64RegNames[rd], n.Imm), buf[:]...)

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

			case maglev.OpInt32LessThan, maglev.OpInt32LessEqual, maglev.OpInt32Equal:
				rn := reg(g.AllNodes[n.Inputs[0]].Reg)
				rm := reg(g.AllNodes[n.Inputs[1]].Reg)
				emitBytes(fmt.Sprintf("cmp %s, %s", amd64RegNames[rn], amd64RegNames[rm]), 0x39, 0xC0|(rm<<3)|rn)

			case maglev.OpJump, maglev.OpJumpLoop:
				dispOff := len(mc.Bytes) + 1
				emitBytes(fmt.Sprintf("jmp B%d", n.TrueBlock), 0xE9, 0, 0, 0, 0)
				patches = append(patches, patch{dispOff: dispOff, nextIP: len(mc.Bytes), target: n.TrueBlock})

			case maglev.OpBranchIfTrue:
				dispOff := len(mc.Bytes) + 2
				emitBytes(fmt.Sprintf("jl B%d", n.TrueBlock), 0x0F, 0x8C, 0, 0, 0, 0)
				patches = append(patches, patch{dispOff: dispOff, nextIP: len(mc.Bytes), target: n.TrueBlock})
				dispOff2 := len(mc.Bytes) + 1
				emitBytes(fmt.Sprintf("jmp B%d", n.FalseBlock), 0xE9, 0, 0, 0, 0)
				patches = append(patches, patch{dispOff: dispOff2, nextIP: len(mc.Bytes), target: n.FalseBlock})

			case maglev.OpReturn:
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
