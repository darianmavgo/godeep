// Copyright 2011 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"os"

	"cmd/go/invoke"
)

// Test that the go1.1 build tag is included. go11.go defines go11tag.
var _ = go11tag

func main() {
	invoke.Main(os.Args)
}
