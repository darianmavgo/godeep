// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep

#include "go_asm.h"
#include "textflag.h"

// godeep: godeepFault turns a synchronous exception taken from Go code at
// EL1 into a call to sigpanic (sigpanic_godeep.go). A board's exception
// vector jumps here, still inside the exception, on the faulting
// goroutine's stack (g in R28), with
//
//	R0 = FAR_EL1, R1 = ELR_EL1 (faulting PC), R2 = ESR_EL1,
//	R3 = SPSR_EL1, R30 = the interrupted code's LR.
//
// The exception is never returned from (no ERET): like a signal handler
// that injects sigpanic, it continues in Go as if the faulting
// instruction had called sigpanic.
TEXT runtime·godeepFault(SB),NOSPLIT|NOFRAME,$0
	MOVD	R2, g_sigcode0(g)
	MOVD	R0, g_sigcode1(g)
	MOVD	R1, g_sigpc(g)
	// Taking the exception masked interrupts: back to the interrupted
	// code's mask (SPSR and DAIF keep D, A, I, F in bits 9:6).
	AND	$0x3c0, R3, R3
	MSR	R3, DAIF
	// As sigctxt.preparePanic (signal_arm64.go): always save LR on the
	// stack, so panics in leaf functions unwind, and a frame pointer below
	// it; then make it look like the faulting PC called sigpanic (unless
	// the PC is 0: a call through a nil func, whose caller is in LR).
	SUB	$16, RSP
	MOVD	R30, (RSP)
	MOVD	R29, -8(RSP)
	CBZ	R1, nopush
	MOVD	R1, R30
nopush:
	B	runtime·sigpanic<ABIInternal>(SB)
