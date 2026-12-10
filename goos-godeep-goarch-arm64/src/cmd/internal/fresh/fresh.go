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

// Start resets the packages of root (an import path given to -fresh) and
// runs their initialisation. It reports whether root is a fresh root of
// this program; if not (a program linked without -fresh, such as the
// standalone compile), its packages initialised when it started and
// Start does nothing. Callers run one Start of a root, and its program,
// at a time.
func Start(root string) bool {
	return start(root)
}
