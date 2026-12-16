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

// TestGoBootFullDRAMRemap models GoBoot's two-pass build (hwinit0 then Remap)
// inside its 1008 KB arena (0x4000..0x100000) on a 16 GB M1 Pro:
//   - RAM up to DRAM_BASE + mem_size_actual (0x104_0000_0000)
//   - iBoot's framebuffer carved out as NormalNC
//   - MCC TZ carveouts left Unmapped
//   - /chosen/boot-object-manifests (0x103fff5f8c2) mapped Normal write-back.
func TestGoBootFullDRAMRemap(t *testing.T) {
	const (
		dramBase = 0x100_0000_0000
		ramStart = dramBase + 0x2_8000_0000
		textEnd  = ramStart + 0x0060_0000
		ramEnd   = ramStart + 0x3000_0000
		dmaEnd   = ramEnd + 0x0400_0000
		memEnd   = 0x103_da0b_c000
		fbStart  = 0x103_e000_0000
		fbStop   = 0x103_e400_0000
		dramTop  = 0x104_0000_0000
		tz1Start = 0x103_dc00_0000
		tz1End   = 0x103_de00_0000
		tz2Start = 0x103_fe00_0000
		tz2End   = 0x103_ff00_0000
		manifest = 0x103_fff5_f8c2
		arenaLo  = ramStart + 0x4000
		arenaHi  = ramStart + 0x10_0000
	)
	m := words{}

	// Pass 1 (hwinit0): up to boot_args.mem_size + framebuffer.
	b1 := Builder{Mem: m, ArenaNext: arenaLo, ArenaEnd: arenaHi, Limit: 1 << 41, SplitMemoryGB: true}
	for _, r := range []Region{
		{0, NilGuard, Unmapped},
		{dramBase, ramStart, Normal},
		{ramStart, textEnd, NormalExec},
		{textEnd, ramEnd, Normal},
		{ramEnd, dmaEnd, NormalNC},
		{dmaEnd, memEnd, Normal},
		{fbStart, fbStop, NormalNC},
	} {
		if err := b1.Add(r.Start, r.End, r.Attr); err != nil {
			t.Fatalf("pass 1 add %#x..%#x: %v", r.Start, r.End, err)
		}
	}
	if _, err := b1.Build(); err != nil {
		t.Fatalf("pass 1 build: %v", err)
	}

	// Pass 2 (Remap): up to DRAM_BASE + mem_size_actual, split around FB and TZ holes.
	b2 := Builder{Mem: m, ArenaNext: b1.ArenaNext, ArenaEnd: arenaHi, Limit: 1 << 41, SplitMemoryGB: true}
	for _, r := range []Region{
		{0, NilGuard, Unmapped},
		{dramBase, ramStart, Normal},
		{ramStart, textEnd, NormalExec},
		{textEnd, ramEnd, Normal},
		{ramEnd, dmaEnd, NormalNC},
		{dmaEnd, tz1Start, Normal},
		{tz1Start, tz1End, Unmapped},
		{tz1End, fbStart, Normal},
		{fbStart, fbStop, NormalNC},
		{fbStop, tz2Start, Normal},
		{tz2Start, tz2End, Unmapped},
		{tz2End, dramTop, Normal},
	} {
		if err := b2.Add(r.Start, r.End, r.Attr); err != nil {
			t.Fatalf("pass 2 add %#x..%#x: %v", r.Start, r.End, err)
		}
	}
	root, err := b2.Build()
	if err != nil {
		t.Fatalf("pass 2 build: %v (arena used %d/%d KB)", err, (b2.ArenaNext-arenaLo)>>10, (arenaHi-arenaLo)>>10)
	}

	if pa, a, _, ok := Walk(m, root, manifest); !ok || pa != manifest || a != Normal {
		t.Fatalf("manifest %#x: pa=%#x attr=%v ok=%v, want Normal", manifest, pa, a, ok)
	}
	if pa, a, _, ok := Walk(m, root, fbStart+0x1234); !ok || pa != fbStart+0x1234 || a != NormalNC {
		t.Fatalf("fb: pa=%#x attr=%v ok=%v, want NormalNC", pa, a, ok)
	}
	for _, tz := range []uint64{tz1Start, tz2Start + 0x4000} {
		if _, _, _, ok := Walk(m, root, tz); ok {
			t.Fatalf("TZ carveout %#x is mapped", tz)
		}
	}
	if _, a, _, ok := Walk(m, root, 0x2_3b10_0000); !ok || a != Device {
		t.Fatalf("MMIO: attr=%v ok=%v, want Device", a, ok)
	}
}

// The Mac's map with the 16 KB granule: the tables have to fit below the
// kernel, and each address has to mean itself.
func TestGranule16K(t *testing.T) {
	const ram = 0x101_0000_0000
	m := words{}
	b := Builder{Mem: m, Granule: Granule16K, ArenaNext: ram + 0xc000, ArenaEnd: ram + 0x10_0000, Limit: 1 << 41}
	regions := []Region{
		{0, NilGuard, Unmapped},
		{0x100_0000_0000, 0x100_04f0_0000, NormalNC},
		{0x100_04f0_0000, 0x100_04f0_4000, Normal},
		{0x100_04f0_4000, ram, NormalNC},
		{ram, ram + 0x300_4000, NormalExec},
		{ram + 0x300_4000, 0x102_0000_0000, Normal},
		{0x102_0000_0000, 0x102_2000_0000, NormalNC},
		{0x102_2000_0000, 0x102_3000_0000, NormalExec},
		{0x102_3000_0000, 0x103_de3f_4000, NormalNC},
		{0x103_de3f_4000, 0x103_e007_0000, Normal},
		{0x103_e007_0000, 0x104_0000_0000, NormalNC},
	}
	if b.Add(0x1000, 0x8000, Normal) != ErrAlign {
		t.Error("took a region of 4 KB pages")
	}
	for _, r := range regions {
		if err := b.Add(r.Start, r.End, r.Attr); err != nil {
			t.Fatal(err)
		}
	}
	root, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range regions {
		for _, va := range []uint64{r.Start, r.Start + 0x1238, (r.Start + r.End) / 2, r.End - 8} {
			pa, a, _, ok := Granule16K.Walk(m, root, va)
			if ok != (r.Attr != Unmapped) || ok && (pa != va || a != r.Attr) {
				t.Errorf("%#x maps to %#x %v %v, want %v", va, pa, a, ok, r.Attr)
			}
		}
	}
	if pa, a, level, ok := Granule16K.Walk(m, root, 0x2_3b10_0000); !ok || pa != 0x2_3b10_0000 || a != Device || level != 2 {
		t.Errorf("MMIO: %#x %v level %d %v", pa, a, level, ok)
	}
	if _, _, level, _ := Granule16K.Walk(m, root, 0x101_8000_0000); level != 2 {
		t.Errorf("RAM at level %d", level)
	}
	if _, _, _, ok := Granule16K.Walk(m, root, 1<<42); ok {
		t.Error("mapped above the limit")
	}
	// board/applem1's entry code has the same two.
	if v := Granule16K.TCR(2); v != 2<<32|0x80b511 {
		t.Errorf("TCR %#x", v)
	}
	if v := Granule4K.TCR(2); v != 2<<32|0x803510 {
		t.Errorf("TCR %#x", v)
	}
}
