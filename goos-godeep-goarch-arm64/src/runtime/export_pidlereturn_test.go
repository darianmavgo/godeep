// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import "internal/runtime/atomic"

var idlePRound atomic.Uint32 // 1: begin, 2: no P was idle

// IdlePRound waits for ReturnIdleP to have a P, and then stops the world for a
// moment (stop) or has a safe-point round.
func IdlePRound(stop bool) {
	for idlePRound.Load() == 0 {
	}
	switch {
	case idlePRound.Load() == 2:
	case stop:
		startTheWorld(stopTheWorld(stwForTestReadMemStatsSlow))
	default:
		semacquire(&worldsema)
		forEachP(waitReasonGCMarkTermination, func(*p) {})
		semrelease(&worldsema)
	}
	idlePRound.Store(0)
}

// ReturnIdleP takes a P off the idle list, as startm does for an M, lets
// IdlePRound, which runs on another goroutine, begin, and puts the P back. It
// reports whether an idle P was found, and whether the P was still waited for
// once it was back.
func ReturnIdleP(stop bool) (found, waitedFor bool) {
	mp := acquirem()
	systemstack(func() {
		lock(&sched.lock)
		pp, _ := pidleget(0)
		unlock(&sched.lock)
		if pp == nil {
			idlePRound.Store(2)
			return
		}
		found = true
		idlePRound.Store(1)
		for {
			if stop && sched.gcwaiting.Load() || !stop && atomic.Load(&pp.runSafePointFn) != 0 {
				break
			}
			procyield(10)
		}
		lock(&sched.lock)
		pidlereturn(pp)
		if stop {
			waitedFor = pp.status != _Pgcstop
		} else {
			waitedFor = atomic.Load(&pp.runSafePointFn) != 0
		}
		unlock(&sched.lock)
	})
	releasem(mp)
	return
}
