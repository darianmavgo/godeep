//go:build godeep && arm64 && goboot

#include "textflag.h"

// func jump(entry, x0, clean, n uint64)
TEXT ·jump(SB),NOSPLIT|NOFRAME,$0-32
	MOVD	entry+0(FP), R4
	MOVD	x0+8(FP), R5
	MOVD	clean+16(FP), R2
	MOVD	n+24(FP), R3
	MSR	$0xf, DAIFSet
	BIC	$63, R2, R2
	ADD	$63, R3, R3
	CBZ	R3, cleaned
clean:
	WORD	$0xd50b7e22		// dc civac, x2
	ADD	$64, R2, R2
	SUBS	$64, R3, R3
	BHI	clean
cleaned:
	DSB	$15
	WORD	$0xd508751f		// ic iallu
	DSB	$15
	ISB	$15
	MRS	SCTLR_EL1, R0		// SCTLR_EL2 through E2H
	MOVD	$((1<<0)|(1<<2)|(1<<12)), R1	// M, C, I
	BIC	R1, R0, R0
	MSR	R0, SCTLR_EL1
	ISB	$15
	WORD	$0xd508871f		// tlbi vmalle1 (EL2&0 through E2H)
	DSB	$15
	ISB	$15
	MOVD	R5, R0
	MOVD	ZR, R1
	MOVD	ZR, R2
	MOVD	ZR, R3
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
