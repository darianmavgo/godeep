//go:build godeep && arm64 && applem1

#include "textflag.h"

// HCR_EL2 of a VHE host: E2H (34), RW (31), TGE (27) (entry_arm64.s).
#define HCR_VHE_HOST 0x488000000

// func secondaryEntryAddr() uint64 (identity-mapped: PC-relative = physical)
TEXT ·secondaryEntryAddr(SB),NOSPLIT,$0-8
	MOVD	$·secondaryEntry(SB), R0
	MOVD	R0, ret+0(FP)
	RET

// func save_boot_regs(p *[6]uint64): TTBR0, TCR, MAIR, SCTLR, VBAR, CNTKCTL.
TEXT ·save_boot_regs(SB),NOSPLIT,$0-8
	MOVD	p+0(FP), R0
	MRS	TTBR0_EL1, R1
	MOVD	R1, 0(R0)
	MRS	TCR_EL1, R1
	MOVD	R1, 8(R0)
	MRS	MAIR_EL1, R1
	MOVD	R1, 16(R0)
	MRS	SCTLR_EL1, R1
	MOVD	R1, 24(R0)
	MRS	VBAR_EL1, R1
	MOVD	R1, 32(R0)
	WORD	$0xd538e101		// mrs x1, cntkctl_el1
	MOVD	R1, 40(R0)
	RET

// func dcache_clean(addr, size uint64): clean to the point of coherency.
TEXT ·dcache_clean(SB),NOSPLIT,$0-16
	MOVD	addr+0(FP), R0
	MOVD	size+8(FP), R1
	ADD	R0, R1, R1
	BIC	$63, R0, R0
loop:
	WORD	$0xd50b7a20		// dc cvac, x0
	ADD	$64, R0, R0
	CMP	R1, R0
	BLO	loop
	DSB	$15
	RET

// func dcache_civac(addr uint64): clean and invalidate one line.
TEXT ·dcache_civac(SB),NOSPLIT,$0-8
	MOVD	addr+0(FP), R0
	DSB	$15
	WORD	$0xd50b7e20		// dc civac, x0
	DSB	$15
	RET

// func sev()
TEXT ·sev(SB),NOSPLIT,$0
	DSB	$15
	SEV
	RET

// func read_mpidr() uint64
TEXT ·read_mpidr(SB),NOSPLIT,$0-8
	MRS	MPIDR_EL1, R0
	MOVD	R0, ret+0(FP)
	RET

// func read_core_regs(p *[5]uint64): SCTLR, TCR, MAIR, MPIDR, HID5 (P-core only).
TEXT ·read_core_regs(SB),NOSPLIT,$0-8
	MOVD	p+0(FP), R0
	MRS	SCTLR_EL1, R1
	MOVD	R1, 0(R0)
	MRS	TCR_EL1, R1
	MOVD	R1, 8(R0)
	MRS	MAIR_EL1, R1
	MOVD	R1, 16(R0)
	MRS	MPIDR_EL1, R1
	MOVD	R1, 24(R0)
	MOVD	ZR, 32(R0)
	LSR	$16, R1, R2
	AND	$0xff, R2, R2		// Aff2: 0 on E-core, non-zero on P-core
	CBZ	R2, done
	WORD	$0xd538f501		// mrs x1, s3_0_c15_c5_0 (SYS_IMP_APL_HID5_EL1)
	MOVD	R1, 32(R0)
done:
	RET

// secondaryEntry: m1n1 releases a parked core here, at EL2 (E2H=1 on
// Apple cores), MMU off. Same EL2 -> EL1 drop as cpuinit (entry_arm64.s),
// or with godeep.el2 the same stay at EL2 as a VHE host (el2host).
TEXT ·secondaryEntry(SB),NOSPLIT|NOFRAME,$0
	// probe smp (smpprobe.go): record how m1n1 handed the core over, then
	// checkpoint 1, where a gated bring-up waits for the boot core
	MOVD	R30, R14
	BL	·smpRecordEntry(SB)
	MOVD	$1, R11
	BL	·smpCheckpoint(SB)
	// step 1 for the boot core's log: this core got here (MMU off, so the
	// store goes to memory; the boot core cleaned that line beforehand)
	MRS	MPIDR_EL1, R0
	MOVD	$·smpEntered(SB), R1
	MOVD	R0, 128(R1)		// smpEntered[smpEnteredSlot]
	DSB	$15
	MRS	CurrentEL, R20
	LSR	$2, R20, R20
	AND	$3, R20, R20
	CMP	$2, R20
	BEQ	at_el2
	B	·secondaryEL1(SB)
at_el2:
	// godeep.el2 (bootVHE, set by the boot core, cleaned to memory before
	// the release): stay at EL2 as a VHE host, if this core has E2H too
	MOVD	·bootVHE(SB), R1
	CBZ	R1, drop
	WORD	$0xd53c1101		// mrs x1, hcr_el2
	TBNZ	$34, R1, el2host
drop:
	WORD	$0xd53c1101		// mrs x1, hcr_el2
	AND	$(1<<34), R1, R1	// keep E2H
	MOVD	$(1<<31), R0		// RW: EL1 is AArch64
	ORR	R1, R0, R0
	WORD	$0xd51c1100		// msr hcr_el2, x0
	ISB	$15
	MOVD	$0, R0
	WORD	$0xd51c2100		// msr vttbr_el2, x0
	WORD	$0xd53c1100		// mrs x0, hcr_el2
	TBNZ	$34, R0, vhe
	MOVD	$0x33ff, R0		// CPTR_EL2 (E2H=0)
	B	cptr
vhe:
	// Apple: let EL1's timers raise their FIQ (VM_TMR_FIQ_ENA_EL2, V and P;
	// irq.go), and turn EL2's own timers off, whose FIQs EL1 couldn't clear.
	MOVD	$3, R0
	WORD	$0xd51df160		// msr s3_5_c15_c1_3, x0
	MOVD	$0, R0
	WORD	$0xd51ce220		// msr cnthp_ctl_el2, x0
	WORD	$0xd51ce320		// msr cnthv_ctl_el2, x0
	MOVD	$(3<<20), R0		// CPTR_EL2 (E2H=1): FPEN=0b11
cptr:
	WORD	$0xd51c1140		// msr cptr_el2, x0
	WORD	$0xd53ce100		// mrs x0, cnthctl_el2
	ORR	$0xc03, R0, R0		// EL1 timer/counter access
	WORD	$0xd51ce100		// msr cnthctl_el2, x0
	MOVD	$0, R0
	WORD	$0xd51ce060		// msr cntvoff_el2, x0
	WORD	$0xd51c1160		// msr hstr_el2, x0
	ISB	$15
	MOVD	$2, R11			// checkpoint 2: EL2 set up, ERET next
	BL	·smpCheckpoint(SB)
	MOVD	$0x3c5, R0		// SPSR: EL1h, DAIF masked
	WORD	$0xd51c4000		// msr spsr_el2, x0
	MOVD	$·secondaryEL1(SB), R0
	WORD	$0xd51c4020		// msr elr_el2, x0
	ISB	$15
	ERET

	// EL2 VHE host (E2H=1, TGE=1): as cpuinit's el2host (entry_arm64.s).
	// The *_EL1 names in secondaryEL1 then reach the *_EL2 registers, and
	// the boot core's saved values (smpBoot) are its EL2 ones.
el2host:
	MOVD	$HCR_VHE_HOST, R0
	WORD	$0xd51c1100		// msr hcr_el2, x0
	ISB	$15
	MOVD	$0, R0
	WORD	$0xd51c2100		// msr vttbr_el2, x0
	WORD	$0xd51df160		// msr s3_5_c15_c1_3, x0: VM_TMR_FIQ_ENA_EL2 = 0 (guest timers)
	WORD	$0xd51de320		// msr cntv_ctl_el02, x0: guest virtual timer off
	WORD	$0xd51de220		// msr cntp_ctl_el02, x0: guest physical timer off
	WORD	$0xd51ce220		// msr cnthp_ctl_el2, x0: ours (CNTP_*_EL0), off until armed
	WORD	$0xd51ce320		// msr cnthv_ctl_el2, x0: ours (CNTV_*_EL0), off until armed
	WORD	$0xd51c1160		// msr hstr_el2, x0
	WORD	$0xd51ce060		// msr cntvoff_el2, x0
	MOVD	$(3<<20), R0		// CPTR_EL2 (E2H=1): FPEN=0b11
	WORD	$0xd51c1140		// msr cptr_el2, x0
	WORD	$0xd53ce100		// mrs x0, cnthctl_el2
	ORR	$0xc03, R0, R0
	WORD	$0xd51ce100		// msr cnthctl_el2, x0
	MRS	ID_AA64PFR0_EL1, R0	// GIC CPU interface? then vGIC maintenance off
	UBFX	$24, R0, $4, R0
	CBZ	R0, el2host_done
	MOVD	$0, R0
	WORD	$0xd51ccb00		// msr ich_hcr_el2, x0
el2host_done:
	ISB	$15
	MOVD	$2, R11			// checkpoint 2: EL2 set up, staying at EL2
	BL	·smpCheckpoint(SB)
	B	·secondaryEL1(SB)

// secondaryEL1: the core at the kernel's level, EL1 or (godeep.el2) EL2.
TEXT ·secondaryEL1(SB),NOSPLIT|NOFRAME,$0
	MOVD	$3, R11			// checkpoint 3: at the kernel's level
	BL	·smpCheckpoint(SB)
	// which slot is this core? (smpMPIDR, cleaned by the boot core)
	MRS	MPIDR_EL1, R0
	AND	$0xffffff, R0, R1
	LSR	$32, R0, R2
	AND	$0xff, R2, R2
	ORR	R2<<32, R1, R1		// affinity, as affinity() computes it
	MOVD	$·smpMPIDR(SB), R2
	MOVD	$0, R19
find:
	MOVD	(R2)(R19<<3), R3
	CMP	R1, R3
	BEQ	found
	ADD	$1, R19, R19
	CMP	$16, R19		// maxCPUs
	BLO	find
park:					// not ours to run: stay asleep
	WFE
	B	park
found:
	MOVD	$4, R11			// checkpoint 4: slot found
	BL	·smpCheckpoint(SB)
	MRS	CPACR_EL1, R1		// FP/SIMD
	ORR	$(3<<20), R1, R1
	MSR	R1, CPACR_EL1
	ISB	$15

	MOVD	$·smpBoot(SB), R2
	MOVD	40(R2), R1
	WORD	$0xd518e101		// msr cntkctl_el1, x1: the event stream (idle)
	MOVD	16(R2), R1
	MSR	R1, MAIR_EL1
	MOVD	8(R2), R1
	MSR	R1, TCR_EL1
	MOVD	0(R2), R1
	MSR	R1, TTBR0_EL1
	MOVD	32(R2), R1
	MSR	R1, VBAR_EL1
	DSB	$15
	TLBI	VMALLE1
	DSB	$15
	ISB	$15
	MOVD	$5, R11			// checkpoint 5: registers loaded, MMU on next
	BL	·smpCheckpoint(SB)
	MOVD	24(R2), R1
	MSR	R1, SCTLR_EL1		// MMU and caches on
	ISB	$15
	MOVD	$6, R11			// checkpoint 6: MMU on
	BL	·smpCheckpoint(SB)
	MOVD	$·smpStep(SB), R2	// step 2: MMU on
	ADD	R19<<2, R2, R2
	MOVW	$2, R1
	STLRW	R1, (R2)

	// This core's private IRQ stack (arch/arm64 handleInterrupt takes it
	// from TPIDR_EL1). Without it the core's first interrupt ran on
	// whatever m1n1 left in TPIDR_EL1, or on the boot core's stack.
	MOVD	$·smpIRQStack(SB), R2
	MOVD	(R2)(R19<<3), R1
	MSR	R1, TPIDR_EL1
	ISB	$15

	MOVD	$·smpStep(SB), R2	// step 3: alive
	ADD	R19<<2, R2, R2
	MOVW	$3, R1
	STLRW	R1, (R2)
	MOVD	$·smpAlive(SB), R2
	MOVW	$1, R1
	ADD	R19<<2, R2, R2
	STLRW	R1, (R2)

	MOVD	$·smpTask(SB), R3
	ADD	R19<<5, R3, R3
wait:
	LDAR	(R3), R4
	CBNZ	R4, run
	WFE
	B	wait
run:
	MOVD	$·smpStep(SB), R6	// step 4: got an M
	ADD	R19<<2, R6, R6
	MOVW	$4, R7
	STLRW	R7, (R6)
	MOVD	8(R3), R5
	MOVD	R5, RSP
	MOVD	16(R3), g
	MOVD	$0, R29
	MOVD	$0, R30
	B	(R4)			// mstart

// Probe helpers (smpprobe.go). They run with the MMU off, before any stack
// of ours, and use only R10-R14 (caller-saved in m1n1's C, and never R27,
// the assembler's temporary). smpPre's and smpGate's one whole cache line
// each (smpLine): the secondary writes smpPre, the boot core smpGate.

// smpRecordEntry: smpPre[1..6] = MPIDR, CurrentEL, HCR_EL2, SCTLR_EL2 (both
// only at EL2), SP and the caller's LR (in R14).
TEXT ·smpRecordEntry(SB),NOSPLIT|NOFRAME,$0
	MOVD	$·smpPre(SB), R10
	ADD	$63, R10, R10
	BIC	$63, R10, R10
	MRS	MPIDR_EL1, R11
	MOVD	R11, 8(R10)
	MRS	CurrentEL, R11
	MOVD	R11, 16(R10)
	MOVD	RSP, R11
	MOVD	R11, 40(R10)
	MOVD	R14, 48(R10)
	MRS	CurrentEL, R11
	CMP	$8, R11
	BNE	done
	WORD	$0xd53c110b		// mrs x11, hcr_el2
	MOVD	R11, 24(R10)
	WORD	$0xd53c100b		// mrs x11, sctlr_el2
	MOVD	R11, 32(R10)
done:
	DSB	$15
	RET

// smpCheckpoint: smpPre[0] = R11; then, while smpGate[1] (gating) is set,
// wait until the boot core's smpGate[0] >= R11.
TEXT ·smpCheckpoint(SB),NOSPLIT|NOFRAME,$0
	MOVD	$·smpPre(SB), R10
	ADD	$63, R10, R10
	BIC	$63, R10, R10
	MOVD	R11, 0(R10)
	DSB	$15
	MOVD	$·smpGate(SB), R12
	ADD	$63, R12, R12
	BIC	$63, R12, R12
	MOVD	8(R12), R13
	CBZ	R13, done
wait:
	MOVD	0(R12), R13
	CMP	R11, R13
	BLO	wait
done:
	RET

// smpStubEntry: the hand-off test. Released to this, a core records how
// it arrived, sets smpPre[0] = 100 and returns to m1n1's spin loop with
// 0x60d (m1n1 stores it in the spin table's retval and parks the core).
TEXT ·smpStubEntry(SB),NOSPLIT|NOFRAME,$0
	MOVD	R30, R14
	BL	·smpRecordEntry(SB)
	MOVD	R14, R30
	MOVD	$·smpPre(SB), R10
	ADD	$63, R10, R10
	BIC	$63, R10, R10
	MOVD	$100, R11
	MOVD	R11, 0(R10)
	DSB	$15
	MOVD	$0x60d, R0
	RET

// func smpStubEntryAddr() uint64
TEXT ·smpStubEntryAddr(SB),NOSPLIT,$0-8
	MOVD	$·smpStubEntry(SB), R0
	MOVD	R0, ret+0(FP)
	RET
