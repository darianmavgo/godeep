// Package cpuinit is m1n1's per-core CPU init (src/chickens.c init_cpu,
// src/chickens/icestorm.c, src/chickens/firestorm.c), for this Mac's cores
// only: t6000 Icestorm (E) and Firestorm (P). Other parts get nothing and
// GoBoot refuses them (pkg/goboot/machine).
//
// The init is a Program: a list of register edits. board/goboot runs it on
// each core from assembly (secondary cores have no Go stack when they do),
// so it is encoded as plain words (Encode).
package cpuinit

import (
	"encoding/binary"
	"fmt"

	"godeep/pkg/goboot/sysreg"
)

// MIDR fields and the parts of this Mac (m1n1 midr.h).
const (
	PartT6000Icestorm  = 0x24
	PartT6000Firestorm = 0x25
)

// Part and Rev from MIDR_EL1 (MIDR_PART 15:4; rev = variant 23:20 << 4 | revision 3:0).
func Part(midr uint64) int { return int(midr>>4) & 0xfff }
func Rev(midr uint64) int  { return int((midr>>20)&0xf)<<4 | int(midr&0xf) }

// IsECore reports an efficiency core from MPIDR_EL1 (m1n1 is_ecore: neither
// MPIDR_CORE_TYPE_P, bit 16, nor MPIDR_CORE_TYPE_M, bit 18, is set: midr.h).
func IsECore(mpidr uint64) bool { return mpidr&(1<<16) == 0 && mpidr&(1<<18) == 0 }

// Kind of edit.
const (
	KindModify = 0 // reg = reg &^ Clear | Set
	KindWrite  = 1 // reg = Set
	KindCoreID = 2 // reg = MPIDR_EL1 & 0xff (AMX_CTX_EL1)
)

// Op is one register edit.
type Op struct {
	Reg   sysreg.Index
	Kind  uint32
	Clear uint64
	Set   uint64
	Why   string // m1n1's comment or bit name, for the boot log
}

func bit(n uint) uint64 { return 1 << n }

func modify(reg string, clr, set uint64, why string) Op {
	return Op{Reg: sysreg.Find(reg), Kind: KindModify, Clear: clr, Set: set, Why: why}
}

// Program is the init for one core of part/rev; ecore picks the E-core
// registers (Icestorm) where init_cpu branches on is_ecore.
func Program(part, rev int, ecore bool) ([]Op, error) {
	if part != PartT6000Icestorm && part != PartT6000Firestorm {
		return nil, fmt.Errorf("cpuinit: part %#x is not an M1 Pro core", part)
	}
	var p []Op
	p = append(p, Op{Reg: sysreg.Find("OSLAR_EL1"), Kind: KindWrite, Set: 0, Why: "OS lock off"})

	// features_m1: disable_dc_mva
	if ecore {
		p = append(p, modify("EHID4", 0, bit(11)|bit(44), "DISABLE_DC_MVA | DISABLE_DC_SW_L2_OPS"))
	} else {
		p = append(p, modify("HID4", 0, bit(11)|bit(44), "DISABLE_DC_MVA | DISABLE_DC_SW_L2_OPS"))
		// nex_powergating
		p = append(p, modify("HID13", 0xf<<60, 12<<60, "RESET_CYCLES(12)"))
		p = append(p, modify("HID14", 0, bit(32), "ENABLE_NEX_POWER_GATING"))
	}

	// chickens
	switch part {
	case PartT6000Icestorm:
		p = append(p, icestorm()...)
	case PartT6000Firestorm:
		p = append(p, t6000Firestorm(rev)...)
	}

	// siq_cfg, amx, apple_sysregs_unlocked, acc_cfg (features_m1)
	p = append(p,
		Op{Reg: sysreg.Find("SIQ_CFG_EL1"), Kind: KindWrite, Set: 2, Why: "SIQ_CFG = 2 (IRQs on t600x)"},
		Op{Reg: sysreg.Find("AMX_CTX_EL1"), Kind: KindCoreID, Why: "AMX_CTX = core"},
		Op{Reg: sysreg.Find("AMX_CTL_EL1"), Kind: KindWrite, Set: 0x100, Why: "AMX_CTL = 0x100"},
		modify("CYC_OVRD", 3<<20|3<<22|3<<24|bit(0), 2<<24, "FIQ/IRQ unmasked, WFI mode up, WFI retention"),
		modify("ACC_CFG", 3<<2, 3<<2, "BP_SLEEP(3)"),
	)
	return p, nil
}

func icestorm() []Op {
	return []Op{
		modify("HID5", 0, bit(61), "Sibling Merge in LLC can cause UC load to violate ARM Memory Ordering Rules"),
		modify("EHID9", bit(5), 0, "DEV_2_THROTTLE off"),
		modify("EHID10", 0, bit(32)|bit(49), "no store-to-load forwarding for UC memory"),
		modify("EHID20", bit(8), 0, "no SMC trap to EL2"),
		modify("EHID20", 0, bit(15)|bit(16), "FORCE_NONSPEC_IF_OLDEST_REDIR / SPEC_FLUSH_POINTER_NE_BLK_RTR"),
		modify("EHID20", 3<<21, 3<<21, "FORCE_NONSPEC_TARGETED_TIMER_SEL(3)"),
	}
}

func t6000Firestorm(rev int) []Op {
	p := []Op{
		// init_common_firestorm
		modify("HID0", 0, bit(45), "SAME_PG_POWER_OPTIMIZATION"),
		modify("HID1", bit(54), 0, "no SMC trap to EL2"),
		modify("HID3", bit(63)|bit(44), 0, "DEV_PCIE_THROTTLE off, ARBITER_FIX_BIF_CRD on"),
		modify("HID4", 3<<40, 3<<40, "STNT widget contiguous counter threshold"),
		modify("HID5", 0, bit(61), "Sibling Merge in LLC can cause UC load to violate ARM Memory Ordering Rules"),
		modify("HID9", 0, bit(26), "TSO_ALLOW_DC_ZVA_WC"),
		modify("HID11", 0, bit(59), "DISABLE_LD_NT_WIDGET"),
		modify("HID13", 0xf<<14, 4<<14, "dummy cycles for temp sensor readings on NEX power gating"),
		modify("HID16", 0, bit(56)|bit(59)|bit(61)|bit(62), "RF bank and multipass conflict forward progress"),
		// init_m1_firestorm
		modify("HID0", 0, bit(28)|bit(36), "cross-beat crypto ICache fusion off"),
		modify("HID7", 0, bit(20)|bit(16), "FORCE_NONSPEC_IF_STEPPING / SPEC_FLUSH_POINTER_INVALID_AND_MP_VALID"),
		modify("HID7", 3<<24, 3<<24, "FORCE_NONSPEC_TARGET_TIMER_SEL(3)"),
		modify("HID9", 0, bit(29)|bit(48), "TSO_SERIALIZE_VLD_MICROOPS | FIX_BUG_51667805"),
		modify("HID18", 0, bit(14), "HVC_SPECULATION_DISABLE"),
		modify("HID21", bit(19), 0, "LDREX_FILL_REPLY off"),
		// init_t6000_firestorm
		modify("HID9", 0, bit(55), "FIX_BUG_55719865"),
		modify("HID11", 0, bit(15), "ENABLE_FIX_UC_55719865"),
	}
	if rev >= 0x10 {
		p = append(p,
			modify("HID1", 0, bit(58)|bit(60), "MDSB_STALL_PIPELINE_ECO | BR_KILL_LIMIT"),
			modify("HID4", 0, bit(49)|bit(53), "LFSR_STALL_LOAD_PIPE2_ISSUE | LFSR_STALL_STQ_REPLAY"),
			modify("HID18", 0, bit(49), "PREF_REPLAY_DISABLE"),
		)
	}
	return p
}

// OpSize is the encoded size of one Op: u32 reg, u32 kind, u64 clear, u64 set.
const OpSize = 24

// End is the reg value that ends an encoded program.
const End = 0xffffffff

// Encode lays p out for board/goboot's assembly interpreter.
func Encode(p []Op) []byte {
	b := make([]byte, (len(p)+1)*OpSize)
	le := binary.LittleEndian
	for i, op := range p {
		o := b[i*OpSize:]
		le.PutUint32(o, uint32(op.Reg))
		le.PutUint32(o[4:], op.Kind)
		le.PutUint64(o[8:], op.Clear)
		le.PutUint64(o[16:], op.Set)
	}
	le.PutUint32(b[len(p)*OpSize:], End)
	return b
}

// Apply runs p against a register file (read, write by index), the way the
// assembly interpreter does. board/goboot uses it on the boot core.
func Apply(p []Op, mpidr uint64, read func(sysreg.Index) uint64, write func(sysreg.Index, uint64)) {
	for _, op := range p {
		switch op.Kind {
		case KindWrite:
			write(op.Reg, op.Set)
		case KindCoreID:
			write(op.Reg, mpidr&0xff)
		default:
			write(op.Reg, read(op.Reg)&^op.Clear|op.Set)
		}
	}
}
