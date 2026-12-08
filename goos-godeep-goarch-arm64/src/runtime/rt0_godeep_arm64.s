// Copyright 2019 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

#include "textflag.h"

TEXT _rt0_arm64_godeep(SB),NOSPLIT|NOFRAME,$0
	// CPUInit must be provided externally by the linked application for
	// CPU initialization, it must call _rt0_godeep_start at completion
	B	runtime∕godeep·CPUInit(SB)

TEXT _rt0_godeep_start(SB),NOSPLIT|NOFRAME,$0
	B	runtime·rt0_arm64_godeep(SB)
