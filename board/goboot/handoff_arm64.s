//go:build godeep && arm64 && goboot

#include "textflag.h"

// func jump(entry, x0, clean, n uint64)
TEXT ·jump(SB),NOSPLIT|NOFRAME,$0-32
	MOVD	entry+0(FP), R4
	MOVD	x0+8(FP), R5
	MOVD	clean+16(FP), R2
	MOVD	n+24(FP), R3
	MSR	$0xf, DAIFSet
	CBZ	R3, cleaned
	ADD	R2, R3, R3		// end
	BIC	$63, R2, R2
clean:
	CMP	R3, R2
	BHS	cleaned
	WORD	$0xd50b7e22		// dc civac, x2
	ADD	$64, R2, R2
	B	clean
cleaned:
	DSB	$15
	MRS	SCTLR_EL1, R0		// SCTLR_EL2 through E2H
	MOVD	$((1<<0)|(1<<2)|(1<<12)), R1	// M, C, I
	BIC	R1, R0, R0
	MSR	R0, SCTLR_EL1
	ISB	$15

	// Clean and invalidate all data cache levels by set/way (m1n1
	// mmu_shutdown / dcsw_op_all(DCSW_OP_DCCISW)), so no stale lines from
	// GoBoot's Normal-WB RAM map can mask what the next stage writes with
	// its MMU off before turning its caches on. Preserves R4 (entry), R5 (x0).
	WORD	$0xd5390029		// mrs x9, clidr_el1
	MOVD	R9, R19
	UBFX	$24, R19, $3, R3	// LoC
	LSL	$1, R3, R3		// last cache level << 1
	CBZ	R3, dcsw_done
	MOVD	ZR, R10			// current cache level << 1
	MOVW	$1, R8
dcsw_loop1:
	ADD	R10>>1, R10, R2		// 3 * level
	LSR	R2, R19, R1
	AND	$7, R1, R1		// Ctype for this level
	CMP	$2, R1
	BLO	dcsw_level_done		// no cache or I-cache only
	WORD	$0xd51a000a		// msr csselr_el1, x10
	ISB	$15
	WORD	$0xd5390001		// mrs x1, ccsidr_el1
	AND	$7, R1, R2
	ADD	$4, R2, R2		// log2(line bytes)
	UBFX	$3, R1, $10, R12	// max way
	CLZW	R12, R13
	LSLW	R13, R12, R9		// aligned max way (upper 32 bits zero)
	LSLW	R13, R8, R16		// way decrement (upper 32 bits zero)
	ORRW	R10, R9, R9		// level | max way
	UBFX	$13, R1, $15, R6	// max set
	LSLW	R2, R8, R17		// set decrement
	DSB	$15
dcsw_loop2:
	LSLW	R2, R6, R7		// aligned max set
dcsw_loop3:
	ORRW	R7, R9, R11		// level | way | set
	WORD	$0xd5087e4b		// dc cisw, x11
	SUBSW	R17, R7, R7
	BHS	dcsw_loop3
	SUBS	R16, R9, R9
	BHS	dcsw_loop2
dcsw_level_done:
	ADD	$2, R10, R10
	CMP	R10, R3			// R3 - R10; continue while R3 > R10
	BHI	dcsw_loop1
	WORD	$0xd51a001f		// msr csselr_el1, xzr
	DSB	$15
	ISB	$15
dcsw_done:
	WORD	$0xd508751f		// ic iallu
	DSB	$15
	WORD	$0xd50c871f		// tlbi alle2
	WORD	$0xd508871f		// tlbi vmalle1 (EL2&0 through E2H)
	DSB	$15
	ISB	$15
	MOVD	R5, R0
	MOVD	ZR, R1
	MOVD	ZR, R2
	MOVD	ZR, R3
	MOVD	ZR, R23			// ensure next stage does not see RELOCATED
	B	(R4)

// func clean_range(addr, n uint64): dc civac over [addr, addr+n), then dsb.
TEXT ·clean_range(SB),NOSPLIT,$0-16
	MOVD	addr+0(FP), R2
	MOVD	n+8(FP), R3
	ADD	R2, R3, R3		// end
	BIC	$63, R2, R2
loop:
	CMP	R3, R2
	BHS	done
	WORD	$0xd50b7e22		// dc civac, x2
	ADD	$64, R2, R2
	B	loop
done:
	DSB	$15
	RET
