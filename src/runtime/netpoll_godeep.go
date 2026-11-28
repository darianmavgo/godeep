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

// Bare-metal netpoll for GOOS=godeep.
//
// Go's scheduler keeps at most one idle M in netpoll(delay) waiting for the
// earliest timer deadline (or a hardware IRQ relayed via os/signal.Relay),
// while all other idle Ms release their Ps and park in stopm() -> semasleep(-1)
// until wakep()/startm() unparks them with a targeted godeep.Wake(mp.procid).
//
// This preserves standard Go scheduler invariants:
//   - Parked Ms release their Ps, so STW marks idle Ps _Pgcstop immediately
//     without waking parked cores.
//   - wakep() finds idle Ps and wakes distinct parked Ms via semawakeup.
//   - If the only idle M is in netpoll when new work arrives, newm() hits the
//     hardware core cap and calls netpollBreak() to wake the poller immediately.

var (
	netpollWoken atomic.Uint32
	netpollM     atomic.Uintptr // *m currently sleeping in netpoll, or 0
)

func netpollinit() {
	// Keep netpollWaiters > 0 so findRunnable always elects one idle M to wait
	// for hardware IRQs and timers in netpoll instead of parking every M in
	// stopm() (which would trigger checkdead when all goroutines wait on IRQs).
	netpollWaiters.Store(1)
	if sched.lastpoll.Load() == 0 {
		sched.lastpoll.Store(1)
	}
}

func netpollIsPollDescriptor(fd uintptr) bool {
	return false
}

func netpollopen(fd uintptr, pd *pollDesc) int32 {
	return 0
}

func netpollclose(fd uintptr) int32 {
	return 0
}

func netpollarm(pd *pollDesc, mode int) {
}

// netpollBreak interrupts a core sleeping in netpoll.
// Must be nosplit and lock-free because sigRelay calls it from IRQ context.
//
//go:nosplit
//go:nowritebarrierrec
func netpollBreak() {
	netpollWoken.Store(1)
	if mp := (*m)(unsafe.Pointer(netpollM.Load())); mp != nil {
		if godeep.Wake != nil {
			if godeep.ProcID == nil || mp.procid != godeep.ProcID() {
				godeep.Wake(mp.procid)
			}
		}
	}
}

// netpoll waits up to delay ns (delay < 0: indefinitely; delay == 0: poll)
// for relayed IRQ signals, timer deadlines, or netpollBreak().
func netpoll(delay int64) (gList, int32) {
	var toRun gList
	if gp := sigReady(); gp != nil {
		toRun.push(gp)
		return toRun, 0
	}
	if delay == 0 {
		return toRun, 0
	}

	var deadline int64
	if delay > 0 {
		deadline = nanotime() + delay
	} else {
		deadline = 0 // no timer pending: sleep until IRQ/break/maxIdle
	}

	mp := getg().m
	// Dekker with netpollBreak() / sigRelay(): publish netpollM before
	// checking netpollWoken and sigReady.
	netpollM.Store(uintptr(unsafe.Pointer(mp)))
	if gp := sigReady(); gp != nil {
		netpollM.Store(0)
		toRun.push(gp)
		return toRun, 0
	}
	if netpollWoken.Swap(0) != 0 {
		netpollM.Store(0)
		return toRun, 0
	}
	if godeep.Idle != nil {
		godeep.Idle(deadline)
	}
	netpollM.Store(0)
	netpollWoken.Store(0)

	if gp := sigReady(); gp != nil {
		toRun.push(gp)
	}
	return toRun, 0
}
