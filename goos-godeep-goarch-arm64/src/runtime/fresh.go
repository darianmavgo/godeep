// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Fresh starts: running a program that is linked into this one (the go
// command's compile, asm and link in the godeep kernel) again and again,
// each time with its packages as a fresh process has them.
//
// The linker's -fresh flag names the roots, the packages whose main
// functions are run this way, and so the fresh packages: those only the
// roots import. It lays each fresh package's variables out together, in
// every data and bss section, and leaves fresh packages out of the
// program's own init tasks. At startup, before any init runs, the runtime
// copies the fresh packages' data as the binary has it. freshStart(root)
// then puts the data of root's packages back, clears their bss, and runs
// their init tasks: what a new process of that program would do.

package runtime

import "unsafe"

// freshPkg is a fresh package's variables: [data, edata) and so on, in
// each section. The linker writes these.
type freshPkg struct {
	data, edata           uintptr
	noptrdata, enoptrdata uintptr
	bss, ebss             uintptr
	noptrbss, enoptrbss   uintptr
}

// freshRoot is a root: its package path, the fresh packages it uses, and
// the init tasks of the program it starts, in order (tasks of packages
// that are not fresh are done already and skipped).
type freshRoot struct {
	name  string
	pkgs  []freshPkg
	tasks []*initTask
}

// fresh_roots is written by the linker (-fresh).
var fresh_roots []freshRoot

// The fresh packages' data and noptrdata as the binary has them, from
// lo to hi in each section (fresh packages are laid out together).
var freshSaved struct {
	data, noptrdata     []byte
	dataLo, noptrdataLo uintptr
}

// freshSave copies the fresh packages' data before any package's init
// runs.
func freshSave() {
	if len(fresh_roots) == 0 {
		return
	}
	var dlo, dhi, nlo, nhi uintptr
	for i := range fresh_roots {
		for _, p := range fresh_roots[i].pkgs {
			dlo, dhi = freshSpan(dlo, dhi, p.data, p.edata)
			nlo, nhi = freshSpan(nlo, nhi, p.noptrdata, p.enoptrdata)
		}
	}
	freshSaved.dataLo, freshSaved.data = dlo, freshCopy(dlo, dhi)
	freshSaved.noptrdataLo, freshSaved.noptrdata = nlo, freshCopy(nlo, nhi)
}

func freshSpan(lo, hi, a, b uintptr) (uintptr, uintptr) {
	if a == b {
		return lo, hi
	}
	if lo == 0 || a < lo {
		lo = a
	}
	if b > hi {
		hi = b
	}
	return lo, hi
}

// freshCopy copies [lo, hi) into memory that is never freed. The data
// points only at static data (nothing has run yet), so the copy needs no
// pointer bitmap.
func freshCopy(lo, hi uintptr) []byte {
	if lo == hi {
		return nil
	}
	n := hi - lo
	p := persistentalloc(n, 8, &memstats.other_sys)
	memmove(p, unsafe.Pointer(lo), n)
	return unsafe.Slice((*byte)(p), n)
}

// freshStart returns the packages of root to their state at startup and
// runs their init tasks. It reports whether root is a fresh root of this
// program (linked with -fresh); if not, it does nothing. The caller runs
// one fresh start of root at a time, while nothing runs root's code.
//
//go:linkname freshStart cmd/internal/fresh.start
func freshStart(name string) bool {
	r := freshReset(name)
	if r == nil {
		return false
	}
	doInit(r.tasks)
	return true
}

// freshStop returns the packages of root to their state at startup and
// leaves them there, so that what their variables held can be collected:
// what the exit of root's process would free. The caller has seen root's
// main function finish; nothing may run root's code until its next start.
//
//go:linkname freshStop cmd/internal/fresh.stop
func freshStop(name string) {
	freshReset(name)
}

// freshReset puts the variables of root's packages back to what the binary
// holds. It returns nil if root is not a fresh root of this program.
func freshReset(name string) *freshRoot {
	var r *freshRoot
	for i := range fresh_roots {
		if fresh_roots[i].name == name {
			r = &fresh_roots[i]
		}
	}
	if r == nil {
		return nil
	}
	// No GC runs while the world is stopped this way, so the pointers
	// dropped here need no write barriers.
	stw := stopTheWorldGC(stwFreshStart)
	for _, p := range r.pkgs {
		freshRestore(p.data, p.edata, freshSaved.dataLo, freshSaved.data)
		freshRestore(p.noptrdata, p.enoptrdata, freshSaved.noptrdataLo, freshSaved.noptrdata)
		if p.ebss > p.bss {
			memclrNoHeapPointers(unsafe.Pointer(p.bss), p.ebss-p.bss)
		}
		if p.enoptrbss > p.noptrbss {
			memclrNoHeapPointers(unsafe.Pointer(p.noptrbss), p.enoptrbss-p.noptrbss)
		}
	}
	startTheWorldGC(stw)
	return r
}

func freshRestore(a, b, lo uintptr, saved []byte) {
	if b > a {
		memmove(unsafe.Pointer(a), unsafe.Pointer(&saved[a-lo]), b-a)
	}
}
