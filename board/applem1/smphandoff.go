package applem1

import "fmt"

// What probe smp reads back from a secondary core's hand-off (smpprobe.go,
// smp_arm64.s smpRecordEntry): pure decoding, host-tested.

// smpPre words (the secondary's line): 0 checkpoint, 1 MPIDR, 2 CurrentEL,
// 3 HCR_EL2, 4 SCTLR_EL2, 5 SP, 6 LR (m1n1's return address).
const (
	preStep = iota
	preMPIDR
	preEL
	preHCR
	preSCTLR
	preSP
	preLR
)

// smpStubDone is the checkpoint smpStubEntry stores; smpStubRet what it
// returns, which m1n1 keeps in the spin table's retval.
const (
	smpStubDone = 100
	smpStubRet  = 0x60d
)

// m1n1's struct spin_table (src/smp.c), relative to cpu-release-addr, which
// kboot points at .target: mpidr, flag, target, args[4], retval.
const (
	spinMPIDR  = -0x10
	spinFlag   = -0x08
	spinRetval = 0x28
)

// smpCheckpointName names secondaryEntry's checkpoints (smp_arm64.s).
func smpCheckpointName(k uint64) string {
	switch k {
	case 0:
		return "not entered"
	case 1:
		return "entered secondaryEntry"
	case 2:
		return "EL2 set up (HCR, VTTBR, CPTR, CNTHCTL, CNTVOFF, HSTR), ERET to EL1 next (godeep.el2: staying at EL2, TGE=1)"
	case 3:
		return "at the kernel's level (EL1, or EL2 with godeep.el2)"
	case 4:
		return "found its slot in smpMPIDR"
	case 5:
		return "MAIR, TCR, TTBR0, VBAR, CNTKCTL loaded, TLB flushed; SCTLR (MMU on) next"
	case 6:
		return "MMU and caches on"
	case smpStubDone:
		return "hand-off stub ran"
	}
	return fmt.Sprintf("checkpoint %d", k)
}

// smpDescribeEntry says how m1n1 handed a core over, from smpPre words.
func smpDescribeEntry(w [8]uint64) string {
	el := w[preEL] >> 2 & 3
	s := fmt.Sprintf("MPIDR %#x, EL%d", w[preMPIDR], el)
	if el == 2 {
		sc := w[preSCTLR]
		onoff := func(b uint) string {
			if sc>>b&1 != 0 {
				return "on"
			}
			return "off"
		}
		s += fmt.Sprintf(", SCTLR_EL2 %#x (MMU %s, D-cache %s, I-cache %s), HCR_EL2 %#x (E2H %d, TGE %d)",
			sc, onoff(0), onoff(2), onoff(12), w[preHCR], w[preHCR]>>34&1, w[preHCR]>>27&1)
	}
	return s + fmt.Sprintf(", SP %#x, LR %#x", w[preSP], w[preLR])
}
