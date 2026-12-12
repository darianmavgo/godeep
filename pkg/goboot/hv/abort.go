package hv

import (
	"encoding/binary"
	"fmt"
)

// Exception classes GoBoot's hypervisor handles (ESR_ELx.EC).
const (
	ECDataAbortLower = 0x24
	ECHVC64          = 0x16
	ECSMC64          = 0x17
	ECSysReg         = 0x18
	ECInsnAbortLower = 0x20
)

// EC is an ESR's exception class.
func EC(esr uint64) int { return int(esr >> 26 & 0x3f) }

// Access is one guest load or store that trapped.
type Access struct {
	Write  bool
	Width  int  // log2 of the bytes: 0..3
	Rt     int  // register (31: XZR for stores and discarded loads)
	Signed bool // sign-extend a load
	SF     bool // sign-extend to 64 bits (else to 32)
	// From the instruction when the ESR has no syndrome (ISV clear):
	Rn        int   // base register
	Writeback int64 // added to Rn after the access (pre/post index)
	Pair      bool  // LDP/STP: Rt2 at the next address
	Rt2       int
}

// FromESR decodes a data abort's instruction syndrome (ISV set: the CPU
// says what the access was, hv_handle_dabort's fast path).
func FromESR(esr uint64) (Access, bool) {
	if EC(esr) != ECDataAbortLower || esr>>24&1 == 0 { // ISV
		return Access{}, false
	}
	return Access{
		Write:  esr>>6&1 != 0,
		Width:  int(esr >> 22 & 3),
		Rt:     int(esr >> 16 & 0x1f),
		Signed: esr>>21&1 != 0,
		SF:     esr>>15&1 != 0,
		Rn:     -1,
	}, true
}

func sext(v uint64, bits uint) int64 { return int64(v<<(64-bits)) >> (64 - bits) }

// Decode reads the load/store instructions m1n1's emulate_load and
// emulate_store accept for MMIO (integer registers): LDR/STR and their
// signed loads, immediate (pre/post-index and unsigned offset) and
// register forms, and LDP/STP of 32 and 64 bits.
func Decode(insn uint32) (Access, error) {
	a := Access{Rt: int(insn & 0x1f), Rn: int(insn >> 5 & 0x1f), Width: int(insn >> 30)}
	imm9 := sext(uint64(insn>>12&0x1ff), 9)
	switch {
	case insn&0x3fe00400 == 0x38400400: // LDR imm pre/post
		a.Writeback = imm9
	case insn&0x3fc00000 == 0x39400000: // LDR imm unsigned
	case insn&0x3fa00400 == 0x38800400: // LDRS imm pre/post
		a.Signed, a.SF, a.Writeback = true, insn>>22&1 == 0, imm9
	case insn&0x3fa00000 == 0x39800000: // LDRS imm unsigned
		a.Signed, a.SF = true, insn>>22&1 == 0
	case insn&0x3fe04c00 == 0x38604800: // LDR register
	case insn&0x3fa04c00 == 0x38a04800: // LDRS register
		a.Signed, a.SF = true, insn>>22&1 == 0
	case insn&0x3fe00c00 == 0x38400000: // LDUR
	case insn&0x3fe00400 == 0x38000400: // STR imm pre/post
		a.Write, a.Writeback = true, imm9
	case insn&0x3fc00000 == 0x39000000: // STR imm unsigned
		a.Write = true
	case insn&0x3fe04c00 == 0x38204800: // STR register
		a.Write = true
	case insn&0x3fe00c00 == 0x38000000: // STUR
		a.Write = true
	case insn&0x7e400000 == 0x28400000 || insn&0x7e400000 == 0x28000000: // LDP/STP (any indexing)
		a.Pair, a.Rt2 = true, int(insn>>10&0x1f)
		a.Write = insn>>22&1 == 0
		a.Width = 2
		if insn>>31 != 0 {
			a.Width = 3
		}
		if insn>>23&3 == 1 || insn>>23&3 == 3 { // post-index, pre-index
			a.Writeback = sext(uint64(insn>>15&0x7f), 7) << a.Width
		}
	default:
		return a, fmt.Errorf("hv: instruction %#08x not emulated", insn)
	}
	if a.Writeback != 0 && a.Rn == 31 {
		return a, fmt.Errorf("hv: %#08x writes back SP", insn)
	}
	return a, nil
}

// Regs is a guest's x0..x30.
type Regs [31]uint64

func (r *Regs) get(n int) uint64 {
	if n == 31 {
		return 0
	}
	return r[n]
}

func (r *Regs) put(n int, v uint64) {
	if n != 31 {
		r[n] = v
	}
}

// StoreValue is what a trapped store writes (the second word of a pair in
// hi).
func (a Access) StoreValue(r *Regs) (lo, hi uint64) {
	m := uint64(1)<<(8<<a.Width) - 1
	if a.Width == 3 {
		m = ^uint64(0)
	}
	return r.get(a.Rt) & m, r.get(a.Rt2) & m
}

// Complete finishes a trapped access in the guest's registers: a load's
// value (and hi, for a pair) goes to Rt, sign-extended as the
// instruction says; write-back updates Rn.
func (a Access) Complete(r *Regs, lo, hi uint64) {
	if !a.Write {
		bits := uint(8 << a.Width)
		fix := func(v uint64) uint64 {
			if bits < 64 {
				v &= 1<<bits - 1
			}
			if a.Signed && bits < 64 {
				v = uint64(sext(v, bits))
				if !a.SF {
					v &= 0xffffffff
				}
			}
			return v
		}
		r.put(a.Rt, fix(lo))
		if a.Pair {
			r.put(a.Rt2, fix(hi))
		}
	}
	if a.Writeback != 0 && a.Rn >= 0 {
		r.put(a.Rn, r.get(a.Rn)+uint64(a.Writeback))
	}
}

// MMIO trace event (hv.h struct hv_evt_mmiotrace, EVT_MMIOTRACE = 1):
// flags (width 4:0, write 5, multi 6, shareability 15:14, cpu 23:16, attr
// 31:24), reserved, pc, addr, data.
const EvtMMIOTrace = 1

// TraceEvent is one logged guest access.
type TraceEvent struct {
	CPU      int
	Write    bool
	Width    int
	Attr, SH int
	PC, Addr uint64
	Data     uint64
}

// Encode is the event's 32-byte payload (proxy.Event(EvtMMIOTrace, ...)).
func (e TraceEvent) Encode() []byte {
	f := uint32(e.Width&0x1f) | uint32(e.SH&3)<<14 | uint32(e.CPU&0xff)<<16 | uint32(e.Attr&0xff)<<24
	if e.Write {
		f |= 1 << 5
	}
	b := make([]byte, 32)
	le := binary.LittleEndian
	le.PutUint32(b, f)
	le.PutUint64(b[8:], e.PC)
	le.PutUint64(b[16:], e.Addr)
	le.PutUint64(b[24:], e.Data)
	return b
}
