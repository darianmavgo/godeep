//go:build godeep && arm64 && applem1

#include "textflag.h"

// Apple's implementation-defined registers, by encoding (Linux:
// irq-apple-aic.c, asm/apple_m1_pmu.h).

// func write_cntv_tval(ticks uint64)
TEXT ·write_cntv_tval(SB),NOSPLIT,$0-8
	MOVD	ticks+0(FP), R0
	MSR	R0, CNTV_TVAL_EL0
	ISB	$15
	RET

// func write_cntv_ctl(ctl uint64)
TEXT ·write_cntv_ctl(SB),NOSPLIT,$0-8
	MOVD	ctl+0(FP), R0
	MSR	R0, CNTV_CTL_EL0
	ISB	$15
	RET

// func read_cntv_ctl() uint64
TEXT ·read_cntv_ctl(SB),NOSPLIT,$0-8
	MRS	CNTV_CTL_EL0, R0
	MOVD	R0, ret+0(FP)
	RET

// func write_cntp_ctl(ctl uint64)
TEXT ·write_cntp_ctl(SB),NOSPLIT,$0-8
	MOVD	ctl+0(FP), R0
	MSR	R0, CNTP_CTL_EL0
	ISB	$15
	RET

// func read_isr() uint64: ISR_EL1, what is pending whether masked or not
// (bit 7 IRQ, bit 6 FIQ).
TEXT ·read_isr(SB),NOSPLIT,$0-8
	ISB	$15
	WORD	$0xd538c100		// mrs x0, isr_el1
	MOVD	R0, ret+0(FP)
	RET

// func l2c_err_clear() (sts, adr, inf uint64): this core's L2 error
// registers; writing the status back clears its flags, and with them the
// SError they hold pending (m1n1 src/exception.c).
TEXT ·l2c_err_clear(SB),NOSPLIT,$0-24
	WORD	$0xd53bf800		// mrs x0, s3_3_c15_c8_0 (L2C_ERR_STS)
	WORD	$0xd53bf901		// mrs x1, s3_3_c15_c9_0 (L2C_ERR_ADR)
	WORD	$0xd53bfa02		// mrs x2, s3_3_c15_c10_0 (L2C_ERR_INF)
	WORD	$0xd51bf800		// msr s3_3_c15_c8_0, x0
	DSB	$15
	ISB	$15
	MOVD	R0, sts+0(FP)
	MOVD	R1, adr+8(FP)
	MOVD	R2, inf+16(FP)
	RET

// func read_ipi_sr() uint64: IPI_SR_EL1, bit 0: an IPI is pending here.
TEXT ·read_ipi_sr(SB),NOSPLIT,$0-8
	WORD	$0xd53df120		// mrs x0, s3_5_c15_c1_1
	MOVD	R0, ret+0(FP)
	RET

// func ack_ipi(): clear it (write 1), before acting on what it announces.
TEXT ·ack_ipi(SB),NOSPLIT,$0
	MOVD	$1, R0
	WORD	$0xd51df120		// msr s3_5_c15_c1_1, x0
	ISB	$15
	RET

// func send_ipi_local(v uint64), send_ipi_global(v uint64): IPI_RR_LOCAL_EL1
// and IPI_RR_GLOBAL_EL1. What the target will read is visible first (DSB).
TEXT ·send_ipi_local(SB),NOSPLIT,$0-8
	MOVD	v+0(FP), R0
	DSB	$15
	WORD	$0xd51df000		// msr s3_5_c15_c0_0, x0
	ISB	$15
	RET

TEXT ·send_ipi_global(SB),NOSPLIT,$0-8
	MOVD	v+0(FP), R0
	DSB	$15
	WORD	$0xd51df020		// msr s3_5_c15_c0_1, x0
	ISB	$15
	RET

// func pmu_fiq_off(): the performance counters raise no FIQ. PMCR0_EL1
// IMODE (10:8) and IACT (11), UPMCR0_EL1 IMODE (18:16) to 0.
TEXT ·pmu_fiq_off(SB),NOSPLIT,$0
	WORD	$0xd539f000		// mrs x0, s3_1_c15_c0_0
	BIC	$0xf00, R0, R0
	WORD	$0xd519f000		// msr s3_1_c15_c0_0, x0
	WORD	$0xd53ff080		// mrs x0, s3_7_c15_c0_4
	BIC	$0x70000, R0, R0
	WORD	$0xd51ff080		// msr s3_7_c15_c0_4, x0
	ISB	$15
	RET

// func daif_mask_irq(), daif_unmask_irq(): PSTATE.I and PSTATE.F on this core.
TEXT ·daif_mask_irq(SB),NOSPLIT,$0
	MSR	$3, DAIFSet
	ISB	$15
	RET

TEXT ·daif_unmask_irq(SB),NOSPLIT,$0
	MSR	$3, DAIFClr
	ISB	$15
	RET

// func wfi()
TEXT ·wfi(SB),NOSPLIT,$0
	DSB	$15
	WFI
	RET
