// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep && arm64

package runtime

import (
	"internal/abi"
	"internal/goarch"
	"runtime/godeep"
	"unsafe"
)

//go:linkname godeepHandleIRQ
func godeepHandleIRQ(flags uint32, f *godeep.InterruptFrame)

// godeepHandleIRQGo runs on mp.gsignal's 32 KiB stack (switched by
// runtime/godeep.HandleIRQ in preempt_godeep_arm64.s) with DAIF.I masked
// and V0..V31/FPSR saved. gp is the interrupted goroutine.
//
// It handles:
//  1. Hardware CPU profiling samples via sigprof.
//  2. Per-core 10 ms timeslice preemption (replaces sysmon's retake).
//  3. Asynchronous preemption injection onto the interrupted goroutine's stack.
//
//go:nowritebarrierrec
func godeepHandleIRQGo(gp *g, flags uint32, f *godeep.InterruptFrame) {
	mp := gp.m
	if mp == nil {
		return
	}

	// 1. Hardware CPU profiling sample.
	if flags&godeep.IRQTick != 0 && prof.hz.Load() != 0 && mp.profilehz != 0 {
		sigprof(uintptr(f.PC), uintptr(f.SP), uintptr(f.LR), gp, mp)
	}

	// 2. Time-slice preemption check for unyielding loops.
	if flags&godeep.IRQTick != 0 && mp.curg == gp && mp.p != 0 && canPreemptM(mp) {
		pp := mp.p.ptr()
		now := nanotime()
		if mp.godeepSchedTick != pp.schedtick {
			mp.godeepSchedTick = pp.schedtick
			mp.godeepSchedWhen = now
		} else if mp.godeepSchedWhen != 0 && now-mp.godeepSchedWhen >= forcePreemptNS {
			gp.preempt = true
			gp.stackguard0 = stackPreempt
			pp.preempt = true
		}
	}

	// 3. Asynchronous preemption injection (mirrors signal_arm64.go pushCall).
	if preemptMSupported && debug.asyncpreemptoff == 0 && wantAsyncPreempt(gp) {
		if ok, newpc := isAsyncSafePoint(gp, uintptr(f.PC), uintptr(f.SP), uintptr(f.LR)); ok {
			sp := f.SP - 16 // SP must remain 16-byte aligned on ARM64
			*(*uint64)(unsafe.Pointer(uintptr(sp))) = f.LR
			*(*uint64)(unsafe.Pointer(uintptr(sp - goarch.PtrSize))) = f.FP
			f.SP = sp
			f.LR = uint64(newpc)
			f.PC = uint64(abi.FuncPCABI0(asyncPreempt))
		}
	}

	if flags&godeep.IRQPreempt != 0 {
		mp.preemptGen.Add(1)
		mp.signalPending.Store(0)
	}
}
