// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !compiler_bootstrap

package fresh

// start is runtime.freshStart.
func start(root string) bool

// stop is runtime.freshStop.
func stop(root string)
