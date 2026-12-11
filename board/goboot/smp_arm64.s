//go:build godeep && arm64 && goboot

#include "textflag.h"

// Secondary cores (m1n1 src/smp.c smp_secondary_entry, start.S cpu_reset).
// A started core resets at its RVBAR: the reset page (RESET_PAGE, written
// by smp.go: "ldr x16, #8; br x16; .quad secondaryEntry"), MMU off, EL2.
// It runs entirely here, with no Go stack:
//   1. EL2 set up as the boot core's (HCR_EL2 from the params);
//   2. its CPU program (pkg/goboot/cpuinit, encoded): P or E by MPIDR;
//   3. MMU left off (m1n1 smp_secondary_entry on t6000);
//   4. TPIDR_EL2 = its index, its stack, then m1n1's spin table protocol:
//      publish MPIDR, flag++, wait (WFE) for target, flag++, call
//      target(args[0..3]), store retval, clear target, wait again.
// The kernel takes a core by writing its entry point at cpu-release-addr
// (the target word) and sending SEV.

// SMP_PARAMS layout (smp.go smpParams)
#define SMP_PARAMS 0x10290003000
#define P_TTBR    0
#define P_TCR     8
#define P_MAIR    16
#define P_SCTLR   24
#define P_HCR     32
#define P_PROGP   40
#define P_PROGE   48
#define P_SPIN    56
#define P_STACKS  64
#define P_STACKSZ 72
#define P_TARGET  80

// func secondaryEntryPC() uint64
TEXT ·secondaryEntryPC(SB),NOSPLIT,$0-8
	MOVD	$·secondaryEntry(SB), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·secondaryEntry(SB),NOSPLIT|NOFRAME,$0
	MOVD	$SMP_PARAMS, R20
	MOVD	P_HCR(R20), R0
	WORD	$0xd51c1100		// msr hcr_el2, x0
	ISB	$15
	MOVD	$0, R0
	WORD	$0xd51c2100		// msr vttbr_el2, x0
	MOVD	$(3<<20), R0
	MSR	R0, CPACR_EL1		// CPTR_EL2 through E2H: FP/SIMD untrapped
	WORD	$0xd53ce100		// mrs x0, cnthctl_el2
	ORR	$0xc03, R0, R0
	WORD	$0xd51ce100		// msr cnthctl_el2, x0
	MOVD	$0, R0
	WORD	$0xd51ce060		// msr cntvoff_el2, x0
	WORD	$0xd51c1160		// msr hstr_el2, x0
	ISB	$15

	MRS	MPIDR_EL1, R19
	MOVD	P_PROGP(R20), R21
	TBNZ	$16, R19, prog		// P core
	TBNZ	$18, R19, prog		// M core (none on t6000)
	MOVD	P_PROGE(R20), R21
prog:
	MOVWU	0(R21), R1
	MOVD	$0xffffffff, R4
	CMP	R4, R1
	BEQ	progdone
	MOVWU	4(R21), R5
	CMP	$1, R5
	BEQ	kwrite
	CMP	$2, R5
	BEQ	kcore
	BL	sysreg_read(SB)		// R0 = reg R1
	MOVD	8(R21), R6
	BIC	R6, R0, R0
	MOVD	16(R21), R6
	ORR	R6, R0, R0
	MOVWU	0(R21), R1
	BL	sysreg_write(SB)
	B	next
kwrite:
	MOVD	16(R21), R0
	BL	sysreg_write(SB)
	B	next
kcore:
	AND	$0xff, R19, R0
	BL	sysreg_write(SB)
next:
	ISB	$15
	ADD	$24, R21, R21
	B	prog
progdone:

	// The MMU stays off, as m1n1's t6000 secondaries: a kernel's
	// spin-table entry expects it off, and the spin table and stacks are
	// in the DMA region, which the boot core maps Normal-NC (coherent
	// with these uncached accesses).
	DSB	$15
	ISB	$15

	MOVD	P_TARGET(R20), R22	// our index (set by the boot core before the start)
	WORD	$0xd51cd056		// msr tpidr_el2, x22
	MOVD	P_STACKS(R20), R0
	MOVD	P_STACKSZ(R20), R1
	ADD	$1, R22, R2
	MUL	R1, R2, R2
	ADD	R2, R0, R0
	MOVD	R0, RSP

	MOVD	P_SPIN(R20), R23
	LSL	$6, R22, R2
	ADD	R2, R23, R23		// our struct spin_table (64 bytes)
	AND	$0xffffff, R19, R0
	MOVD	R0, 0(R23)		// mpidr
	DMB	$15
	MOVD	8(R23), R0
	ADD	$1, R0, R0
	MOVD	R0, 8(R23)		// flag: alive
	DMB	$15
wait:
	MOVD	16(R23), R24		// target
	CBNZ	R24, call
	WFE
	B	wait
call:
	DMB	$15
	MOVD	8(R23), R0
	ADD	$1, R0, R0
	MOVD	R0, 8(R23)
	DMB	$15
	MOVD	24(R23), R0
	MOVD	32(R23), R1
	MOVD	40(R23), R2
	MOVD	48(R23), R3
	BL	(R24)
	MOVD	R0, 56(R23)		// retval
	DMB	$15
	MOVD	ZR, 16(R23)
	DMB	$15
	B	wait

// func readMMU() (ttbr, tcr, mair, sctlr uint64)
TEXT ·readMMU(SB),NOSPLIT,$0-32
	MRS	TTBR0_EL1, R0
	MOVD	R0, ttbr+0(FP)
	MRS	TCR_EL1, R0
	MOVD	R0, tcr+8(FP)
	MRS	MAIR_EL1, R0
	MOVD	R0, mair+16(FP)
	MRS	SCTLR_EL1, R0
	MOVD	R0, sctlr+24(FP)
	RET

// func sev()
TEXT ·sev(SB),NOSPLIT,$0
	DSB	$15
	SEV
	RET
