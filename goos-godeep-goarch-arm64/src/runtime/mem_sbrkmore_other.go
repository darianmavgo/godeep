// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build plan9 || wasm

package runtime

// sbrkMore: only godeep's boards have a second range of RAM (mem_godeep.go).
func sbrkMore() bool { return false }
