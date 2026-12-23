// Copyright 2019 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep && arm64

package runtime

import "runtime/godeep"

// MemRegion returns the start and end addresses of the physical RAM assigned
// to the Go runtime.
func MemRegion() (start uint64, end uint64) {
	return uint64(godeep.RamStart), uint64(godeep.RamStart + godeep.RamSize)
}

// MemSize returns how much physical RAM the Go runtime may use: MemRegion and
// the board's second range (godeep.HeapMore), if there is one.
func MemSize() uint64 {
	n := uint64(godeep.RamSize)
	if godeep.HeapMore != 0 && godeep.HeapMoreEnd > godeep.HeapMore {
		n += uint64(godeep.HeapMoreEnd - godeep.HeapMore)
	}
	return n
}

// TextRegion returns the start and end addresses of the physical RAM
// containing the Go runtime executable instructions.
func TextRegion() (start uint64, end uint64) {
	return uint64(firstmoduledata.text), uint64(firstmoduledata.etext)
}

// DataRegion returns the start and end addresses of the physical RAM
// containing the Go runtime global symbols.
func DataRegion() (start uint64, end uint64) {
	return uint64(firstmoduledata.data), uint64(firstmoduledata.enoptrbss)
}
