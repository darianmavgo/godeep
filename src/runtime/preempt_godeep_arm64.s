// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep && arm64

#include "go_asm.h"
#include "textflag.h"

// func runtime/godeep.HandleIRQ(flags uint32, f *godeep.InterruptFrame)
//
// Entered from arch/arm64's handleInterrupt on the core's private IRQ stack
// with DAIF.I masked and g = the interrupted goroutine.
// Switches to gp.m.gsignal (32 KiB Go stack), saves V0..V31 and FPSR so
// Go code inside sigprof / isAsyncSafePoint cannot clobber the interrupted
// goroutine's SIMD/FP state, calls godeepHandleIRQGo, restores FP/SIMD,
// and returns to the IRQ stack.
TEXT runtime·godeepHandleIRQ(SB),NOSPLIT|NOFRAME,$0-16
	CBZ	g, ret
	MOVD	g_m(g), R3
	CBZ	R3, ret
	MOVD	m_gsignal(R3), R4
	CBZ	R4, ret
	CMP	g, R4
	BEQ	ret			// already on gsignal; never re-enter

	// Read ABI0 arguments before switching RSP.
	MOVWU	flags+0(FP), R1
	MOVD	f+8(FP), R2

	// Switch to top of gsignal stack (32 KiB, 16-byte aligned).
	MOVD	(g_stack+stack_hi)(R4), R5
	AND	$~15, R5
	SUB	$576, R5		// 64 bytes header + 512 bytes V0..V31

	MOVD	RSP, R6
	MOVD	R6, 0(R5)
	MOVD	g, 8(R5)
	MOVD	R29, 16(R5)
	MOVD	R30, 24(R5)
	MOVD	FPSR, R6
	MOVD	R6, 32(R5)

	ADD	$64, R5, R6
	VST1.P	[V0.B16, V1.B16, V2.B16, V3.B16], 64(R6)
	VST1.P	[V4.B16, V5.B16, V6.B16, V7.B16], 64(R6)
	VST1.P	[V8.B16, V9.B16, V10.B16, V11.B16], 64(R6)
	VST1.P	[V12.B16, V13.B16, V14.B16, V15.B16], 64(R6)
	VST1.P	[V16.B16, V17.B16, V18.B16, V19.B16], 64(R6)
	VST1.P	[V20.B16, V21.B16, V22.B16, V23.B16], 64(R6)
	VST1.P	[V24.B16, V25.B16, V26.B16, V27.B16], 64(R6)
	VST1.P	[V28.B16, V29.B16, V30.B16, V31.B16], 64(R6)

	// ABIInternal args: R0 = interrupted gp, R1 = flags, R2 = f.
	MOVD	g, R0
	MOVD	R4, g
	MOVD	R5, RSP
	MOVD	$0, R29
	BL	runtime·godeepHandleIRQGo<ABIInternal>(SB)

	MOVD	RSP, R5
	ADD	$64, R5, R6
	VLD1.P	64(R6), [V0.B16, V1.B16, V2.B16, V3.B16]
	VLD1.P	64(R6), [V4.B16, V5.B16, V6.B16, V7.B16]
	VLD1.P	64(R6), [V8.B16, V9.B16, V10.B16, V11.B16]
	VLD1.P	64(R6), [V12.B16, V13.B16, V14.B16, V15.B16]
	VLD1.P	64(R6), [V16.B16, V17.B16, V18.B16, V19.B16]
	VLD1.P	64(R6), [V20.B16, V21.B16, V22.B16, V23.B16]
	VLD1.P	64(R6), [V24.B16, V25.B16, V26.B16, V27.B16]
	VLD1.P	64(R6), [V28.B16, V29.B16, V30.B16, V31.B16]

	MOVD	32(R5), R6
	MOVD	R6, FPSR
	MOVD	24(R5), R30
	MOVD	16(R5), R29
	MOVD	8(R5), g
	MOVD	0(R5), R6
	MOVD	R6, RSP
ret:
	RET
