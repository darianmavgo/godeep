// Copyright 2025 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep

package runtime

import (
	"internal/runtime/atomic"
	"internal/runtime/sys"
	"runtime/godeep"
)

// godeep: with several cores (goos.Task), TamaGo's Ms never park: an idle
// M sleeps in godeep.Idle still holding its P. Go's wake-up paths assume an
// idle P (or a spinning M) takes new work, so before these changes an idle
// core noticed work queued elsewhere, a stop-the-world or a GC worker
// request only when its own idle sleep ended (often a second later):
//
//   - godeepIdleMask has a bit per idle core (procid); wakep, finding no
//     idle P, wakes one of them with godeep.Wake (godeepKick) so it steals
//     the new work at once;
//   - preemptall (stop-the-world, safe points) wakes every idle core
//     (godeepKickAll), and preemptone wakes an idle target (godeepWakeM);
//   - while another core runs, idle sleeps last at most godeepIdleCap.
//
// There is still no preemption of a goroutine that never yields: that
// needs a timer interrupt on every core.

var godeepIdleMask atomic.Uint64

// godeepIdleCap bounds an idle sleep while another core is busy.
const godeepIdleCap = 10 * 1000 * 1000 // 10 ms

// beforeIdle gets called by the scheduler if no goroutine is awake.
//
//go:yeswritebarrierrec
func beforeIdle(now, pollUntil int64) (gp *g, otherReady bool) {
	if gp = sigReady(); gp != nil {
		return gp, false
	}

	if godeep.Idle != nil {
		id := getg().m.procid
		bit := uint64(0)
		if godeep.Wake != nil && id < 64 {
			bit = 1 << id
			godeepMask(bit, true)
		}
		// Dekker with godeepKick: the bit is set before looking for
		// work, wakers queue work before reading the mask.
		if bit == 0 || !godeepWorkPending() {
			// While another core runs, sleep at most godeepIdleCap: a
			// wake-up that still goes astray then costs milliseconds,
			// not the time to this core's next timer.
			if bit != 0 && sys.OnesCount64(godeepIdleMask.Load()) < int(gomaxprocs) {
				if now == 0 {
					now = nanotime()
				}
				if pollUntil == 0 || pollUntil > now+godeepIdleCap {
					pollUntil = now + godeepIdleCap
				}
			}
			godeep.Idle(pollUntil)
		}
		if bit != 0 {
			godeepMask(bit, false)
		}
	}

	if now > 0 {
		sched.idleTime.Add(nanotime() - now)
	}

	// always return otherReady to ensure that no M is ever dropped
	return nil, true
}

func godeepMask(bit uint64, set bool) {
	for {
		old := godeepIdleMask.Load()
		v := old &^ bit
		if set {
			v = old | bit
		}
		if godeepIdleMask.CompareAndSwap(old, v) {
			return
		}
	}
}

// godeepWorkPending reports runnable goroutines in any run queue.
func godeepWorkPending() bool {
	if sched.runq.size != 0 {
		return true
	}
	for _, pp := range allp {
		if pp != nil && !runqempty(pp) {
			return true
		}
	}
	return false
}

// godeepKick wakes one idle core other than this one (wakep found no idle
// P to start an M on).
//
//go:nosplit
func godeepKick() {
	if godeep.Wake == nil {
		return
	}
	self := getg().m.procid
	for mask := godeepIdleMask.Load(); mask != 0; {
		id := uint64(sys.TrailingZeros64(mask))
		mask &^= 1 << id
		if id != self {
			godeep.Wake(id)
			return
		}
	}
}

// godeepKickAll wakes every idle core but this one: a stop-the-world or
// safe-point request (preemptall) must reach Ms idling with their Ps.
//
//go:nosplit
func godeepKickAll() {
	if godeep.Wake == nil {
		return
	}
	self := getg().m.procid
	for mask := godeepIdleMask.Load(); mask != 0; {
		id := uint64(sys.TrailingZeros64(mask))
		mask &^= 1 << id
		if id != self {
			godeep.Wake(id)
		}
	}
}

// godeepWakeM wakes mp's core if it's idle (preemptone on an M that is in
// findRunnable: GC worker enlisting, safe points).
//
//go:nosplit
func godeepWakeM(mp *m) {
	if godeep.Wake != nil && mp.procid < 64 && godeepIdleMask.Load()&(1<<mp.procid) != 0 {
		godeep.Wake(mp.procid)
	}
}

func checkTimeouts() {}
