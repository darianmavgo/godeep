// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !godeep

package runtime

func sigReady() *g { return nil }

//go:nosplit
func godeepEfficientMask() uint64 { return 0 }

//go:nosplit
func godeepCurrentCorePref() uint8 { return 0 }
