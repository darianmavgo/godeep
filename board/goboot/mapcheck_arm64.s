//go:build godeep && arm64 && goboot

#include "textflag.h"

// func at_s1e2r(va uint64) uint64
TEXT ·at_s1e2r(SB),NOSPLIT,$0-16
	MOVD	va+0(FP), R0
	WORD	$0xd50c7800		// at s1e2r, x0 (the EL2&0 regime with E2H)
	ISB	$15
	WORD	$0xd5387400		// mrs x0, par_el1
	MOVD	R0, ret+8(FP)
	RET

// func tlbi_all()
TEXT ·tlbi_all(SB),NOSPLIT,$0
	DSB	$15
	WORD	$0xd50c871f		// tlbi alle2
	WORD	$0xd508871f		// tlbi vmalle1
	DSB	$15
	ISB	$15
	RET

// func read_mmfr0() uint64
TEXT ·read_mmfr0(SB),NOSPLIT,$0-8
	MRS	ID_AA64MMFR0_EL1, R0
	MOVD	R0, ret+0(FP)
	RET
