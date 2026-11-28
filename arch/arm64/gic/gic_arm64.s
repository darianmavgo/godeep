//go:build godeep && arm64

#include "textflag.h"

#define SY $15

// func write_icc_sre_el1(val uint64)
TEXT ·write_icc_sre_el1(SB),NOSPLIT,$0-8
	MOVD	val+0(FP), R0
	MSR	R0, ICC_SRE_EL1
	ISB	SY
	RET

// func write_icc_igrpen0_el1(val uint64)
TEXT ·write_icc_igrpen0_el1(SB),NOSPLIT,$0-8
	MOVD	val+0(FP), R0
	MSR	R0, ICC_IGRPEN0_EL1
	ISB	SY
	RET

// func write_icc_pmr_el1(val uint64)
TEXT ·write_icc_pmr_el1(SB),NOSPLIT,$0-8
	MOVD	val+0(FP), R0
	MSR	R0, ICC_PMR_EL1
	ISB	SY
	RET

// func read_mpidr_el1() uint64
TEXT ·read_mpidr_el1(SB),NOSPLIT,$0-8
	ISB	SY
	MRS	MPIDR_EL1, R0
	MOVD	R0, ret+0(FP)
	RET
