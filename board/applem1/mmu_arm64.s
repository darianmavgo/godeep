//go:build godeep && arm64 && applem1

#include "textflag.h"

// func read64(addr uint64) uint64
TEXT ·read64(SB),NOSPLIT,$0-16
	MOVD	addr+0(FP), R0
	MOVD	(R0), R1
	MOVD	R1, ret+8(FP)
	RET

// func write64(addr uint64, v uint64)
TEXT ·write64(SB),NOSPLIT,$0-16
	MOVD	addr+0(FP), R0
	MOVD	v+8(FP), R1
	MOVD	R1, (R0)
	RET

// func fp_enable(): CPACR_EL1.FPEN = 0b11 (no FP/SIMD traps at EL1/EL0).
// Go code uses SIMD registers (memclr, copy), so this must come first.
TEXT ·fp_enable(SB),NOSPLIT,$0
	MRS	CPACR_EL1, R0
	ORR	$(3<<20), R0, R0
	MSR	R0, CPACR_EL1
	ISB	$15
	RET

// func mmu_switch(ttbr0 uint64): replace the early identity map (cpuinit)
// with the final tables. Both map the running code identically, so the
// switch is a TTBR swap plus TLB invalidation; MAIR and TCR are unchanged.
TEXT ·mmu_switch(SB),NOSPLIT,$0-8
	MOVD	ttbr0+0(FP), R0
	DSB	$15			// table writes complete
	MSR	R0, TTBR0_EL1
	ISB	$15
	TLBI	VMALLE1
	DSB	$15
	ISB	$15
	RET

// func tlbi_all_os(): outer-shareable broadcast TLB invalidate (UAT snoops these).
TEXT ·tlbi_all_os(SB),NOSPLIT,$0
	DSB	$15
	WORD	$0xd508811f		// tlbi vmalle1os
	DSB	$15
	ISB	$15
	RET

// func tlbi_asid_os(asid uint64): invalidate all UAT TLB entries for ASID (in bits 48..55).
TEXT ·tlbi_asid_os(SB),NOSPLIT,$0-8
	MOVD	asid+0(FP), R0
	LSL	$48, R0, R0
	DSB	$15
	WORD	$0xd5088140		// tlbi aside1os, x0
	DSB	$15
	ISB	$15
	RET

// func tlbi_page_os(asid, va uint64): invalidate one 16 KB UAT page for ASID.
TEXT ·tlbi_page_os(SB),NOSPLIT,$0-16
	MOVD	asid+0(FP), R1
	MOVD	va+8(FP), R0
	LSR	$12, R0, R0
	AND	$0xffffffffffc, R0, R0
	ORR	R1<<48, R0, R0
	DSB	$15
	WORD	$0xd5088120		// tlbi vae1os, x0
	DSB	$15
	ISB	$15
	RET
