// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep

package runtime

import (
	"internal/runtime/atomic"
	"runtime/godeep"
	"unsafe"
)

var (
	godeepRetakes  atomic.Uint64
	godeepPreempts atomic.Uint64
)

// godeepSchedSnapshot is godeep.SchedSnapshot: a lock-free read of sched,
// allp and allm, like the runtime's own crash dumps. allp is only
// rewritten with the world stopped and Ps and Ms are never freed, so
// every pointer read here stays valid memory; values may be mid-change.
//
//go:nowritebarrierrec
//go:nosplit
func godeepSchedSnapshot(s *godeep.SchedState) {
	s.Now = nanotime()
	s.GCWaiting = sched.gcwaiting.Load()
	s.StopWait = sched.stopwait
	s.SafeWait = sched.safePointWait
	s.NPIdle = sched.npidle.Load()
	s.NMSpinning = sched.nmspinning.Load()
	s.NMIdle = sched.nmidle
	s.GlobalRunQ = sched.runq.size
	s.GOMAXPROCS = gomaxprocs
	s.GCCycles = work.cycles.Load()
	s.Retakes = godeepRetakes.Load()
	s.Preempts = godeepPreempts.Load()
	s.NP, s.NM, s.MoreP, s.MoreM = 0, 0, 0, 0
	ps := allp
	for i := 0; i < len(ps); i++ {
		pp := ps[i]
		if pp == nil {
			continue
		}
		if s.NP == len(s.P) {
			s.MoreP++
			continue
		}
		sp := &s.P[s.NP]
		s.NP++
		sp.ID = pp.id
		sp.Status = atomic.Load(&pp.status)
		sp.SchedTick = pp.schedtick
		sp.RunQ = atomic.Load(&pp.runqtail) - atomic.Load(&pp.runqhead)
		if pp.runnext != 0 {
			sp.RunQ++
		}
		sp.M = -1
		if mp := pp.m.ptr(); mp != nil {
			sp.M = mp.id
		}
		sp.Preempt = pp.preempt
		sp.SafePoint = atomic.Load(&pp.runSafePointFn) != 0
	}
	for mp := (*m)(atomic.Loadp(unsafe.Pointer(&allm))); mp != nil; mp = mp.alllink {
		if s.NM == len(s.M) {
			s.MoreM++
			continue
		}
		sm := &s.M[s.NM]
		s.NM++
		sm.ID = mp.id
		sm.ProcID = mp.procid
		sm.P = -1
		if pp := mp.p.ptr(); pp != nil {
			sm.P = pp.id
		}
		sm.Spinning = mp.spinning
		sm.Blocked = mp.blocked
		sm.Locks = mp.locks
		gp := mp.curg
		sm.HasG = gp != nil
		if gp != nil {
			godeepSnapG(&sm.G, gp)
		}
	}
}

//go:nowritebarrierrec
//go:nosplit
func godeepSnapG(sg *godeep.SnapG, gp *g) {
	sg.ID = gp.goid
	st := gp.atomicstatus.Load() &^ _Gscan
	sg.Status = st
	sg.Wait = 0
	if st == _Gwaiting {
		sg.Wait = uint8(gp.waitreason)
	}
	sg.StartPC = gp.startpc
	sg.AtPC = 0
	if st != _Grunning {
		sg.AtPC = gp.sched.pc
	}
	sg.Preempt = gp.preempt
}

// godeepWaitReason is godeep.WaitReason.
//
//go:nosplit
func godeepWaitReason(r uint8) string {
	if r == 0 {
		return ""
	}
	return waitReason(r).String()
}

// godeepFuncName is the function at pc, from the symbol table (no
// allocation), or "".
//
//go:nosplit
func godeepFuncName(pc uintptr) string {
	if pc == 0 {
		return ""
	}
	f := findfunc(pc)
	if !f.valid() {
		return ""
	}
	return funcname(f)
}
