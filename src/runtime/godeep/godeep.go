// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package godeep defines the bare-metal board/runtime contract for
// GOOS=godeep GOARCH=arm64. Boards populate these hooks and memory bounds
// directly — no GOOSPKG indirection or external runtime overlay is needed.
package godeep

import "unsafe"

// Memory layout provided by the board before runtime startup.
var (
	RamStart       uint64
	RamSize        uint64
	RamStackOffset uint64

	// Optional explicit sbrk bounds (0 uses end-of-BSS up to g0.stack.lo).
	Bloc    uintptr
	BlocMax uintptr
)

// Runtime hooks installed by the board during Hwinit1 / SMP bring-up.
var (
	Idle   func(until int64)
	Wake   func(procid uint64)
	ProcID func() uint64
	Task   func(sp, mp, gp, fn unsafe.Pointer)
	Exit   func(int32)
)
