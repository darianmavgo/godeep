// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import "unsafe"

// reinitPackages runs the initialisation of every package for which
// match(import path) is true again, in the order the program first ran
// it: its variables' initialisers, then its init functions. For running
// a program (the compiler, the linker) more than once in one process
// (cmd/internal/reinit; GOOS=godeep has no processes).
//
//go:linkname reinitPackages cmd/internal/reinit.rerun
func reinitPackages(match func(pkg string) bool) {
	for _, md := range activeModules() {
		for _, t := range md.inittasks {
			if t.nfns == 0 || t.state != 2 {
				continue
			}
			pc := *(*uintptr)(add(unsafe.Pointer(t), 8))
			f := findfunc(pc)
			if !f.valid() {
				continue
			}
			if match(initPackage(funcname(f))) {
				t.state = 0
				doInit1(t)
			}
		}
	}
}

// initPackage is the import path of an init function: "a/b.init" and
// "a/b.init.0" are a/b's.
func initPackage(name string) string {
	for i := len(name) - len(".init"); i >= 0; i-- {
		if name[i:i+len(".init")] != ".init" {
			continue
		}
		rest := name[i+len(".init"):]
		if rest == "" {
			return name[:i]
		}
		if rest[0] == '.' {
			digits := len(rest) > 1
			for _, c := range rest[1:] {
				digits = digits && c >= '0' && c <= '9'
			}
			if digits {
				return name[:i]
			}
		}
	}
	return ""
}
