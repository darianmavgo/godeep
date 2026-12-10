// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ld

import (
	"fmt"
	"sort"
	"strings"

	"cmd/internal/objabi"
	"cmd/link/internal/loader"
	"cmd/link/internal/sym"
)

// Fresh starts (-fresh; runtime/fresh.go): the program can run the main
// functions of some of its packages, the roots, again and again, each
// time with the packages only they use as a fresh process has them.
//
// -fresh is a list of levels separated by ';', each a list of roots
// separated by ','. A root's fresh packages are those it imports (itself
// included) that the program reaches without going through any root, and
// that no root of an earlier level uses: roots of a later level run
// while those of earlier levels do (the go command's tools while the go
// command runs), so they must not reset those. Roots of one level never
// run at the same time.
//
// The linker lays out each fresh package's variables together in each of
// data, noptrdata, bss and noptrbss, defines symbols at their bounds,
// leaves fresh packages' init tasks out of the program's, and writes
// runtime.fresh_roots: for each root, its packages' bounds and its init
// tasks in order.

type freshState struct {
	roots []freshRootInfo
	rank  map[string]int32 // fresh package -> 1 + its index in pkgs
	pkgs  []string         // every fresh package, sorted
}

type freshRootInfo struct {
	name  string
	pkgs  []string   // its fresh packages, sorted
	tasks loader.Sym // its init tasks in order (inittaskSym)
}

// freshKinds are the sections whose fresh variables are put back.
var freshKinds = [...]sym.SymKind{sym.SDATA, sym.SNOPTRDATA, sym.SBSS, sym.SNOPTRBSS}

var freshKindNames = [...]string{"data", "noptrdata", "bss", "noptrbss"}

// freshPackages computes the roots' fresh packages from -fresh.
func (ctxt *Link) freshPackages() {
	if *flagFresh == "" {
		return
	}
	libs := map[string]*sym.Library{}
	imported := map[*sym.Library]bool{}
	for _, lib := range ctxt.Library {
		libs[lib.Pkg] = lib
		for _, imp := range lib.Imports {
			imported[imp] = true
		}
	}
	var levels [][]*sym.Library
	isRoot := map[*sym.Library]bool{}
	for _, level := range strings.Split(*flagFresh, ";") {
		var roots []*sym.Library
		for _, name := range strings.Split(level, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			lib := libs[name]
			if lib == nil {
				Exitf("-fresh: %s is not in the program", name)
			}
			isRoot[lib] = true
			roots = append(roots, lib)
		}
		levels = append(levels, roots)
	}
	reach := func(from []*sym.Library, avoid map[*sym.Library]bool) map[*sym.Library]bool {
		seen := map[*sym.Library]bool{}
		var walk func(*sym.Library)
		walk = func(l *sym.Library) {
			if seen[l] || avoid[l] {
				return
			}
			seen[l] = true
			for _, imp := range l.Imports {
				walk(imp)
			}
		}
		for _, l := range from {
			walk(l)
		}
		return seen
	}
	// The program without its roots: from main and every package nothing
	// imports (the runtime and the others the linker adds).
	var starts []*sym.Library
	for _, lib := range ctxt.Library {
		if !imported[lib] && !isRoot[lib] {
			starts = append(starts, lib)
		}
	}
	base := reach(starts, isRoot)

	ctxt.fresh = &freshState{rank: map[string]int32{}}
	earlier := map[*sym.Library]bool{}
	for _, roots := range levels {
		this := map[*sym.Library]bool{}
		for _, r := range roots {
			info := freshRootInfo{name: r.Pkg}
			for l := range reach([]*sym.Library{r}, nil) {
				if base[l] || earlier[l] {
					continue
				}
				this[l] = true
				info.pkgs = append(info.pkgs, l.Pkg)
				ctxt.fresh.rank[l.Pkg] = 0
			}
			sort.Strings(info.pkgs)
			ctxt.fresh.roots = append(ctxt.fresh.roots, info)
		}
		for l := range this {
			earlier[l] = true
		}
	}
	for p := range ctxt.fresh.rank {
		ctxt.fresh.pkgs = append(ctxt.fresh.pkgs, p)
	}
	sort.Strings(ctxt.fresh.pkgs)
	for i, p := range ctxt.fresh.pkgs {
		ctxt.fresh.rank[p] = int32(i + 1)
	}
	if ctxt.Debugvlog != 0 {
		for _, r := range ctxt.fresh.roots {
			ctxt.Logf("fresh root %s: %d packages\n", r.name, len(r.pkgs))
		}
	}
}

// freshRank is the layout rank of s: 0 unless s is a variable of a fresh
// package, which are laid out together, package by package. Its
// variables are the symbols named for it; others its object holds (type
// data such as GC masks the runtime fills in) are the runtime's.
func (ctxt *Link) freshRank(s loader.Sym) int32 {
	if ctxt.fresh == nil {
		return 0
	}
	pkg := ctxt.loader.SymPkg(s)
	r := ctxt.fresh.rank[pkg]
	if r == 0 || !strings.HasPrefix(ctxt.loader.SymName(s), objabi.PathToPrefix(pkg)+".") {
		return 0
	}
	return r
}

// isFreshTask reports whether s is the init task of a fresh package.
func (ctxt *Link) isFreshTask(s loader.Sym) bool {
	if ctxt.fresh == nil {
		return false
	}
	_, ok := ctxt.fresh.rank[ctxt.loader.SymPkg(s)]
	return ok
}

// freshTasks builds each root's init task schedule.
func (ctxt *Link) freshTasks() {
	if ctxt.fresh == nil {
		return
	}
	for i := range ctxt.fresh.roots {
		r := &ctxt.fresh.roots[i]
		r.tasks = ctxt.inittaskSym([]string{objabi.PathToPrefix(r.name) + "..inittask"}, "go:fresh.inittasks."+r.name, nil)
	}
}

func freshBound(pkg, kind, end string) string {
	return fmt.Sprintf("go:fresh.%s.%s%s", pkg, end, kind)
}

// freshTable writes runtime.fresh_roots, with symbols for the bounds of
// each fresh package's variables, which freshAddress defines.
func (ctxt *Link) freshTable() {
	if ctxt.fresh == nil {
		return
	}
	ldr := ctxt.loader
	for _, p := range ctxt.fresh.pkgs {
		for i, k := range freshKinds {
			ctxt.xdefine(freshBound(p, freshKindNames[i], ""), k, 0)
			ctxt.xdefine(freshBound(p, freshKindNames[i], "e"), k, 0)
		}
	}
	roots := ldr.CreateSymForUpdate("go:fresh.roots", 0)
	roots.SetType(sym.SNOPTRDATA) // points only at static data
	roots.SetLocal(true)
	for _, r := range ctxt.fresh.roots {
		addgostring(ctxt, ldr, roots, "go:fresh.name."+r.name, r.name)
		pkgs := ldr.CreateSymForUpdate("go:fresh.pkgs."+r.name, 0)
		pkgs.SetType(sym.SNOPTRDATA)
		pkgs.SetLocal(true)
		for _, p := range r.pkgs {
			for i := range freshKinds {
				pkgs.AddAddr(ctxt.Arch, ldr.Lookup(freshBound(p, freshKindNames[i], ""), 0))
				pkgs.AddAddr(ctxt.Arch, ldr.Lookup(freshBound(p, freshKindNames[i], "e"), 0))
			}
		}
		roots.AddAddr(ctxt.Arch, pkgs.Sym())
		roots.AddUint(ctxt.Arch, uint64(len(r.pkgs)))
		roots.AddUint(ctxt.Arch, uint64(len(r.pkgs)))
		n := uint64(0)
		if r.tasks != 0 {
			n = uint64(ldr.SymSize(r.tasks) / int64(ctxt.Arch.PtrSize))
			roots.AddAddr(ctxt.Arch, r.tasks)
		} else {
			roots.AddUint(ctxt.Arch, 0)
		}
		roots.AddUint(ctxt.Arch, n)
		roots.AddUint(ctxt.Arch, n)
	}
	sh := ldr.Lookup("runtime.fresh_roots", 0)
	if sh == 0 {
		Exitf("-fresh: the runtime has no fresh starts (runtime.fresh_roots)")
	}
	sb := ldr.MakeSymbolUpdater(sh)
	sb.SetSize(0)
	sb.SetType(sym.SNOPTRDATA)
	sb.AddAddr(ctxt.Arch, roots.Sym())
	sb.AddUint(ctxt.Arch, uint64(len(ctxt.fresh.roots)))
	sb.AddUint(ctxt.Arch, uint64(len(ctxt.fresh.roots)))
}

// freshAddress defines the bounds of each fresh package's variables, now
// that they have addresses, and checks they are laid out together.
func (ctxt *Link) freshAddress() {
	if ctxt.fresh == nil {
		return
	}
	ldr := ctxt.loader
	type span struct{ lo, hi int64 }
	spans := make([][len(freshKinds)]span, len(ctxt.fresh.pkgs)+1)
	kindIndex := func(t sym.SymKind) int {
		for i, k := range freshKinds {
			if t == k {
				return i
			}
		}
		return -1
	}
	type placed struct {
		addr, end int64
		rank      int32
		s         loader.Sym
	}
	var all [len(freshKinds)][]placed
	for s := loader.Sym(1); s < loader.Sym(ldr.NSym()); s++ {
		if !ldr.AttrReachable(s) || ldr.AttrSpecial(s) || ldr.AttrSubSymbol(s) {
			continue
		}
		k := kindIndex(ldr.SymType(s))
		if k < 0 {
			continue
		}
		addr, size := ldr.SymValue(s), ldr.SymSize(s)
		if uint64(addr) < Segdata.Vaddr || uint64(addr) >= Segdata.Vaddr+Segdata.Length {
			continue // not laid out here (merged into another, or not data)
		}
		rank := ctxt.freshRank(s)
		all[k] = append(all[k], placed{addr, addr + size, rank, s})
		if rank == 0 || size == 0 {
			continue
		}
		sp := &spans[rank][k]
		if sp.lo == 0 || addr < sp.lo {
			sp.lo = addr
		}
		if addr+size > sp.hi {
			sp.hi = addr + size
		}
	}
	// No other variable may be inside a package's span.
	for k := range freshKinds {
		for _, p := range all[k] {
			for r := int32(1); r < int32(len(spans)); r++ {
				sp := spans[r][k]
				if p.rank != r && p.end > p.addr && p.addr < sp.hi && p.end > sp.lo {
					Exitf("-fresh: %s variables of %s are not laid out together: %s (%s) is at %#x in [%#x, %#x)",
						freshKindNames[k], ctxt.fresh.pkgs[r-1], ldr.SymName(p.s), ldr.SymPkg(p.s), p.addr, sp.lo, sp.hi)
				}
			}
		}
	}
	var sects [len(freshKinds)]*sym.Section
	for _, sect := range Segdata.Sections {
		for k, name := range freshKindNames {
			if sect.Name == "."+name {
				sects[k] = sect
			}
		}
	}
	for k, sect := range sects {
		if sect == nil {
			Exitf("-fresh: no .%s section", freshKindNames[k])
		}
	}
	for i, p := range ctxt.fresh.pkgs {
		for k := range freshKinds {
			sp := spans[i+1][k]
			if sp.lo == 0 { // nothing in this section: an empty span at its start
				sp.lo = int64(sects[k].Vaddr)
				sp.hi = sp.lo
			}
			for _, b := range []struct {
				end string
				v   int64
			}{{"", sp.lo}, {"e", sp.hi}} {
				s := ctxt.xdefine(freshBound(p, freshKindNames[k], b.end), freshKinds[k], b.v)
				ldr.SetSymSect(s, sects[k])
				ldr.SetAttrNotInSymbolTable(s, true)
			}
		}
	}
}
