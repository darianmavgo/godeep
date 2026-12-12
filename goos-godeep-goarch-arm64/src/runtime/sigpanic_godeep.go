// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep && arm64

package runtime

import _ "unsafe" // go:linkname

// godeep: CPU faults as Go panics on bare metal, like the signal-based
// ports. A board's synchronous exception vector jumps to godeepFault
// (sigpanic_godeep_arm64.s) on the faulting goroutine's stack; it records
// the fault in g, restores the interrupted code's interrupt mask, arranges
// the stack as sigctxt.preparePanic does and enters sigpanic, so the
// unwinder treats the faulting frame as stopped by a trap (FuncID_sigpanic)
// and a deferred recover in that goroutine stops the panic.
//
// g.sigcode0 is ESR_EL1, g.sigcode1 FAR_EL1, g.sigpc ELR_EL1.

const (
	ecUnknown     = 0x00 // undefined instruction
	ecInstrAbort  = 0x20 // from a lower EL
	ecInstrAbortE = 0x21 // from the same EL
	ecPCAlign     = 0x22
	ecDataAbort   = 0x24
	ecDataAbortE  = 0x25
	ecSPAlign     = 0x26
)

// sigFault is g.sig for a CPU fault: non-zero, so an unrecovered fault
// prints "[signal fault code=ESR addr=FAR pc=PC]" (dopanic_m) above the
// traceback, like the signal ports' SIGSEGV line. Recovery clears it.
const sigFault = 1

func sigpanic() {
	gp := getg()
	gp.sig = sigFault
	if !canpanic() {
		print("fault: esr=", hex(gp.sigcode0), " far=", hex(gp.sigcode1), " pc=", hex(gp.sigpc), "\n")
		throw("unexpected fault during runtime execution")
	}
	switch gp.sigcode0 >> 26 & 0x3f {
	case ecDataAbort, ecDataAbortE, ecInstrAbort, ecInstrAbortE:
		if gp.sigcode1 < 0x1000 {
			panicmem()
		}
		panicmemAddr(gp.sigcode1)
	case ecPCAlign, ecSPAlign:
		panic(errorString("unaligned PC or stack pointer"))
	case ecUnknown:
		panic(errorString("illegal instruction"))
	}
	print("fault: esr=", hex(gp.sigcode0), " far=", hex(gp.sigcode1), " pc=", hex(gp.sigpc), "\n")
	throw("unexpected fault")
}

// godeepFault (sigpanic_godeep_arm64.s) is entered from TamaGo's exception
// vectors (github.com/usbarmory/godeep/arm64, fault_godeep.s).
//
//go:linkname godeepFault
func godeepFault()
