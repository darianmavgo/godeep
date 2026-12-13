package pgtable

import "testing"

// words holds the tables the Builder encodes, as plain data.
type words map[uint64]uint64

func (m words) Read64(a uint64) uint64     { return m[a] }
func (m words) Write64(a uint64, v uint64) { m[a] = v }

// GoBoot's map: DRAM from 1 TB, the ADT in its first GB.
func build(t *testing.T, splitGB bool) (words, uint64) {
	t.Helper()
	m := words{}
	b := Builder{Mem: m, ArenaNext: 0x1000, ArenaEnd: 0x40_0000, Limit: 1 << 41, SplitMemoryGB: splitGB}
	for _, r := range []Region{
		{0, NilGuard, Unmapped},
		{0x100_0000_0000, 0x102_8000_0000, NormalNC},
		{0x102_8000_0000, 0x102_8020_0000, NormalExec},
		{0x102_8020_0000, 0x102_9000_0000, Normal},
	} {
		if err := b.Add(r.Start, r.End, r.Attr); err != nil {
			t.Fatal(err)
		}
	}
	root, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	return m, root
}

func TestSplitMemoryGB(t *testing.T) {
	const adt = 0x100_0480_8000
	for _, tc := range []struct {
		split bool
		level int
	}{{false, 1}, {true, 2}} {
		m, root := build(t, tc.split)
		pa, a, level, ok := Walk(m, root, adt)
		if !ok || pa != adt || a != NormalNC || level != tc.level {
			t.Errorf("split %v: ADT maps to %#x %v level %d ok %v, want itself NormalNC level %d", tc.split, pa, a, level, ok, tc.level)
		}
		d, n := Descriptors(m, root, adt)
		if n != tc.level+1 || d[n-1]&OutputMask&^(1<<(39-9*uint(tc.level))-1) != adt&^(1<<(39-9*uint(tc.level))-1) {
			t.Errorf("split %v: descriptors %#x (%d)", tc.split, d, n)
		}
		// MMIO stays in 1 GB Device blocks either way.
		if _, a, level, ok := Walk(m, root, 0x2_3000_0000); !ok || a != Device || level != 1 {
			t.Errorf("split %v: MMIO maps as %v level %d ok %v", tc.split, a, level, ok)
		}
		// Page 0 faults.
		if _, _, _, ok := Walk(m, root, 0x10); ok {
			t.Errorf("split %v: page 0 mapped", tc.split)
		}
	}
}
