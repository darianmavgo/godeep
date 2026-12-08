// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !godeep

package godeep

func CPUInit()             {}
func Hwinit0()             {}
func Hwinit1()             {}
func Nanotime() int64      { return 0 }
func Printk(byte)          {}
func InitRNG()                                  {}
func GetRandomData([]byte)                      {}
func HandleIRQ(flags uint32, f *InterruptFrame) {}
