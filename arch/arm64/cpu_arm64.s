//go:build godeep && arm64

#include "go_asm.h"
#include "textflag.h"

#define SY  $15
#define ISH $11

#define IRQ_STACK_SIZE 2048
GLOBL	·irqStack(SB),NOPTR,$IRQ_STACK_SIZE

// func exit(code int32)
TEXT ·exit(SB),NOSPLIT,$0-4
loop:
	WFI
	B	loop

// func set_vbar(addr uint64)
TEXT ·set_vbar(SB),NOSPLIT,$0-8
	MOVD	addr+0(FP), R0
	MSR	R0, VBAR_EL1
	ISB	SY
	RET

// func read_el() uint64
TEXT ·read_el(SB),NOSPLIT,$0-8
	MRS	CurrentEL, R0
	MOVD	R0, ret+0(FP)
	RET

// func irq_enable()
TEXT ·irq_enable(SB),NOSPLIT,$0
	MSR	$0b0011, DAIFClr
	RET

// func irq_disable()
TEXT ·irq_disable(SB),NOSPLIT,$0
	MSR	$0b0011, DAIFSet
	RET

// func wfi()
TEXT ·wfi(SB),NOSPLIT,$0
	WFI
	RET

// handleException handles EL1 synchronous and SError exceptions.
// Synchronous faults from Go goroutines route to runtime.godeepFault -> sigpanic.
TEXT ·handleException(SB),NOSPLIT|NOFRAME,$0
	MOVD	R30, R4
	BL	·faultPanic(SB)
	MOVD	R4, R30
	MRS	ELR_EL1, R0
	MOVD	R0, 8(RSP)
	JMP	·systemException(SB)

// faultPanic forwards goroutine synchronous faults to runtime.godeepFault.
// Returns to the fatal path when FaultPanics is off, g == nil, or the
// exception class isn't a goroutine-recoverable fault.
TEXT ·faultPanic(SB),NOSPLIT|NOFRAME,$0
	MOVBU	·FaultPanics(SB), R0
	CBZ	R0, fatal
	CBZ	g, fatal
	MRS	ESR_EL1, R2
	LSR	$26, R2, R0
	AND	$0x3f, R0, R0
	CBZ	R0, ok			// undefined instruction
	CMP	$0x20, R0		// instruction aborts (0x20, 0x21), PC alignment (0x22)
	BLO	fatal
	CMP	$0x22, R0
	BLS	ok
	CMP	$0x24, R0		// data aborts (0x24, 0x25), SP alignment (0x26)
	BLO	fatal
	CMP	$0x26, R0
	BHI	fatal
ok:
	MRS	FAR_EL1, R0
	MRS	ELR_EL1, R1
	MRS	SPSR_EL1, R3
	MOVD	R4, R30
	B	runtime·godeepFault(SB)
fatal:
	RET

// handleInterrupt runs on the dedicated IRQ stack, invokes IRQHandler, and
// relays IRQ_SIGNAL when requested.
TEXT ·handleInterrupt(SB),NOSPLIT|NOFRAME,$0
	MOVD	$·irqStack+IRQ_STACK_SIZE(SB), R18_PLATFORM
	AND	$~15, R18_PLATFORM

	// swap RSP and R18_PLATFORM
	SUB	R18_PLATFORM, RSP, R18_PLATFORM
	SUB	R18_PLATFORM, RSP, RSP
	ADD	R18_PLATFORM, RSP, R18_PLATFORM

	SUB	$(17*16), RSP
	MOVD	R18_PLATFORM, (16*16+8)(RSP)

	STP	(R0, R1), (1*16)(RSP)
	STP	(R2, R3), (2*16)(RSP)
	STP	(R4, R5), (3*16)(RSP)
	STP	(R6, R7), (4*16)(RSP)
	STP	(R8, R9), (5*16)(RSP)
	STP	(R10, R11), (6*16)(RSP)
	STP	(R12, R13), (7*16)(RSP)
	STP	(R14, R15), (8*16)(RSP)
	STP	(R16, R17), (9*16)(RSP)
	STP	(R19, R20), (10*16)(RSP)
	STP	(R21, R22), (11*16)(RSP)
	STP	(R23, R24), (12*16)(RSP)
	STP	(R25, R26), (13*16)(RSP)
	STP	(R27, g), (14*16)(RSP)
	STP	(R29, R30), (15*16)(RSP)
	MOVD	NZCV, R0
	MOVD	R0, (16*16)(RSP)

	CALL	·irqDispatch(SB)
	MOVD	8(RSP), R0
	CMP	$2, R0			// IRQHandled
	BEQ	done

	MOVD	$(const_IRQ_SIGNAL), R0
	MOVD	R0, 8(RSP)
	CALL	os∕signal·Relay(SB)

	MOVD	·IRQHandler(SB), R0
	CBNZ	R0, done		// board IRQHandler acknowledged: keep unmasked

	MRS	SPSR_EL1, R0
	ORR	$(1<<7|1<<6), R0	// mask I and F
	MSR	R0, SPSR_EL1
done:
	MOVD	(16*16)(RSP), R0
	MOVD	R0, NZCV
	LDP	(15*16)(RSP), (R29, R30)
	LDP	(14*16)(RSP), (R27, g)
	LDP	(13*16)(RSP), (R25, R26)
	LDP	(12*16)(RSP), (R23, R24)
	LDP	(11*16)(RSP), (R21, R22)
	LDP	(10*16)(RSP), (R19, R20)
	LDP	(9*16)(RSP), (R16, R17)
	LDP	(8*16)(RSP), (R14, R15)
	LDP	(7*16)(RSP), (R12, R13)
	LDP	(6*16)(RSP), (R10, R11)
	LDP	(5*16)(RSP), (R8, R9)
	LDP	(4*16)(RSP), (R6, R7)
	LDP	(3*16)(RSP), (R4, R5)
	LDP	(2*16)(RSP), (R2, R3)
	LDP	(1*16)(RSP), (R0, R1)

	MOVD	(16*16+8)(RSP), R18_PLATFORM
	MOVD	R18_PLATFORM, RSP
	ERET

// func cache_enable()
TEXT ·cache_enable(SB),NOSPLIT,$0
	MRS	SCTLR_EL1, R0
	ORR	$1<<12, R0		// I-cache
	ORR	$1<<2, R0		// D-cache
	MSR	R0, SCTLR_EL1
	ISB	SY
	RET

// func cache_disable()
TEXT ·cache_disable(SB),NOSPLIT,$0
	MRS	SCTLR_EL1, R0
	BIC	$1<<12, R0
	BIC	$1<<2, R0
	MSR	R0, SCTLR_EL1
	ISB	SY
	RET

// func cache_line_size() uint64
TEXT ·cache_line_size(SB),NOSPLIT,$0-8
	MRS	CTR_EL0, R0
	UBFX	$16, R0, $4, R0
	MOVD	$4, R1
	LSL	R0, R1, R0
	MOVD	R0, ret+0(FP)
	RET

// func cache_clean_data(start, end, line uint64)
TEXT ·cache_clean_data(SB),NOSPLIT,$0-24
	MOVD	start+0(FP), R0
	MOVD	end+8(FP), R1
	MOVD	line+16(FP), R2
clean:
	DC	CVAC, R0
	ADD	R2, R0, R0
	CMP	R1, R0
	BLO	clean
	DSB	SY
	RET

// func cache_invalidate_data(start, end, line uint64)
TEXT ·cache_invalidate_data(SB),NOSPLIT,$0-24
	MOVD	start+0(FP), R0
	MOVD	end+8(FP), R1
	MOVD	line+16(FP), R2
inv:
	DC	IVAC, R0
	ADD	R2, R0, R0
	CMP	R1, R0
	BLO	inv
	DSB	SY
	RET

// func icache_invalidate_range(start, end, line uint64)
TEXT ·icache_invalidate_range(SB),NOSPLIT,$0-24
	MOVD	start+0(FP), R0
	MOVD	end+8(FP), R1
	MOVD	line+16(FP), R2
	MOVD	R0, R3
dc:
	DC	CVAU, R3
	ADD	R2, R3, R3
	CMP	R1, R3
	BLO	dc
	DSB	ISH
ic:
	WORD	$0xd50b7520		// IC IVAU, X0
	ADD	R2, R0, R0
	CMP	R1, R0
	BLO	ic
	DSB	ISH
	ISB	SY
	RET

// func read_cntfrq() uint32
TEXT ·read_cntfrq(SB),NOSPLIT,$0-4
	ISB	SY
	MRS	CNTFRQ_EL0, R0
	MOVW	R0, ret+0(FP)
	RET

// func read_cntpct() uint64
TEXT ·read_cntpct(SB),NOSPLIT,$0-8
	ISB	SY
	MRS	CNTPCT_EL0, R0
	MOVD	R0, ret+0(FP)
	RET

// func write_cntptval(val uint32, enable bool)
TEXT ·write_cntptval(SB),NOSPLIT,$0-5
	MOVWU	val+0(FP), R0
	MOVB	enable+4(FP), R1
	MSR	R0, CNTP_TVAL_EL0
	MSR	R1, CNTP_CTL_EL0
	ISB	SY
	RET
