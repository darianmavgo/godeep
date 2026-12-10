// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package inproc runs the compiler as a function, for a go command that
// cannot start processes (GOOS=godeep).
package inproc

import (
	"flag"
	"log"
	"os"

	"cmd/compile/internal/arm64"
	"cmd/compile/internal/gc"
	"cmd/internal/reinit"
)

type exitCode int

// Main runs `compile args...` and returns its exit status.
func Main(args []string) (code int) {
	prevArgs, prevHook, prevFlags := os.Args, os.ExitHook, flag.CommandLine
	os.Args = append([]string{"compile"}, args...)
	flag.CommandLine = flag.NewFlagSet("compile", flag.ExitOnError)
	os.ExitHook = func(c int) { panic(exitCode(c)) }
	log.SetFlags(0)
	log.SetPrefix("compile: ")
	defer func() {
		os.Args, os.ExitHook, flag.CommandLine = prevArgs, prevHook, prevFlags
		if r := recover(); r != nil {
			c, ok := r.(exitCode)
			if !ok {
				panic(r)
			}
			code = int(c)
		}
	}()
	reinit.Reset() // the compiler's packages as a fresh process has them
	gc.Main(arm64.Init)
	return 0
}
