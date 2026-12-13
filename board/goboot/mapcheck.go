//go:build godeep && arm64 && goboot

package goboot

import (
	"fmt"
	"strings"

	"godeep/kernel/pgtable"
)

// defined in mapcheck_arm64.s
func at_s1e2r(va uint64) uint64 // AT S1E2R, then PAR_EL1
func tlbi_all()                 // TLBI ALLE2 and VMALLE1, with barriers
func read_mmfr0() uint64

var (
	splitGB  bool   // tables without 1 GB memory blocks (CheckMapped's fallback)
	tablesLo uint64 // start of the live tables in the arena
)

// cleanTables writes the live tables out to memory (DC CIVAC), for a walker
// that would read them from DRAM.
func cleanTables() {
	for a := tablesLo &^ 63; a < pt.ArenaNext; a += 64 {
		dcache_civac(a)
	}
}

// CheckMapped asks the MMU itself (AT S1E2R) whether va translates. On the
// first GoBoot boots (2026-12-11) reading the ADT took an address size fault
// at level 1 (ESR 0x96000001) though pgtable.Walk found it mapped by a 1 GB
// block. If the MMU refuses va, CheckMapped reports why and tries, in
// order: (1) clean the tables to memory and invalidate all EL2 TLB and walk
// cache entries; (2) rebuild the tables without 1 GB memory blocks. ok
// reports whether va translates at the end; the report says which step made
// it, so the next fix can be the real one.
func CheckMapped(va uint64, what string) (report string, ok bool) {
	par := at_s1e2r(va)
	if par&1 == 0 {
		return fmt.Sprintf("map: %s %#x translates (PAR %#x)\n", what, va, par), true
	}
	var b strings.Builder
	ttbr, tcr, mair, sctlr := readMMU()
	fmt.Fprintf(&b, "map: the MMU refuses %s %#x: PAR %#x (%s)\n", what, va, par, parFault(par))
	fmt.Fprintf(&b, "  TCR %#x TTBR %#x MAIR %#x SCTLR %#x MMFR0 %#x\n", tcr, ttbr, mair, sctlr, read_mmfr0())
	d, n := pgtable.Descriptors(&pm, ttbr&pgtable.OutputMask, va)
	pa, a, lvl, wok := pgtable.Walk(&pm, ttbr&pgtable.OutputMask, va)
	fmt.Fprintf(&b, "  tables say %#x attr %d level %d ok %v; descriptors %#x\n", pa, a, lvl, wok, d[:n])

	cleanTables()
	tlbi_all()
	if par = at_s1e2r(va); par&1 == 0 {
		fmt.Fprintf(&b, "  fix 1 (clean tables, TLBI ALLE2) works: PAR %#x\n", par)
		return b.String(), true
	}
	fmt.Fprintf(&b, "  fix 1 (clean tables, TLBI ALLE2): still %#x (%s)\n", par, parFault(par))

	splitGB = true
	if err := Remap(nil); err != nil {
		fmt.Fprintf(&b, "  fix 2 (no 1 GB blocks): %v\n", err)
		return b.String(), false
	}
	if par = at_s1e2r(va); par&1 == 0 {
		fmt.Fprintf(&b, "  fix 2 (no 1 GB blocks) works: PAR %#x\n", par)
		return b.String(), true
	}
	ttbr, _, _, _ = readMMU()
	d, n = pgtable.Descriptors(&pm, ttbr&pgtable.OutputMask, va)
	fmt.Fprintf(&b, "  fix 2 (no 1 GB blocks): still %#x (%s); descriptors %#x\n", par, parFault(par), d[:n])
	return b.String(), false
}

// parFault names PAR_EL1's fault status (FST, bits 6:1) like ESR's DFSC.
func parFault(par uint64) string {
	fst := par >> 1 & 0x3f
	kind := map[uint64]string{0: "address size", 1: "translation", 2: "access flag", 3: "permission"}[fst>>2]
	if fst < 16 && kind != "" {
		return fmt.Sprintf("%s fault, level %d", kind, fst&3)
	}
	return fmt.Sprintf("FST %#x", fst)
}
