// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Goinproc runs the go command several times in one process, with its
// tools in-process (cmd/go/inproc), as the godeep kernel does: for tests.
// Build it with -ldflags=-fresh=$(inproc.Fresh).
//
//	goinproc build -o a . -- build -o b .
//
// runs "go build -o a ." and then "go build -o b .". With GOINPROC_CACHE
// set, run i uses the build cache $GOINPROC_CACHE/i, so each compiles
// everything again.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cmd/go/inproc"
	"cmd/go/invoke"
)

type exitCode int

func main() {
	var runs [][]string
	cur := []string{}
	for _, a := range os.Args[1:] {
		if a == "--" {
			runs = append(runs, cur)
			cur = []string{}
			continue
		}
		cur = append(cur, a)
	}
	runs = append(runs, cur)
	for i, args := range runs {
		if c := os.Getenv("GOINPROC_CACHE"); c != "" {
			os.Setenv("GOCACHE", filepath.Join(c, fmt.Sprint(i)))
		}
		if code := run(args); code != 0 {
			fmt.Fprintf(os.Stderr, "goinproc: run %d: exit status %d\n", i+1, code)
			os.Exit(code)
		}
	}
}

func run(args []string) (code int) {
	os.ExitHook = func(c int) { panic(exitCode(c)) }
	defer func() {
		os.ExitHook = nil
		if r := recover(); r != nil {
			c, ok := r.(exitCode)
			if !ok {
				panic(r)
			}
			code = int(c)
		}
	}()
	invoke.MainTools(append([]string{"go"}, args...), inproc.Tools, func(name, dir string, env, args []string, out io.Writer) error {
		return inproc.Run(name, dir, env, args, out, nil)
	})
	return 0
}
