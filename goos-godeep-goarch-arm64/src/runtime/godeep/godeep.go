// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package godeep defines the bare-metal board/runtime contract for
// GOOS=godeep GOARCH=arm64. Boards populate these hooks and memory bounds
// directly — no GOOSPKG indirection or external runtime overlay is needed.
package godeep

import "unsafe"

// Interrupt flags passed to HandleIRQ from the board/arch IRQ vector.
const (
	IRQTick    uint32 = 1 << 0 // periodic timer tick (timeslice preemption + CPU profiling)
	IRQPreempt uint32 = 1 << 1 // cross-core preemption IPI from preemptM
)

// InterruptFrame holds the interrupted EL1 exception state on the core's IRQ
// stack. HandleIRQ may modify PC, SP, and LR in-place to inject asyncPreempt.
type InterruptFrame struct {
	PC uint64 // ELR_EL1
	SP uint64 // interrupted RSP
	LR uint64 // interrupted R30
	FP uint64 // interrupted R29
}

// Memory layout provided by the board before runtime startup.
var (
	RamStart       uint64
	RamSize        uint64
	RamStackOffset uint64

	// Optional explicit sbrk bounds (0 uses end-of-BSS up to g0.stack.lo).
	Bloc    uintptr
	BlocMax uintptr

	// HeapMore are further ranges of RAM that the heap moves on to, in this
	// order, when the one before is used up. They touch neither each other
	// nor the first one. The board maps them as ordinary cached memory
	// first, then stores them and, last and atomically, HeapMoreN. It may do
	// that at any time before the first range runs out.
	HeapMore  [8]HeapRange
	HeapMoreN uint32
)

// Runtime hooks installed by the board during Hwinit1 / SMP bring-up.
var (
	Idle        func(until int64)
	Wake        func(procid uint64)
	Preempt     func(procid uint64)
	SetProfiler func(hz int32)
	ProcID      func() uint64
	Task        func(sp, mp, gp, fn unsafe.Pointer)
	Exit        func(int32)

	// Retake is set by the runtime, not the board: sysmon's timeslice
	// check, for a board with no timer interrupt to run it from (the Mac
	// calls it from its idle loop). It marks a goroutine that has kept
	// its P for 10 ms for preemption; with GOEXPERIMENT=preemptibleloops
	// the goroutine yields at its next loop back-edge or call. It takes
	// no locks and returns at once if another core is running it or it
	// ran less than 1 ms ago.
	Retake func()

	// Dying, if set, is called when the runtime starts to die of a fatal
	// error, before it prints the stacks. If it returns true the other cores
	// are left running, to save what is printed: Exit then calls LeaveP. It
	// must not allocate, block or take a lock.
	Dying func() bool

	// LeaveP is set by the runtime: for Exit, once Dying returned true. It
	// gives this core's P to another and ends garbage collection for good,
	// so that the others don't wait for this one. The caller must not
	// allocate, block or return afterwards.
	LeaveP func()

	// Env, if set, is the runtime's environment (os.Environ at start),
	// read once in schedinit after the heap exists: GODEBUG and
	// GOTRACEBACK there take effect as on any other OS.
	Env func() []string

	// Executable code memory hooks (backed by a board NormalExec pool + I-cache sync).
	AllocExec   func(size int) ([]byte, error)
	ProtectExec func(b []byte) error
	FreeExec    func(b []byte) error

	// Stdio, if set, handles a write to standard output (fd 1) or standard
	// error (fd 2). Returning handled false sends the bytes to the console.
	Stdio func(fd int, p []byte) (n int, err error, handled bool)

	// WallOffset is added to Nanotime() by runtime.walltime() to produce
	// Unix wall-clock time (nanoseconds since 1970-01-01 UTC) without
	// disturbing monotonic Nanotime() or Go timers. Updated atomically by
	// kernel clock sync (RTC / NTP).
	WallOffset int64

	// EfficientMask is a bitmask of core procids that are efficiency cores
	// (e.g. Icestorm E-cores on Apple Silicon: bits 0..1 = 0b11). When
	// non-zero, the Go scheduler wakes idle efficiency-core Ms first for
	// ordinary work and wakes performance-core Ms (Firestorm) only when
	// efficiency cores are busy or CorePerformance is requested.
	EfficientMask uint64

	// SetCoreClass sets the calling goroutine's preferred CPU core class
	// (CoreAuto, CoreEfficiency, or CorePerformance). Installed by runtime.
	SetCoreClass func(class uint8)

	// CoreClass returns the calling goroutine's CPU core class preference.
	CoreClass func() uint8
)

// Core class hints for heterogeneous CPUs (Apple Silicon Icestorm vs Firestorm).
const (
	CoreAuto        uint8 = 0 // default: prefer efficiency cores, overflow to performance cores
	CoreEfficiency  uint8 = 1 // target efficiency cores (Icestorm)
	CorePerformance uint8 = 2 // target performance cores (Firestorm)
)

// HeapRange is RAM from Start up to End.
type HeapRange struct{ Start, End uintptr }
