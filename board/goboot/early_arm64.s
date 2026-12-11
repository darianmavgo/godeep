//go:build godeep && arm64 && goboot

#include "textflag.h"

// earlyFault: every early vector (entry_arm64.s) comes here until
// arch/arm64's CPU.Init installs its own. It records the fault registers
// (ESR/ELR/FAR: the EL2 ones through the E2H alias) and appends them to the
// boot log from a private stack, then parks. A fault inside that parks too.
TEXT ·earlyFault(SB),NOSPLIT|NOFRAME,$0
	MRS	ESR_EL1, R0
	MOVD	R0, ·faultESR(SB)
	MRS	ELR_EL1, R0
	MOVD	R0, ·faultELR(SB)
	MRS	FAR_EL1, R0
	MOVD	R0, ·faultFAR(SB)
	MOVD	·faultDepth(SB), R0
	CBNZ	R0, hang
	MOVD	$1, R0
	MOVD	R0, ·faultDepth(SB)
	MOVD	runtime∕godeep·RamStart(SB), R0
	ADD	$0x4000, R0, R0		// 0x3000-0x4000: free below the table arena
	MOVD	R0, RSP
	BL	·earlyFaultGo(SB)
hang:
	WFE
	B	hang

// func read_esr() uint64
TEXT ·read_esr(SB),NOSPLIT,$0-8
	MRS	ESR_EL1, R0
	MOVD	R0, ret+0(FP)
	RET

// func read_far() uint64
TEXT ·read_far(SB),NOSPLIT,$0-8
	MRS	FAR_EL1, R0
	MOVD	R0, ret+0(FP)
	RET

// func dcache_civac(addr uint64): clean and invalidate one line to memory.
TEXT ·dcache_civac(SB),NOSPLIT,$0-8
	MOVD	addr+0(FP), R0
	WORD	$0xd50b7e20		// dc civac, x0
	DSB	$15
	RET

// func park(): stop this core for good (the watchdog, if armed, resets).
TEXT ·park(SB),NOSPLIT|NOFRAME,$0
	MSR	$0xf, DAIFSet
loop:
	WFE
	B	loop

// func dsb()
TEXT ·dsb(SB),NOSPLIT,$0
	DSB	$15
	RET
