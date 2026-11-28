// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep

package godeep

// Board-supplied assembly/Go symbols linked via //go:linkname.
func CPUInit()
func Hwinit0()
func Hwinit1()
func Nanotime() int64
func Printk(byte)
func InitRNG()
func GetRandomData([]byte)

// HandleIRQ is implemented by runtime (preempt_godeep_arm64.s) and called from
// the arch IRQ vector on the core's private IRQ stack when timer tick or
// preemption IPI flags are set.
//
//go:nosplit
func HandleIRQ(flags uint32, f *InterruptFrame)
