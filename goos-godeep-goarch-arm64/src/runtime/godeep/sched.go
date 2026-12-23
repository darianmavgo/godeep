// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package godeep

// Scheduler snapshots, for a board's hang monitor (board/applem1 smpwatch):
// what each P and M is doing, read without locks so it works while the
// scheduler itself is stuck (a stop-the-world that never completes, a
// goroutine that never yields). Values can be mid-update, as in a crash
// dump: good enough to say which goroutine holds which core.

// Snapshot sizes: Ps and Ms beyond these are counted, not described.
const (
	SnapMaxP = 16
	SnapMaxM = 32
)

// SnapG describes a goroutine. A snapshot holds no pointers (an idle
// core has no P, so it can't run write barriers): names are PCs, for
// FuncName, and the wait reason a number, for WaitReason.
type SnapG struct {
	ID      uint64
	Status  uint32  // runtime _G* status, without _Gscan
	Wait    uint8   // wait reason if waiting (0 if none)
	StartPC uintptr // the goroutine's function
	AtPC    uintptr // its saved PC (only while not running)
	Preempt bool    // preemption requested
}

// SnapP describes a P.
type SnapP struct {
	ID        int32
	Status    uint32 // _Pidle, _Prunning, _Psyscall, _Pgcstop, _Pdead
	SchedTick uint32 // goes up at every scheduling on it
	RunQ      uint32 // goroutines in its local run queue (+1 for runnext)
	M         int64  // the M holding it, -1 if none
	Preempt   bool
	SafePoint bool // it still has to run the safe-point function (forEachP)
}

// SnapM describes an M (one per core on godeep).
type SnapM struct {
	ID       int64
	ProcID   uint64 // the core (ProcID)
	P        int32  // its P, -1 if none
	Spinning bool
	Blocked  bool // asleep on a note (idle)
	Locks    int32
	HasG     bool
	G        SnapG // its current goroutine, if HasG
}

// SchedState is one snapshot.
type SchedState struct {
	Now        int64 // nanotime
	GCWaiting  bool  // a stop-the-world is in progress
	StopWait   int32 // Ps it still waits for
	SafeWait   int32 // Ps a forEachP (GC mark termination) still waits for
	NPIdle     int32
	NMSpinning int32
	NMIdle     int32
	GlobalRunQ int32
	GOMAXPROCS int32
	GCCycles   uint32 // completed GC cycles
	Retakes    uint64 // godeep.Retake runs that checked the Ps
	Preempts   uint64 // goroutines Retake asked to yield
	NP, NM     int    // entries filled in P and M
	MoreP      int    // Ps that didn't fit
	MoreM      int    // Ms that didn't fit
	P          [SnapMaxP]SnapP
	M          [SnapMaxM]SnapM
}

// SchedSnapshot fills s (set by the runtime). It takes no lock and
// doesn't allocate, so a board may call it from its idle loop.
var SchedSnapshot func(s *SchedState)

// FuncName is the function at pc ("" if none) and WaitReason the text of
// a wait reason, both from the runtime's tables: no allocation, no lock
// (set by the runtime).
var (
	FuncName   func(pc uintptr) string
	WaitReason func(r uint8) string
)
