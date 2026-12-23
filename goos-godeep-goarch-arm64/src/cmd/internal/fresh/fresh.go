// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package fresh runs a program linked into another (the go command's
// compile, asm and link inside the godeep kernel) with its packages as a
// new process of it would have them. Go programs keep state in package
// variables and assume one run per process; the compiler runs once per
// package of a build.
//
// The program is linked with -fresh naming the roots: the packages whose
// main functions run this way (cmd/link/internal/ld/fresh.go). Its own
// packages are not initialised when the program starts; Start(root) sets
// root's packages' variables back to what the binary holds and runs their
// initialisation, every time.
package fresh

// GoCommand is the -fresh value for a program that runs the go command
// and its tools in-process (cmd/go/inproc): the go command's packages are
// reset for each go command, and each tool's, apart from those the go
// command uses, for each run of the tool.
const GoCommand = "cmd/go/invoke;cmd/compile/invoke,cmd/asm/invoke,cmd/link/invoke"

// Start resets the packages of root (an import path given to -fresh) and
// runs their initialisation. It reports whether root is a fresh root of
// this program; if not (a program linked without -fresh, such as the
// standalone compile), its packages initialised when it started and
// Start does nothing. Callers run one Start of a root, and its program,
// at a time.
func Start(root string) bool {
	return start(root)
}

// Stop frees what the packages of root hold: their variables go back to
// what the binary holds, as Start does, but nothing is initialised. Call it
// when root's program has finished and nothing it started still runs; the
// next thing to use root's packages must be Start.
func Stop(root string) {
	stop(root)
}
