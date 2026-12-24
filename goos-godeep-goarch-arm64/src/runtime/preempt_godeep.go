// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep && arm64

package runtime

import (
	"internal/abi"
	"internal/runtime/atomic"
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

var (
	godeepRetakeBusy atomic.Uint32
	godeepRetakeLast atomic.Int64
)

// godeepRetake is retake's timeslice half (proc.go) for boards without a
// timer interrupt (godeep.Retake). It runs on an idle core's g0 inside
// semasleep, so it must not lock (lock2 sleeps in semasleep), allocate or
// grow its stack: it reads allp without allpLock. procresize rewrites
// allp only while the world is stopped (sched.gcwaiting), and then this
// does nothing; a P it reads stays valid memory (Ps are never freed).
// pp.sysmontick is free for it: godeep has no sysmon.
//
//go:nowritebarrierrec
//go:nosplit
func godeepRetake() {
	now := nanotime()
	if now-godeepRetakeLast.Load() < 1000*1000 || !godeepRetakeBusy.CompareAndSwap(0, 1) {
		return
	}
	godeepRetakeLast.Store(now)
	if !sched.gcwaiting.Load() {
		godeepRetakes.Add(1)
		ps := allp
		for i := 0; i < len(ps); i++ {
			pp := ps[i]
			if pp == nil || atomic.Load(&pp.status) != _Prunning {
				continue
			}
			pd := &pp.sysmontick
			if t := pp.schedtick; pd.schedtick != t {
				pd.schedtick = t
				pd.schedwhen = now
			} else if pd.schedwhen != 0 && now-pd.schedwhen >= forcePreemptNS {
				godeepPreemptOne(pp)
				pd.schedwhen = now
			}
		}
	}
	godeepRetakeBusy.Store(0)
}

// godeepPreemptOne is preemptone, nosplit, with preemptM's IPI only if
// the board has one.
//
//go:nowritebarrierrec
//go:nosplit
func godeepPreemptOne(pp *p) {
	mp := pp.m.ptr()
	if mp == nil || mp == getg().m {
		return
	}
	gp := mp.curg
	if gp == nil || gp == mp.g0 {
		return
	}
	gp.preempt = true
	gp.stackguard0 = stackPreempt
	pp.preempt = true
	godeepPreempts.Add(1)
	if godeep.Preempt != nil && mp.signalPending.CompareAndSwap(0, 1) {
		godeep.Preempt(mp.procid)
	}
}

// godeepLeaveP is godeep.LeaveP: called on a core that died of a fatal error
// and only spins from now on.
func godeepLeaveP() {
	systemstack(func() {
		// No collection may start, and one that runs can't end (it would
		// scan the stack this core ran on): nobody is to help with it.
		memstats.enablegc = false
		atomic.Store(&gcBlackenEnabled, 0)
		mp := getg().m
		if mp.p == 0 {
			return
		}
		mp.mallocing = 0
		handoffp(releasep())
	})
}
