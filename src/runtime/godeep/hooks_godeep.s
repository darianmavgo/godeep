// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep && arm64

#include "textflag.h"

// func HandleIRQ(flags uint32, f *InterruptFrame)
TEXT ·HandleIRQ(SB),NOSPLIT|NOFRAME,$0-16
	B	runtime·godeepHandleIRQ(SB)
