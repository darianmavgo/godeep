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

// TestGranule16KL3Pages verifies 16 KB L3 page descriptor generation for an
// M1 Pro 4 GB Go heap (godeep.l3pages): exact table count, L3 page descriptor
// bits (0x3, AF, ISH, Normal AttrIndx, PXN|UXN), contiguous PA coverage with
// zero overlap, and L2 blocks preserved for non-page regions.
func TestGranule16KL3Pages(t *testing.T) {
	const (
		pageSize  = 16 << 10
		blockSize = 32 << 20
		dramBase  = 0x100_0000_0000
		ramStart  = 0x101_0000_0000
		textEnd   = ramStart + 0x300_4000 // 48 MiB + 16 KB (straddles 2nd 32 MB L2 block)
		ramEnd    = 0x102_0000_0000       // 4 GB total RAM
		dmaEnd    = 0x102_2000_0000       // 512 MB DMA
		execEnd   = 0x102_3000_0000       // 256 MB EXEC
		dramEnd   = 0x104_0000_0000
		arenaLo   = ramStart + 0x400_0000
		arenaHi   = arenaLo + 256*pageSize // 4 MiB arena (matches board/applem1 l3TableArena)
	)
	m := words{}
	b := Builder{Mem: m, Granule: Granule16K, ArenaNext: arenaLo, ArenaEnd: arenaHi, Limit: 1 << 41}

	if err := b.Add(0, NilGuard, Unmapped); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(dramBase, ramStart, NormalNC); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(ramStart, textEnd, NormalExec); err != nil {
		t.Fatal(err)
	}
	if err := b.AddPages(textEnd, ramEnd, Normal); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(ramEnd, dmaEnd, NormalNC); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(dmaEnd, execEnd, NormalExec); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(execEnd, dramEnd, NormalNC); err != nil {
		t.Fatal(err)
	}

	root, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Exact table count:
	//   1 L1 root + 32 L2 tables (2 TB / 64 GB)
	// + 1 L3 table for NilGuard
	// + 1 L3 table for the L2 block straddling textEnd (32..64 MB of RAM)
	// + 126 L3 tables for the remaining 126 full 32 MB blocks of [textEnd, ramEnd)
	// = 161 tables total.
	const wantTables = 1 + 32 + 1 + 1 + 126
	gotTables := (b.ArenaNext - arenaLo) / pageSize
	if gotTables != wantTables {
		t.Fatalf("table count = %d, want %d", gotTables, wantTables)
	}

	// Verify every 16 KB L3 page descriptor in a full 32 MB RAM block (2048 pages):
	// contiguous PA coverage, zero overlap, exact descriptor bits.
	const wantNormalL3Bits = descTable | af | shInner | mairNormal<<attrIdxShift | pxn | uxn
	const sampleBlock = ramStart + 2*blockSize // 0x101_0400_0000, fully inside [textEnd, ramEnd)
	seenPA := make(map[uint64]bool, blockSize/pageSize)
	for off := uint64(0); off < blockSize; off += pageSize {
		va := sampleBlock + off
		pa, a, lvl, ok := Granule16K.Walk(m, root, va)
		if !ok || pa != va || a != Normal || lvl != 3 {
			t.Fatalf("Walk(%#x) = (%#x, %v, lvl=%d, ok=%v), want (%#x, Normal, lvl=3, true)", va, pa, a, lvl, ok, va)
		}
		if seenPA[pa] {
			t.Fatalf("duplicate PA %#x", pa)
		}
		seenPA[pa] = true

		d, n := Granule16K.Descriptors(m, root, va)
		if n != 3 {
			t.Fatalf("Descriptors(%#x): n=%d, want 3 (L1/L2/L3)", va, n)
		}
		l3 := d[2]
		if l3&0b11 != descTable {
			t.Fatalf("L3(%#x) type bits = %#x, want %#x (page)", va, l3&0b11, descTable)
		}
		if gotBits := l3 &^ OutputMask; gotBits != wantNormalL3Bits {
			t.Fatalf("L3(%#x) attr bits = %#x, want %#x", va, gotBits, wantNormalL3Bits)
		}
		if gotPA := l3 & OutputMask; gotPA != va {
			t.Fatalf("L3(%#x) output PA = %#x, want %#x", va, gotPA, va)
		}
	}

	// Verify every 32 MB block across the entire [textEnd, ramEnd) range is L3.
	for va := uint64(textEnd); va < ramEnd; va += blockSize {
		pa, a, lvl, ok := Granule16K.Walk(m, root, va)
		if !ok || pa != va || a != Normal || lvl != 3 {
			t.Fatalf("Walk(%#x) = (%#x, %v, lvl=%d, ok=%v), want Normal L3", va, pa, a, lvl, ok)
		}
	}
	// Last page of RAM.
	if pa, a, lvl, ok := Granule16K.Walk(m, root, ramEnd-pageSize); !ok || pa != ramEnd-pageSize || a != Normal || lvl != 3 {
		t.Fatalf("last RAM page: (%#x, %v, lvl=%d, ok=%v)", pa, a, lvl, ok)
	}

	// Non-AddPages regions stay L2 32 MB blocks: first 32 MB of text, DMA, EXEC, MMIO.
	for _, tc := range []struct {
		name string
		va   uint64
		attr Attr
	}{
		{"text", ramStart, NormalExec},
		{"DMA", ramEnd + 0x1000, NormalNC},
		{"EXEC", dmaEnd + 0x1000, NormalExec},
		{"MMIO", 0x2_3b10_0000, Device},
	} {
		pa, a, lvl, ok := Granule16K.Walk(m, root, tc.va)
		if !ok || pa != tc.va || a != tc.attr || lvl != 2 {
			t.Errorf("%s (%#x): got (%#x, %v, lvl=%d, ok=%v), want (%#x, %v, lvl=2, true)",
				tc.name, tc.va, pa, a, lvl, ok, tc.va, tc.attr)
		}
	}
	// Boundary just below textEnd is NormalExec L3 (same split L2 block as textEnd).
	if pa, a, lvl, ok := Granule16K.Walk(m, root, textEnd-pageSize); !ok || pa != textEnd-pageSize || a != NormalExec || lvl != 3 {
		t.Errorf("below textEnd: (%#x, %v, lvl=%d, ok=%v), want NormalExec L3", pa, a, lvl, ok)
	}
}

func TestAddPages4KAndUnmapped(t *testing.T) {
	m := words{}
	b := Builder{Mem: m, Granule: Granule4K, ArenaNext: 0x1000, ArenaEnd: 0x40_0000, Limit: 1 << 32}
	if err := b.AddPages(0, 2<<20, Unmapped); err != nil {
		t.Fatal(err)
	}
	if err := b.AddPages(2<<20, 4<<20, Normal); err != nil {
		t.Fatal(err)
	}
	root, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	// Unmapped 2 MB region stays invalid at L2 (no L3 table wasted).
	if _, _, lvl, ok := Walk(m, root, 0x1000); ok || lvl != 2 {
		t.Errorf("unmapped: lvl=%d ok=%v, want lvl=2 ok=false", lvl, ok)
	}
	// Normal 2 MB region is split into 4 KB L3 pages.
	if pa, a, lvl, ok := Walk(m, root, (2<<20)+0x3000); !ok || pa != (2<<20)+0x3000 || a != Normal || lvl != 3 {
		t.Errorf("4K L3 page: (%#x, %v, lvl=%d, ok=%v)", pa, a, lvl, ok)
	}
}
